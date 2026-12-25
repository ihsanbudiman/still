package assistant

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/llm"
	"still/internal/llm/llmtest"
	"still/internal/testdb"
)

const settingsTestSecret = "sk-test-secret-never-show-this"

type settingsSite struct {
	t        *testing.T
	db       *pgxpool.Pool
	mux      *http.ServeMux
	ws       string
	owner    string
	member   string
	cfg      *llm.Config
	provider llm.Provider
	fake     *llmtest.Server
}

func settingsSetup(t *testing.T, providerName string) *settingsSite {
	t.Helper()
	db := testdb.New(t)
	fake := llmtest.New(t)
	cfg := fake.Config(providerName)
	cfg.APIKey = settingsTestSecret
	provider, err := llm.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &settingsSite{t: t, db: db, cfg: &cfg, provider: provider, fake: fake}
	s.mux = http.NewServeMux()
	registerSettings(s.mux, Deps{Pool: db, Config: &cfg, Provider: provider})
	s.ws = s.value(`INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.owner = s.person("owner", "admin")
	s.member = s.person("member", "member")
	return s
}

func (s *settingsSite) reconfigure(cfg *llm.Config, provider llm.Provider) {
	s.cfg = cfg
	s.provider = provider
	s.mux = http.NewServeMux()
	registerSettings(s.mux, Deps{Pool: s.db, Config: cfg, Provider: provider})
}

func (s *settingsSite) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *settingsSite) value(sql string, args ...any) string {
	s.t.Helper()
	var result string
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&result); err != nil {
		s.t.Fatal(err)
	}
	return result
}

func (s *settingsSite) person(name, role string) string {
	s.t.Helper()
	id := s.value(`INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`,
		name, name+"@example.test")
	s.exec(`INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.ws, id, role)
	s.login(id, id)
	return id
}

func (s *settingsSite) login(id, token string) {
	s.t.Helper()
	digest := sha256.Sum256([]byte(token))
	s.exec(`INSERT INTO sessions(workspace_id,user_id,auth_version,token_hash,expires_at)
		SELECT workspace_id,user_id,auth_version,$2,now()+interval '1 hour' FROM memberships WHERE user_id=$1`, id, digest[:])
}

type settingsResponse struct {
	status int
	body   string
}

func (s *settingsSite) send(actor, method, path, key string, body any) settingsResponse {
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if actor != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return settingsResponse{w.Code, w.Body.String()}
}

func (s *settingsSite) get(actor, path string) settingsResponse {
	return s.send(actor, "GET", path, "", nil)
}

func settingsExpect(t *testing.T, r settingsResponse, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("want %d, got %d: %.400s", status, r.status, r.body)
	}
}

func settingsDecode[T any](t *testing.T, r settingsResponse, status int) T {
	t.Helper()
	settingsExpect(t, r, status)
	var v T
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (s *settingsSite) pushCheckSuccess() {
	s.fake.Push(llmtest.Turn{Calls: []llm.ToolCall{{
		ID: "call-1", Name: "still_check", Arguments: json.RawMessage(`{}`),
	}}})
	s.fake.Push(llmtest.Turn{Text: []string{"ok"}})
}

func settingsUpdateInput(enabled bool, model string, daily int, monthly int64, days int, version int64) api.UpdateAiSettingsInput {
	return api.UpdateAiSettingsInput{
		Enabled: enabled, Model: model, DailyMessagesPerUser: daily,
		MonthlyTokens: monthly, TokenMaxDays: days, ExpectedVersion: version,
	}
}

func TestSettingsDefaultsFirstSaveConflictAndAuth(t *testing.T) {
	s := settingsSetup(t, "anthropic")

	for _, path := range []string{"/admin/ai", "/admin/ai/usage"} {
		settingsExpect(t, s.get("", path), 401)
		settingsExpect(t, s.get(s.member, path), 403)
	}
	settingsExpect(t, s.send("", "PATCH", "/admin/ai", "no-session",
		settingsUpdateInput(false, "", 100, 5_000_000, 90, 1)), 401)
	settingsExpect(t, s.send(s.member, "PATCH", "/admin/ai", "member",
		settingsUpdateInput(false, "", 100, 5_000_000, 90, 1)), 403)
	settingsExpect(t, s.send(s.member, "POST", "/admin/ai/check", "member-check",
		api.CheckAiModelInput{Model: "test-model"}), 403)

	defaults := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	host := settingsHost(s.cfg)
	if defaults.Enabled || defaults.Model != "" || defaults.DailyMessagesPerUser != 100 ||
		defaults.MonthlyTokens != 5_000_000 || defaults.TokenMaxDays != 90 ||
		defaults.Version != 1 || !defaults.Configured || defaults.Checked ||
		defaults.Provider == nil || *defaults.Provider != "anthropic" ||
		defaults.Host == nil || *defaults.Host != host || len(defaults.Models) != 1 ||
		defaults.Models[0] != "test-model" || defaults.CheckedAt != nil {
		t.Fatalf("wrong defaults: %+v", defaults)
	}
	if parsed, _ := url.Parse(s.cfg.BaseURL); host != parsed.Host || strings.Contains(host, "://") {
		t.Fatalf("host is not hostname[:port]: %q", host)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1`, s.ws); n != "0" {
		t.Fatalf("defaults created a row: %s", n)
	}

	in := settingsUpdateInput(false, "test-model", 7, 12345, 30, 1)
	saved := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "save1", in), 200)
	if saved.Version != 2 || saved.Model != "test-model" || saved.DailyMessagesPerUser != 7 ||
		saved.MonthlyTokens != 12345 || saved.TokenMaxDays != 30 || saved.Enabled || saved.Checked {
		t.Fatalf("first save wrong: %+v", saved)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action LIKE 'assistant.%'`, s.ws); n != "4" {
		t.Fatalf("want 4 audit entries for changed settings, got %s", n)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND detail LIKE '%12345%' AND detail LIKE '%5000000%'`, s.ws); n != "1" {
		t.Fatalf("audit entry lacks old and new value: %s", n)
	}

	replay := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "save1", in), 200)
	if !reflect.DeepEqual(replay, saved) {
		t.Fatalf("receipt mismatch: %+v vs %+v", replay, saved)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action LIKE 'assistant.%'`, s.ws); n != "4" {
		t.Fatalf("replay wrote audit: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND version=2`, s.ws); n != "1" {
		t.Fatalf("replay changed version: %s", n)
	}

	conflict := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "stale",
		settingsUpdateInput(false, "test-model", 7, 12345, 30, 1)), 409)
	if conflict.Code != "version_conflict" {
		t.Fatalf("wrong conflict code: %+v", conflict)
	}
}

func TestSettingsEnableRequiresCheckAndModelRules(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	s.cfg.Models = append(s.cfg.Models, "other-model")

	in := settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 1)
	saved := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "save", in), 200)
	if saved.Version != 2 || saved.Model != "test-model" || saved.Checked {
		t.Fatalf("save failed: %+v", saved)
	}

	// Enabling without a passed check must not create or change a row.
	denied := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "enable-unchecked",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 2)), 409)
	if denied.Code != "check_required" {
		t.Fatalf("wrong enable error: %+v", denied)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND enabled=false AND version=2`, s.ws); n != "1" {
		t.Fatalf("failed enable changed settings: %s", n)
	}

	settingsExpect(t, s.send(s.owner, "POST", "/admin/ai/check", "bad-model",
		api.CheckAiModelInput{Model: "not-allowed"}), 400)

	s.pushCheckSuccess()
	checked := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "check-test",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	if !checked.Checked || checked.CheckedAt == nil || checked.Version != 2 || checked.Model != "test-model" {
		t.Fatalf("check result wrong: %+v", checked)
	}
	requests := len(s.fake.Requests())
	if requests != 2 {
		t.Fatalf("want 2 provider requests for check, got %d", requests)
	}

	replay := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "check-test",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	if !reflect.DeepEqual(replay, checked) {
		t.Fatalf("check replay mismatch: %+v vs %+v", replay, checked)
	}
	if got := len(s.fake.Requests()); got != requests {
		t.Fatalf("replayed check called provider again: %d -> %d", requests, got)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action='assistant.model_checked'`, s.ws); n != "1" {
		t.Fatalf("want 1 check audit entry, got %s", n)
	}

	enabled := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "enable",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 2)), 200)
	if !enabled.Enabled || !enabled.Checked || enabled.Version != 3 {
		t.Fatalf("enable failed: %+v", enabled)
	}

	changed := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "change-model",
		settingsUpdateInput(true, "other-model", 100, 5_000_000, 90, 3)), 409)
	if changed.Code != "check_required" {
		t.Fatalf("changing to unchecked model should fail: %+v", changed)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND model='test-model' AND version=3`, s.ws); n != "1" {
		t.Fatalf("failed model change modified settings: %s", n)
	}

	s.pushCheckSuccess()
	checkedOther := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "check-other",
		api.CheckAiModelInput{Model: "other-model"}), 200)
	if checkedOther.Model != "test-model" || !checkedOther.Enabled || !checkedOther.Checked || checkedOther.Version != 3 {
		t.Fatalf("checking another model must leave the live one working: %+v", checkedOther)
	}
	live, err := Deps{Pool: s.db, Config: s.cfg, Provider: s.provider}.status(t.Context(), access.Actor{WorkspaceID: s.ws, UserID: s.member, Role: "member"})
	if err != nil || live.Reason != nil || live.Model != "test-model" {
		t.Fatalf("checking another model switched the assistant off: %+v %v", live, err)
	}
	switched := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "switch-model",
		settingsUpdateInput(true, "other-model", 100, 5_000_000, 90, 3)), 200)
	if !switched.Enabled || !switched.Checked || switched.Model != "other-model" || switched.Version != 4 {
		t.Fatalf("switching to checked model failed: %+v", switched)
	}
}

func TestSettingsCheckInvalidatedByConfigChange(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	saved := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "save",
		settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 1)), 200)
	if saved.Version != 2 {
		t.Fatalf("save failed: %+v", saved)
	}
	s.pushCheckSuccess()
	checked := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "check",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	if !checked.Checked {
		t.Fatalf("check failed: %+v", checked)
	}

	base := s.cfg.BaseURL
	s.cfg.BaseURL = strings.TrimRight(base, "/") + "/different"
	stale := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	if stale.Checked || stale.CheckedAt != nil {
		t.Fatalf("base URL change kept check: %+v", stale)
	}
	denied := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "enable-base",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 2)), 409)
	if denied.Code != "check_required" {
		t.Fatalf("base URL change did not invalidate check: %+v", denied)
	}

	s.cfg.BaseURL = base
	s.pushCheckSuccess()
	settingsExpect(t, s.send(s.owner, "POST", "/admin/ai/check", "check-again",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	s.cfg.Provider = "openai"
	providerStale := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	if providerStale.Checked {
		t.Fatalf("provider change kept check: %+v", providerStale)
	}
	deniedProvider := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "enable-provider",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 2)), 409)
	if deniedProvider.Code != "check_required" {
		t.Fatalf("provider change did not invalidate check: %+v", deniedProvider)
	}
}

func TestSettingsCheckFailureToolsUnsupportedAndNoSecrets(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	settingsExpect(t, s.send(s.owner, "PATCH", "/admin/ai", "save",
		settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 1)), 200)

	s.fake.Push(llmtest.Turn{Status: http.StatusUnauthorized})
	failed := s.send(s.owner, "POST", "/admin/ai/check", "fail-key", api.CheckAiModelInput{Model: "test-model"})
	failedErr := settingsDecode[api.APIError](t, failed, 502)
	if failedErr.Code != "check_failed" || failedErr.Message != "The AI provider rejected the server's credentials." {
		t.Fatalf("wrong failure: %+v", failedErr)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND checked_fingerprint IS NOT NULL`, s.ws); n != "0" {
		t.Fatalf("failed check stored fingerprint: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM idempotency_keys WHERE workspace_id=$1 AND key='fail-key'`, s.ws); n != "0" {
		t.Fatalf("failed check stored idempotency receipt: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action='assistant.model_checked'`, s.ws); n != "0" {
		t.Fatalf("failed check wrote audit: %s", n)
	}

	s.fake.Push(llmtest.Turn{Text: []string{"no tools here"}})
	unsupported := s.send(s.owner, "POST", "/admin/ai/check", "fail-key", api.CheckAiModelInput{Model: "test-model"})
	unsupportedErr := settingsDecode[api.APIError](t, unsupported, 502)
	if unsupportedErr.Code != "check_failed" || !strings.Contains(unsupportedErr.Message, "did not use tools") {
		t.Fatalf("wrong tools-unsupported failure: %+v", unsupportedErr)
	}
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND checked_fingerprint IS NOT NULL`, s.ws); n != "0" {
		t.Fatalf("tools-unsupported check stored fingerprint: %s", n)
	}

	s.pushCheckSuccess()
	success := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "fail-key",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	if !success.Checked || success.CheckedAt == nil || success.Version != 2 {
		t.Fatalf("retry after failure failed: %+v", success)
	}
	if n := s.value(`SELECT count(*) FROM audit_log WHERE workspace_id=$1 AND action='assistant.model_checked'`, s.ws); n != "1" {
		t.Fatalf("successful check audit count: %s", n)
	}

	responses := []settingsResponse{
		s.get(s.owner, "/admin/ai"),
		s.get(s.owner, "/admin/ai/usage"),
		failed,
		unsupported,
		s.send(s.owner, "POST", "/admin/ai/check", "fail-key", api.CheckAiModelInput{Model: "test-model"}),
	}
	for i, r := range responses {
		if strings.Contains(r.body, settingsTestSecret) || strings.Contains(strings.ToLower(r.body), "apikey") {
			t.Fatalf("response %d exposed key material: %.300s", i, r.body)
		}
	}
	if n := s.value(`SELECT count(*) FROM audit_log a WHERE workspace_id=$1 AND strpos(to_jsonb(a)::text,$2)>0`, s.ws, settingsTestSecret); n != "0" {
		t.Fatalf("audit log contains secret: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM idempotency_keys k WHERE workspace_id=$1 AND strpos(to_jsonb(k)::text,$2)>0`, s.ws, settingsTestSecret); n != "0" {
		t.Fatalf("idempotency receipt contains secret: %s", n)
	}
}

func TestSettingsCheckOneAtATime(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	settingsExpect(t, s.send(s.owner, "PATCH", "/admin/ai", "save",
		settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 1)), 200)
	s.fake.Push(llmtest.Turn{
		Delay: 250 * time.Millisecond,
		Calls: []llm.ToolCall{{ID: "call-1", Name: "still_check", Arguments: json.RawMessage(`{}`)}},
	})
	s.fake.Push(llmtest.Turn{Text: []string{"ok"}})

	done := make(chan settingsResponse, 1)
	go func() {
		done <- s.send(s.owner, "POST", "/admin/ai/check", "first", api.CheckAiModelInput{Model: "test-model"})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for len(s.fake.Requests()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("check did not reach provider")
		}
		time.Sleep(5 * time.Millisecond)
	}
	busy := settingsDecode[api.APIError](t, s.send(s.owner, "POST", "/admin/ai/check", "second",
		api.CheckAiModelInput{Model: "test-model"}), 409)
	if busy.Code != "busy" {
		t.Fatalf("wrong busy error: %+v", busy)
	}
	settingsExpect(t, <-done, 200)
}

func TestSettingsDisableWhenUnconfigured(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	settingsExpect(t, s.send(s.owner, "PATCH", "/admin/ai", "save",
		settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 1)), 200)
	s.pushCheckSuccess()
	settingsExpect(t, s.send(s.owner, "POST", "/admin/ai/check", "check",
		api.CheckAiModelInput{Model: "test-model"}), 200)
	enabled := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "enable",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 2)), 200)
	if !enabled.Enabled || enabled.Version != 3 {
		t.Fatalf("enable failed: %+v", enabled)
	}

	s.reconfigure(nil, nil)
	unconfigured := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	if unconfigured.Configured || unconfigured.Provider != nil || unconfigured.Host != nil ||
		len(unconfigured.Models) != 0 || unconfigured.Checked || unconfigured.Version != 3 {
		t.Fatalf("unconfigured view wrong: %+v", unconfigured)
	}
	enableDenied := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "enable-unconfigured",
		settingsUpdateInput(true, "test-model", 100, 5_000_000, 90, 3)), 409)
	if enableDenied.Code != "check_required" {
		t.Fatalf("enabling unconfigured should require a check: %+v", enableDenied)
	}
	disabled := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "disable",
		settingsUpdateInput(false, "test-model", 100, 5_000_000, 90, 3)), 200)
	if disabled.Enabled || disabled.Model != "test-model" || disabled.Version != 4 {
		t.Fatalf("disable while unconfigured failed: %+v", disabled)
	}
}

func TestSettingsStatusReasonOrder(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	actor := settingsActor(s.ws, s.owner)
	d := Deps{Pool: s.db, Config: s.cfg, Provider: s.provider}

	defaults, err := d.status(s.t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Reason == nil || *defaults.Reason != api.Disabled || !defaults.Configured ||
		defaults.Provider != "anthropic" || defaults.Model != "" || defaults.MessagesLeftToday != 100 {
		t.Fatalf("wrong default status: %+v", defaults)
	}

	notConfigured, err := (Deps{Pool: s.db}).status(s.t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	if notConfigured.Reason == nil || *notConfigured.Reason != api.NotConfigured ||
		notConfigured.Configured || notConfigured.Provider != "" || notConfigured.Model != "" {
		t.Fatalf("wrong unconfigured status: %+v", notConfigured)
	}

	fp := settingsFingerprint(s.cfg.Provider, s.cfg.BaseURL, "test-model")
	s.exec(`INSERT INTO ai_settings(workspace_id,enabled,model,checked_fingerprint,checked_at,
		daily_messages_per_user,monthly_tokens,token_max_days,version)
		VALUES($1,true,'test-model',$2,now(),1,100,90,1)`, s.ws, fp)
	// Both limits are reached; monthly is reported before daily, and the
	// remaining daily count never goes negative.
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,input_tokens,output_tokens,messages)
		VALUES($1,$2,60,40,5)`, s.ws, s.owner)
	monthly, err := d.status(s.t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	if monthly.Reason == nil || *monthly.Reason != api.MonthlyLimit || monthly.MessagesLeftToday != 0 {
		t.Fatalf("wrong monthly status: %+v", monthly)
	}
	s.exec(`UPDATE ai_settings SET monthly_tokens=1000 WHERE workspace_id=$1`, s.ws)
	daily, err := d.status(s.t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	if daily.Reason == nil || *daily.Reason != api.DailyLimit || daily.MessagesLeftToday != 0 {
		t.Fatalf("wrong daily status: %+v", daily)
	}
}

func TestSettingsAdminProviderConfig(t *testing.T) {
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	s := settingsSetup(t, "anthropic")
	// Start completely unconfigured (no env vars).
	s.reconfigure(nil, nil)

	initial := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	if initial.Configured || initial.ConfigSource != api.AiConfigSourceNone || initial.KeyConfigured {
		t.Fatalf("expected unconfigured state: %+v", initial)
	}

	openAICfg := s.fake.Config("openai")
	key := settingsTestSecret
	saveIn := api.UpdateAiSettingsInput{
		Enabled:              false,
		Model:                "admin-model-1",
		DailyMessagesPerUser: 100,
		MonthlyTokens:        5_000_000,
		TokenMaxDays:         90,
		ExpectedVersion:      1,
		ProviderConfig: &api.AiProviderConfigInput{
			Provider: "openai",
			BaseUrl:  openAICfg.BaseURL,
			ApiKey:   &key,
			Models:   []string{"admin-model-1", "admin-model-2"},
		},
	}
	savedResp := s.send(s.owner, "PATCH", "/admin/ai", "admin-provider-save", saveIn)
	saved := settingsDecode[api.AiSettings](t, savedResp, 200)
	if !saved.Configured || saved.ConfigSource != api.AiConfigSourceAdmin || !saved.KeyConfigured ||
		saved.Provider == nil || *saved.Provider != "openai" ||
		saved.BaseUrl == nil || *saved.BaseUrl != openAICfg.BaseURL ||
		saved.Model != "admin-model-1" || len(saved.Models) != 2 || saved.Version != 2 {
		t.Fatalf("admin provider save wrong: %+v", saved)
	}
	if strings.Contains(savedResp.body, settingsTestSecret) {
		t.Fatalf("save response exposed API key: %.300s", savedResp.body)
	}
	if n := s.value(`SELECT count(*) FROM audit_log a WHERE workspace_id=$1 AND strpos(to_jsonb(a)::text,$2)>0`, s.ws, settingsTestSecret); n != "0" {
		t.Fatalf("audit log contains API key: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM idempotency_keys k WHERE workspace_id=$1 AND strpos(to_jsonb(k)::text,$2)>0`, s.ws, settingsTestSecret); n != "0" {
		t.Fatalf("idempotency key contains API key: %s", n)
	}
	// Ciphertext must be stored and must not contain plaintext key.
	if n := s.value(`SELECT count(*) FROM ai_settings WHERE workspace_id=$1 AND api_key_ciphertext IS NOT NULL AND position(convert_to($2,'UTF8') IN api_key_ciphertext)=0`, s.ws, settingsTestSecret); n != "1" {
		t.Fatalf("expected encrypted api_key_ciphertext, got count=%s", n)
	}

	// VerifyDeploymentKey passes with matching key and fails with wrong/missing key.
	if err := VerifyDeploymentKey(t.Context(), s.db); err != nil {
		t.Fatalf("VerifyDeploymentKey failed with matching key: %v", err)
	}
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("cd", 32))
	if err := VerifyDeploymentKey(t.Context(), s.db); err == nil || strings.Contains(err.Error(), settingsTestSecret) {
		t.Fatalf("VerifyDeploymentKey should fail safely with wrong key: %v", err)
	}
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))

	// Test connection uses DB-configured OpenAI provider + decrypted API key.
	s.pushCheckSuccess()
	checked := settingsDecode[api.AiSettings](t, s.send(s.owner, "POST", "/admin/ai/check", "admin-check",
		api.CheckAiModelInput{Model: "admin-model-1"}), 200)
	if !checked.Checked || checked.CheckedAt == nil {
		t.Fatalf("admin provider check failed: %+v", checked)
	}
	reqs := s.fake.Requests()
	if len(reqs) < 2 || reqs[len(reqs)-1].Headers.Get("Authorization") != "Bearer "+settingsTestSecret {
		t.Fatalf("provider did not receive decrypted API key: %+v", reqs)
	}

	// Enable assistant using DB-configured provider with zero env config.
	enabled := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "admin-enable",
		settingsUpdateInput(true, "admin-model-1", 100, 5_000_000, 90, 2)), 200)
	if !enabled.Enabled || enabled.Version != 3 {
		t.Fatalf("enable with admin provider failed: %+v", enabled)
	}
	actor := settingsActor(s.ws, s.member)
	status, err := (Deps{Pool: s.db}).status(t.Context(), actor)
	if err != nil || !status.Configured || !status.Enabled || status.Provider != "openai" || status.Reason != nil {
		t.Fatalf("assistant status with admin provider wrong: %+v %v", status, err)
	}
	if err := (Deps{Pool: s.db}).reserve(t.Context(), actor); err != nil {
		t.Fatalf("reserve with admin provider failed: %v", err)
	}

	// Editing models without sending apiKey preserves the saved key.
	addModel := api.UpdateAiSettingsInput{
		Enabled: true, Model: "admin-model-1",
		DailyMessagesPerUser: 100, MonthlyTokens: 5_000_000, TokenMaxDays: 90,
		ExpectedVersion: 3,
		ProviderConfig: &api.AiProviderConfigInput{
			Provider: "openai", BaseUrl: openAICfg.BaseURL,
			Models: []string{"admin-model-1", "admin-model-2", "admin-model-3"},
		},
	}
	kept := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "keep-key", addModel), 200)
	if !kept.KeyConfigured || len(kept.Models) != 3 || kept.Version != 4 {
		t.Fatalf("key was not preserved: %+v", kept)
	}

	// Clearing the API key removes ciphertext and sends no Authorization header.
	clearTrue := true
	clearedKey := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "clear-key",
		api.UpdateAiSettingsInput{
			Enabled: true, Model: "admin-model-1",
			DailyMessagesPerUser: 100, MonthlyTokens: 5_000_000, TokenMaxDays: 90,
			ExpectedVersion: 4,
			ProviderConfig: &api.AiProviderConfigInput{
				Provider: "openai", BaseUrl: openAICfg.BaseURL,
				ClearApiKey: &clearTrue,
				Models:      []string{"admin-model-1"},
			},
		}), 200)
	if clearedKey.KeyConfigured || clearedKey.Version != 5 {
		t.Fatalf("expected key cleared: %+v", clearedKey)
	}
	s.pushCheckSuccess()
	settingsExpect(t, s.send(s.owner, "POST", "/admin/ai/check", "check-no-key",
		api.CheckAiModelInput{Model: "admin-model-1"}), 200)
	reqs = s.fake.Requests()
	if authHeader := reqs[len(reqs)-1].Headers.Get("Authorization"); authHeader != "" {
		t.Fatalf("expected no Authorization header after key removal, got %q", authHeader)
	}

	// Saving an API key without STILL_TOTP_KEY fails cleanly with 409.
	t.Setenv("STILL_TOTP_KEY", "")
	noKeyErr := settingsDecode[api.APIError](t, s.send(s.owner, "PATCH", "/admin/ai", "no-totp-key",
		api.UpdateAiSettingsInput{
			Enabled: false, Model: "admin-model-1",
			DailyMessagesPerUser: 100, MonthlyTokens: 5_000_000, TokenMaxDays: 90,
			ExpectedVersion: 5,
			ProviderConfig: &api.AiProviderConfigInput{
				Provider: "openai", BaseUrl: openAICfg.BaseURL,
				ApiKey: &key,
				Models: []string{"admin-model-1"},
			},
		}), 409)
	if noKeyErr.Code != "encryption_key_required" {
		t.Fatalf("expected encryption_key_required, got %+v", noKeyErr)
	}
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))

	// Removing admin provider falls back to env when env is present.
	envCfg := s.fake.Config("anthropic")
	envProvider, err := llm.New(envCfg)
	if err != nil {
		t.Fatal(err)
	}
	s.reconfigure(&envCfg, envProvider)
	// While DB provider is still saved, DB takes precedence over env.
	precedence := settingsDecode[api.AiSettings](t, s.get(s.owner, "/admin/ai"), 200)
	if precedence.ConfigSource != api.AiConfigSourceAdmin || *precedence.Provider != "openai" {
		t.Fatalf("expected admin DB config to override env: %+v", precedence)
	}
	removed := settingsDecode[api.AiSettings](t, s.send(s.owner, "PATCH", "/admin/ai", "remove-provider",
		api.UpdateAiSettingsInput{
			Enabled: false, Model: "",
			DailyMessagesPerUser: 100, MonthlyTokens: 5_000_000, TokenMaxDays: 90,
			ExpectedVersion: 5,
			ProviderConfig:  &api.AiProviderConfigInput{Provider: "", BaseUrl: "", Models: []string{}},
		}), 200)
	if removed.ConfigSource != api.AiConfigSourceEnv || !removed.Configured || *removed.Provider != "anthropic" {
		t.Fatalf("expected fallback to env after removing admin provider: %+v", removed)
	}
}
