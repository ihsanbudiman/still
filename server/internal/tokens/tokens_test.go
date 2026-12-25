package tokens_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/admin"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/inbox"
	"still/internal/issues"
	"still/internal/projects"
	"still/internal/testdb"
	"still/internal/tokens"
	"still/internal/tools"
)

const origin = "https://still.test"

type site struct {
	db                        *pgxpool.Pool
	mux                       *http.ServeMux
	ws, admin, member, viewer string
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{db: testdb.New(t), mux: http.NewServeMux()}
	tokens.Register(s.mux, s.db)
	admin.Register(s.mux, s.db, origin)
	s.ws = s.value(t, `INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.admin = s.person(t, "admin", "admin")
	s.member = s.person(t, "member", "member")
	s.viewer = s.person(t, "viewer", "viewer")
	return s
}

func (s *site) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *site) value(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var out string
	if err := s.db.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (s *site) check(t *testing.T, sql string, args ...any) {
	t.Helper()
	var ok bool
	if err := s.db.QueryRow(t.Context(), sql, args...).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("failed invariant: %s", sql)
	}
}

func (s *site) person(t *testing.T, name, role string) string {
	t.Helper()
	id := s.value(t, `INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`, name, name+"@example.test")
	s.exec(t, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.ws, id, role)
	s.login(t, id, name)
	return id
}

func (s *site) login(t *testing.T, id, token string) {
	t.Helper()
	sum := sha256.Sum256([]byte(token))
	s.exec(t, `INSERT INTO sessions(workspace_id,user_id,auth_version,token_hash,expires_at)
		SELECT workspace_id,user_id,auth_version,$2,now()+interval '1 hour' FROM memberships WHERE user_id=$1`, id, sum[:])
}

type response struct {
	status int
	body   string
}

func (s *site) request(actor, method, path, key string, body any) response {
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		data, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = bytes.NewReader(data)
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
	return response{w.Code, w.Body.String()}
}

func (s *site) send(t *testing.T, actor, method, path, key string, body any) response {
	t.Helper()
	return s.request(actor, method, path, key, body)
}

func (s *site) get(t *testing.T, actor, path string) response {
	t.Helper()
	return s.request(actor, "GET", path, "", nil)
}

func expect(t *testing.T, r response, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("want %d, got %d: %.400s", status, r.status, r.body)
	}
}

func decode[T any](t *testing.T, r response, status int) T {
	t.Helper()
	expect(t, r, status)
	var v T
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func input(name string, scopes []api.TokenScope, days int) api.CreateTokenInput {
	in := api.CreateTokenInput{Name: name, ExpiresInDays: days}
	if scopes != nil {
		in.Scopes = &scopes
	}
	return in
}

func (s *site) create(t *testing.T, actor, key string, in api.CreateTokenInput) response {
	t.Helper()
	return s.send(t, actor, "POST", "/account/tokens", key, in)
}

func (s *site) token(t *testing.T, actor, key string, in api.CreateTokenInput) api.CreatedToken {
	t.Helper()
	return decode[api.CreatedToken](t, s.create(t, actor, key, in), 201)
}

func checkSecret(t *testing.T, c api.CreatedToken) string {
	t.Helper()
	if c.Secret == nil {
		t.Fatal("secret missing on creation")
	}
	secret := *c.Secret
	body, ok := strings.CutPrefix(secret, "still_pat_")
	if !ok || len(body) != 43 || len(secret) != 53 {
		t.Fatalf("bad secret shape: %q", secret)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || len(raw) != 32 {
		t.Fatal("secret body is not 32 random bytes")
	}
	if c.Prefix != "still_pat_"+body[:6] {
		t.Fatalf("prefix %q does not match secret", c.Prefix)
	}
	return secret
}

func TestCreateTokenValidationScopesExpiryAndIdempotency(t *testing.T) {
	s := setup(t)
	// Missing Idempotency-Key.
	expect(t, s.send(t, "admin", "POST", "/account/tokens", "", input("CI", nil, 10)), 400)
	// Default scopes read, default max expiry 90 days.
	created := s.token(t, "admin", "defaults", input("  CI bot  ", nil, 90))
	if created.Name != "CI bot" || len(created.Scopes) != 1 || created.Scopes[0] != api.TokenScopeRead {
		t.Fatalf("bad defaults: %+v", created)
	}
	if delta := created.ExpiresAt.Sub(created.CreatedAt); delta < 89*24*time.Hour || delta > 91*24*time.Hour {
		t.Fatalf("bad default expiry: %v", delta)
	}
	secret := checkSecret(t, created)
	// Replay with the same key returns the view without the secret.
	replay := s.create(t, "admin", "defaults", input("  CI bot  ", nil, 90))
	again := decode[api.CreatedToken](t, replay, 201)
	if again.Id != created.Id || again.Secret != nil || strings.Contains(replay.body, secret) ||
		strings.Contains(replay.body, strings.TrimPrefix(secret, "still_pat_")) {
		t.Fatalf("unsafe or wrong replay: %s", replay.body)
	}
	// Same key with different content is a conflict.
	expect(t, s.create(t, "admin", "defaults", input("Other", nil, 10)), 409)
	// Name validation.
	for _, name := range []string{"", "   ", "bad\nname", strings.Repeat("a", 81)} {
		expect(t, s.create(t, "admin", "bad-name-"+fmt.Sprint(len(name)), input(name, nil, 10)), 400)
	}
	// Scope validation and canonical order.
	expect(t, s.create(t, "admin", "empty-scopes", input("x", []api.TokenScope{}, 10)), 400)
	expect(t, s.create(t, "admin", "dup-scopes", input("x", []api.TokenScope{"read", "read"}, 10)), 400)
	expect(t, s.create(t, "admin", "unknown-scope", input("x", []api.TokenScope{"root"}, 10)), 400)
	all := s.token(t, "admin", "all-scopes", input("all", []api.TokenScope{"admin", "read", "write"}, 10))
	wantScopes := []api.TokenScope{"read", "write", "admin"}
	if fmt.Sprint(all.Scopes) != fmt.Sprint(wantScopes) {
		t.Fatalf("scopes not canonical: %v", all.Scopes)
	}
	var stored []string
	if err := s.db.QueryRow(t.Context(), `SELECT scopes FROM personal_tokens WHERE id=$1`, all.Id).Scan(&stored); err != nil || fmt.Sprint(stored) != "[read write admin]" {
		t.Fatalf("stored scopes %v %v", stored, err)
	}
	// Role restrictions.
	expect(t, s.create(t, "member", "member-admin", input("x", []api.TokenScope{"admin"}, 10)), 403)
	expect(t, s.create(t, "viewer", "viewer-write", input("x", []api.TokenScope{"write"}, 10)), 403)
	expect(t, s.create(t, "viewer", "viewer-admin", input("x", []api.TokenScope{"admin"}, 10)), 403)
	expect(t, s.create(t, "viewer", "viewer-read", input("x", []api.TokenScope{"read"}, 10)), 201)
	expect(t, s.create(t, "member", "member-write", input("x", []api.TokenScope{"read", "write"}, 10)), 201)
	// Expiry validation against input and workspace maximum.
	expect(t, s.create(t, "admin", "zero", input("x", nil, 0)), 400)
	expect(t, s.create(t, "admin", "too-long-default", input("x", nil, 91)), 400)
	s.exec(t, `INSERT INTO ai_settings(workspace_id,token_max_days) VALUES ($1,15)`, s.ws)
	r := s.create(t, "admin", "over-policy", input("x", nil, 16))
	expect(t, r, 400)
	if !strings.Contains(r.body, "15") {
		t.Fatalf("expiry error does not explain the limit: %s", r.body)
	}
	expect(t, s.create(t, "admin", "at-policy", input("x", nil, 15)), 201)
	// Audit creation carries name, prefix, scopes, expiry and owner.
	var detail, state, subject string
	if err := s.db.QueryRow(t.Context(), `SELECT detail,after_state::text,subject FROM audit_log
		WHERE action='token.created' AND subject='CI bot'`).Scan(&detail, &state, &subject); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CI bot", created.Prefix, "read", "expires", "admin", "admin@example.test"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("audit detail missing %q: %s", want, detail)
		}
	}
	for _, want := range []string{`"ownerEmail"`, "admin@example.test", `"expiresAt"`, `"prefix"`, `"scopes"`} {
		if !strings.Contains(state, want) {
			t.Fatalf("audit state missing %q: %s", want, state)
		}
	}
}

func (s *site) assertNoSecret(t *testing.T, needles ...string) {
	t.Helper()
	rows, err := s.db.Query(t.Context(), `SELECT table_name,column_name FROM information_schema.columns
		WHERE table_schema=current_schema() AND data_type IN ('text','character varying','jsonb','json')`)
	if err != nil {
		t.Fatal(err)
	}
	type col struct{ table, column string }
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.table, &c.column); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	for _, c := range cols {
		for _, needle := range needles {
			if needle == "" {
				continue
			}
			query := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE strpos(%s::text,$1)>0)`,
				pgx.Identifier{c.table}.Sanitize(), pgx.Identifier{c.column}.Sanitize())
			var found bool
			if err := s.db.QueryRow(t.Context(), query, needle).Scan(&found); err != nil {
				t.Fatal(err)
			}
			if found {
				t.Fatalf("secret material found in %s.%s", c.table, c.column)
			}
		}
	}
}

func TestSecretNeverStoredInDatabase(t *testing.T) {
	s := setup(t)
	created := s.token(t, "member", "create-secret", input("Build token", []api.TokenScope{"read"}, 30))
	secret := checkSecret(t, created)
	body := strings.TrimPrefix(secret, "still_pat_")
	sum := sha256.Sum256([]byte(secret))
	s.check(t, `SELECT hash=$1 AND prefix=$2 AND octet_length(hash)=32 FROM personal_tokens WHERE id=$3`,
		sum[:], "still_pat_"+body[:6], created.Id)
	// Exercise replay, listing, administrative listing and revocation.
	replay := s.create(t, "member", "create-secret", input("Build token", []api.TokenScope{"read"}, 30))
	if strings.Contains(replay.body, secret) || strings.Contains(replay.body, body) {
		t.Fatal("replay leaked secret")
	}
	list := s.get(t, "member", "/account/tokens")
	all := s.get(t, "admin", "/admin/tokens")
	if strings.Contains(list.body, secret) || strings.Contains(list.body, body) ||
		strings.Contains(all.body, secret) || strings.Contains(all.body, body) {
		t.Fatal("listing leaked secret")
	}
	revoked := s.send(t, "admin", "DELETE", "/admin/tokens/"+created.Id, "revoke-secret", struct{}{})
	expect(t, revoked, 200)
	if strings.Contains(revoked.body, secret) || strings.Contains(revoked.body, body) {
		t.Fatal("revocation leaked secret")
	}
	s.assertNoSecret(t, secret, body)
	// Audit has the required metadata and no credential.
	var audit string
	if err := s.db.QueryRow(t.Context(), `SELECT detail FROM audit_log WHERE action='token.revoked' AND subject='Build token'`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Build token", created.Prefix, "read", "expires", "member@example.test"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("revocation audit missing %q: %s", want, audit)
		}
	}
}

func TestListMyTokensAndListAllTokens(t *testing.T) {
	s := setup(t)
	now := time.Now()
	mk := func(actor, key, name string) api.CreatedToken {
		return s.token(t, actor, key, input(name, []api.TokenScope{"read"}, 60))
	}
	activeOld := mk("member", "a", "active-old")
	recentExpired := mk("member", "b", "recent-expired")
	recentRevoked := mk("member", "c", "recent-revoked")
	oldExpired := mk("member", "d", "old-expired")
	oldRevoked := mk("member", "e", "old-revoked")
	viewerToken := mk("viewer", "f", "viewer-token")
	s.exec(t, `UPDATE personal_tokens SET created_at=$2,expires_at=$3 WHERE id=$1`, activeOld.Id, now.Add(-150*24*time.Hour), now.Add(10*24*time.Hour))
	s.exec(t, `UPDATE personal_tokens SET created_at=$2,expires_at=$3 WHERE id=$1`, recentExpired.Id, now.Add(-20*24*time.Hour), now.Add(-24*time.Hour))
	s.exec(t, `UPDATE personal_tokens SET created_at=$2,expires_at=$3,revoked_at=$4,revoked_by=$5 WHERE id=$1`,
		recentRevoked.Id, now.Add(-10*24*time.Hour), now.Add(50*24*time.Hour), now.Add(-24*time.Hour), s.member)
	s.exec(t, `UPDATE personal_tokens SET created_at=$2,expires_at=$3 WHERE id=$1`, oldExpired.Id, now.Add(-200*24*time.Hour), now.Add(-100*24*time.Hour))
	s.exec(t, `UPDATE personal_tokens SET created_at=$2,expires_at=$3,revoked_at=$4,revoked_by=$5 WHERE id=$1`,
		oldRevoked.Id, now.Add(-200*24*time.Hour), now.Add(-100*24*time.Hour), now.Add(-100*24*time.Hour), s.member)

	expect(t, s.get(t, "", "/account/tokens"), 401)
	mine := decode[[]api.Token](t, s.get(t, "member", "/account/tokens"), 200)
	if len(mine) != 3 {
		t.Fatalf("want 3 recent/active own tokens, got %d: %+v", len(mine), mine)
	}
	got := map[string]bool{}
	for i, item := range mine {
		got[item.Id] = true
		if item.Owner != nil {
			t.Fatal("own list included owner")
		}
		if i > 0 && item.CreatedAt.After(mine[i-1].CreatedAt) {
			t.Fatal("own list not newest first")
		}
	}
	for _, id := range []string{activeOld.Id, recentExpired.Id, recentRevoked.Id} {
		if !got[id] {
			t.Fatalf("missing token %s", id)
		}
	}
	for _, id := range []string{oldExpired.Id, oldRevoked.Id, viewerToken.Id} {
		if got[id] {
			t.Fatalf("unexpected token %s", id)
		}
	}
	// Administrative list includes owners and active tokens first.
	expect(t, s.get(t, "member", "/admin/tokens"), 403)
	expect(t, s.get(t, "viewer", "/admin/tokens"), 403)
	// A newer revoked token must still sort after older active ones.
	revokedNew := mk("viewer", "g", "revoked-new")
	s.exec(t, `UPDATE personal_tokens SET created_at=now(),expires_at=now()+interval '10 days',revoked_at=now(),revoked_by=$2 WHERE id=$1`, revokedNew.Id, s.viewer)
	// Bulk tokens to prove the 500 bound.
	s.exec(t, `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,scopes,expires_at)
		SELECT $1,$2,'bulk-'||i,'still_pat_abcdef',sha256(convert_to('bulk-'||i,'UTF8')),ARRAY['read'],now()+interval '10 days'
		FROM generate_series(1,505) i`, s.ws, s.member)
	all := decode[[]api.Token](t, s.get(t, "admin", "/admin/tokens"), 200)
	if len(all) != 500 {
		t.Fatalf("want 500 bounded tokens, got %d", len(all))
	}
	seenRevoked := false
	for _, item := range all {
		if item.Owner == nil || item.Owner.Id == "" || item.Owner.Name == "" {
			t.Fatal("admin list missing owner")
		}
		active := item.RevokedAt == nil && item.ExpiresAt.After(now)
		if !active {
			seenRevoked = true
		} else if seenRevoked {
			t.Fatal("active token sorted after revoked/expired token")
		}
	}
}

func TestRevokeRoutesIdempotencyAndAuthorization(t *testing.T) {
	s := setup(t)
	memberToken := s.token(t, "member", "m-create", input("Member token", []api.TokenScope{"read"}, 30))
	viewerToken := s.token(t, "viewer", "v-create", input("Viewer token", []api.TokenScope{"read"}, 30))
	// Someone else's id through the account route is always 404, even for an admin.
	expect(t, s.send(t, "admin", "DELETE", "/account/tokens/"+memberToken.Id, "admin-own", struct{}{}), 404)
	expect(t, s.send(t, "viewer", "DELETE", "/account/tokens/"+memberToken.Id, "viewer-own", struct{}{}), 404)
	// Missing key.
	expect(t, s.send(t, "member", "DELETE", "/account/tokens/"+memberToken.Id, "", struct{}{}), 400)
	first := s.send(t, "member", "DELETE", "/account/tokens/"+memberToken.Id, "revoke-member", struct{}{})
	if out := decode[api.BatchResult](t, first, 200); out.AffectedCount != 1 {
		t.Fatalf("first revoke affected %d", out.AffectedCount)
	}
	s.check(t, `SELECT revoked_at IS NOT NULL AND revoked_by=$2 FROM personal_tokens WHERE id=$1`, memberToken.Id, s.member)
	// Same key replays the saved result; another key is idempotent with zero changes.
	expect(t, s.send(t, "member", "DELETE", "/account/tokens/"+memberToken.Id, "revoke-member", struct{}{}), 200)
	if out := decode[api.BatchResult](t, s.send(t, "member", "DELETE", "/account/tokens/"+memberToken.Id, "revoke-member-again", struct{}{}), 200); out.AffectedCount != 0 {
		t.Fatalf("already revoked affected %d", out.AffectedCount)
	}
	s.check(t, `SELECT count(*)=1 FROM audit_log WHERE action='token.revoked' AND subject='Member token'`)
	expect(t, s.send(t, "member", "DELETE", "/account/tokens/not-a-uuid", "bad-id", struct{}{}), 404)
	// Admin route authorization and cross-workspace 404.
	expect(t, s.send(t, "member", "DELETE", "/admin/tokens/"+viewerToken.Id, "denied", struct{}{}), 403)
	if out := decode[api.BatchResult](t, s.send(t, "admin", "DELETE", "/admin/tokens/"+viewerToken.Id, "revoke-any", struct{}{}), 200); out.AffectedCount != 1 {
		t.Fatalf("admin revoke affected %d", out.AffectedCount)
	}
	expect(t, s.send(t, "admin", "DELETE", "/admin/tokens/"+viewerToken.Id, "revoke-any", struct{}{}), 200)
	otherWS := s.value(t, `INSERT INTO workspaces(name) VALUES ('Other') RETURNING id`)
	otherUser := s.value(t, `INSERT INTO users(name,email,password_hash) VALUES ('other','other@example.test','unused') RETURNING id`)
	s.exec(t, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'member')`, otherWS, otherUser)
	otherToken := s.value(t, `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,scopes,expires_at)
		VALUES ($1,$2,'other','still_pat_abcdef',sha256('other-token'::bytea),ARRAY['read'],now()+interval '1 day') RETURNING id`, otherWS, otherUser)
	expect(t, s.send(t, "admin", "DELETE", "/admin/tokens/"+otherToken, "cross", struct{}{}), 404)
	expect(t, s.send(t, "admin", "DELETE", "/account/tokens/"+otherToken, "cross-own", struct{}{}), 404)
}

func TestAuthenticateValidationEffectiveScopesAndLastUsed(t *testing.T) {
	s := setup(t)
	adminTok := s.token(t, "admin", "admin-token", input("Admin token", []api.TokenScope{"admin", "read", "write"}, 30))
	adminSecret := checkSecret(t, adminTok)
	tok, err := tokens.Authenticate(t.Context(), s.db, adminSecret)
	if err != nil {
		t.Fatal(err)
	}
	if tok.ID != adminTok.Id || tok.WorkspaceID != s.ws || tok.UserID != s.admin || tok.Role != "admin" ||
		fmt.Sprint(tok.Scopes) != "[read write admin]" || tok.Principal.UserID() != s.admin || tok.Principal.WorkspaceID() != s.ws {
		t.Fatalf("bad token: %+v", tok)
	}
	// last_used_at updates at most once every five minutes.
	var last *time.Time
	if err := s.db.QueryRow(t.Context(), `SELECT last_used_at FROM personal_tokens WHERE id=$1`, adminTok.Id).Scan(&last); err != nil || last == nil {
		t.Fatalf("last_used_at not set: %v", err)
	}
	firstUse := *last
	if firstUse.Before(time.Now().Add(-time.Minute)) {
		t.Fatal("last_used_at not near now")
	}
	s.exec(t, `UPDATE personal_tokens SET last_used_at=statement_timestamp()-interval '1 minute' WHERE id=$1`, adminTok.Id)
	if err := s.db.QueryRow(t.Context(), `SELECT last_used_at FROM personal_tokens WHERE id=$1`, adminTok.Id).Scan(&last); err != nil {
		t.Fatal(err)
	}
	recent := *last
	if _, err := tokens.Authenticate(t.Context(), s.db, adminSecret); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(t.Context(), `SELECT last_used_at FROM personal_tokens WHERE id=$1`, adminTok.Id).Scan(&last); err != nil || !last.Equal(recent) {
		t.Fatalf("last_used_at changed inside five minutes: %v vs %v", last, recent)
	}
	beforeOld := time.Now().Add(-10 * time.Minute)
	s.exec(t, `UPDATE personal_tokens SET last_used_at=$2 WHERE id=$1`, adminTok.Id, beforeOld)
	if _, err := tokens.Authenticate(t.Context(), s.db, adminSecret); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(t.Context(), `SELECT last_used_at FROM personal_tokens WHERE id=$1`, adminTok.Id).Scan(&last); err != nil || last == nil || !last.After(beforeOld) {
		t.Fatalf("last_used_at did not refresh: %v %v", last, err)
	}
	// Malformed and unknown secrets all return the same sentinel.
	body := strings.TrimPrefix(adminSecret, "still_pat_")
	for _, bad := range []string{
		"", "still_pat_", "STILL_PAT_" + body, "still_pat_" + body[:42], "still_pat_" + body + "A",
		"still_pat_" + strings.Repeat("!", 43), "still_pat_" + strings.Repeat("A", 42) + "B",
		"still_pat_" + strings.Repeat("A", 43), adminSecret + "\n",
	} {
		if _, err := tokens.Authenticate(t.Context(), s.db, bad); err != tokens.ErrInvalid {
			t.Fatalf("secret %q: want ErrInvalid, got %v", bad, err)
		}
	}
	// Database failures are different and wrapped.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tokens.Authenticate(ctx, s.db, "still_pat_"+strings.Repeat("A", 43)); err == nil || err == tokens.ErrInvalid {
		t.Fatalf("database failure not distinct: %v", err)
	}
	// Expiry boundary uses database time: at expires_at it is expired.
	s.exec(t, `UPDATE personal_tokens SET expires_at=statement_timestamp()+interval '5 minutes' WHERE id=$1`, adminTok.Id)
	if _, err := tokens.Authenticate(t.Context(), s.db, adminSecret); err != nil {
		t.Fatalf("token should be live before expiry: %v", err)
	}
	s.exec(t, `UPDATE personal_tokens SET created_at=statement_timestamp()-interval '1 hour',expires_at=statement_timestamp() WHERE id=$1`, adminTok.Id)
	if _, err := tokens.Authenticate(t.Context(), s.db, adminSecret); err != tokens.ErrInvalid {
		t.Fatalf("token at expiry boundary: %v", err)
	}
	// Role changes lower effective scopes without revoking the token.
	live := s.token(t, "admin", "role-token", input("Role token", []api.TokenScope{"read", "write", "admin"}, 30))
	liveSecret := checkSecret(t, live)
	s.exec(t, `UPDATE memberships SET role='member',version=version+1,auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2`, s.ws, s.admin)
	lowered, err := tokens.Authenticate(t.Context(), s.db, liveSecret)
	if err != nil || lowered.Role != "member" || fmt.Sprint(lowered.Scopes) != "[read write]" {
		t.Fatalf("member scopes: %+v %v", lowered, err)
	}
	s.exec(t, `UPDATE memberships SET role='viewer',version=version+1,auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2`, s.ws, s.admin)
	viewer, err := tokens.Authenticate(t.Context(), s.db, liveSecret)
	if err != nil || viewer.Role != "viewer" || fmt.Sprint(viewer.Scopes) != "[read]" {
		t.Fatalf("viewer scopes: %+v %v", viewer, err)
	}
	s.exec(t, `UPDATE memberships SET role='admin',version=version+1,auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2`, s.ws, s.admin)
	// Two-step policy required but not enrolled.
	memberTok := s.token(t, "member", "member-token", input("Member token", []api.TokenScope{"read", "write"}, 30))
	memberSecret := checkSecret(t, memberTok)
	s.exec(t, `UPDATE workspaces SET require_totp=true WHERE id=$1`, s.ws)
	if _, err := tokens.Authenticate(t.Context(), s.db, memberSecret); err != tokens.ErrInvalid {
		t.Fatalf("policy unmet: %v", err)
	}
	s.exec(t, `INSERT INTO totp_factors(workspace_id,user_id,secret_ciphertext,last_step) VALUES ($1,$2,decode(repeat('00',32),'hex'),1)`, s.ws, s.member)
	if _, err := tokens.Authenticate(t.Context(), s.db, memberSecret); err != nil {
		t.Fatalf("policy met: %v", err)
	}
	s.exec(t, `UPDATE workspaces SET require_totp=false WHERE id=$1`, s.ws)
}

func TestActiveTokenLimitAndConcurrentCreation(t *testing.T) {
	s := setup(t)
	// Seed 19 active tokens directly.
	s.exec(t, `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,scopes,expires_at)
		SELECT $1,$2,'seed-'||i,'still_pat_abcdef',sha256(convert_to('seed-'||i,'UTF8')),ARRAY['read'],now()+interval '10 days'
		FROM generate_series(1,19) i`, s.ws, s.member)
	expect(t, s.create(t, "member", "twentieth", input("Twentieth", nil, 10)), 201)
	limitResp := s.create(t, "member", "twenty-first", input("Twenty-first", nil, 10))
	expect(t, limitResp, 409)
	if !strings.Contains(limitResp.body, "20") {
		t.Fatalf("limit error unclear: %s", limitResp.body)
	}
	// Expired and revoked tokens do not count.
	s.exec(t, `UPDATE personal_tokens SET created_at=now()-interval '2 days',expires_at=now()-interval '1 day'
		WHERE workspace_id=$1 AND user_id=$2 AND name='seed-1'`, s.ws, s.member)
	expect(t, s.create(t, "member", "after-expiry", input("After expiry", nil, 10)), 201)
	// Concurrent creation at the limit: exactly one succeeds and none exceed 20.
	// Remove one active token to leave 19, then race five creations.
	activeID := s.value(t, `SELECT id FROM personal_tokens WHERE workspace_id=$1 AND user_id=$2
		AND revoked_at IS NULL AND expires_at>now() LIMIT 1`, s.ws, s.member)
	s.exec(t, `UPDATE personal_tokens SET revoked_at=now(),revoked_by=$2 WHERE id=$1`, activeID, s.member)
	const racers = 5
	start := make(chan struct{})
	results := make(chan response, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results <- s.request("member", "POST", "/account/tokens", fmt.Sprintf("race-%d", i),
				input(fmt.Sprintf("Race %d", i), nil, 10))
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	createdCount, conflictCount := 0, 0
	for r := range results {
		switch r.status {
		case 201:
			createdCount++
		case 409:
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent status %d: %s", r.status, r.body)
		}
	}
	if createdCount != 1 || conflictCount != racers-1 {
		t.Fatalf("concurrent creates: %d created, %d conflicts", createdCount, conflictCount)
	}
	var active int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM personal_tokens
		WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL AND expires_at>now()`, s.ws, s.member).Scan(&active); err != nil || active != 20 {
		t.Fatalf("active tokens after race: %d %v", active, err)
	}
}

func TestDeactivationRevokesTokensForGood(t *testing.T) {
	s := setup(t)
	first := s.token(t, "member", "life-1", input("Life one", []api.TokenScope{"read"}, 30))
	firstSecret := checkSecret(t, first)
	second := s.token(t, "member", "life-2", input("Life two", []api.TokenScope{"read"}, 30))
	secondSecret := checkSecret(t, second)

	// Deactivate through the real admin route. Deactivation blocks at once.
	var version int64
	if err := s.db.QueryRow(t.Context(), `SELECT version FROM memberships WHERE workspace_id=$1 AND user_id=$2`, s.ws, s.member).Scan(&version); err != nil {
		t.Fatal(err)
	}
	expect(t, s.send(t, "admin", "PATCH", "/admin/people/"+s.member, "deactivate",
		api.UpdateMemberInput{Role: "member", Active: false, ExpectedVersion: version}), 200)
	if _, err := tokens.Authenticate(t.Context(), s.db, firstSecret); err != tokens.ErrInvalid {
		t.Fatalf("deactivated member token: %v", err)
	}
	// Reactivate immediately without another token call: old tokens stay dead.
	if err := s.db.QueryRow(t.Context(), `SELECT version FROM memberships WHERE workspace_id=$1 AND user_id=$2`, s.ws, s.member).Scan(&version); err != nil {
		t.Fatal(err)
	}
	expect(t, s.send(t, "admin", "PATCH", "/admin/people/"+s.member, "reactivate",
		api.UpdateMemberInput{Role: "member", Active: true, ExpectedVersion: version}), 200)
	for _, secret := range []string{firstSecret, secondSecret} {
		if _, err := tokens.Authenticate(t.Context(), s.db, secret); err != tokens.ErrInvalid {
			t.Fatalf("reactivation revived old token: %v", err)
		}
	}
	// A newly issued token after reactivation works.
	s.login(t, s.member, "member-new")
	fresh := s.token(t, "member-new", "life-fresh", input("Fresh", []api.TokenScope{"read"}, 30))
	if _, err := tokens.Authenticate(t.Context(), s.db, checkSecret(t, fresh)); err != nil {
		t.Fatalf("fresh token after reactivation: %v", err)
	}
}

// The executor runs the API handler with the token's principal; revoking the
// token between authentication and the transaction stops the change.
func TestRevocationBetweenAuthenticationAndTransaction(t *testing.T) {
	s := setup(t)
	// The API routes used by the tools, without the browser shell/guard.
	projects.Register(s.mux, s.db)
	issues.Register(s.mux, s.db)
	inbox.Register(s.mux, s.db)
	auth.Register(s.mux, s.db, false)
	exec := tools.New(s.mux)
	adminP := auth.CredentialPrincipal(s.ws, s.admin, func(context.Context, auth.Querier) (bool, error) { return true, nil })
	allScopes := []tools.Scope{tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin}
	proj := exec.Run(t.Context(), tools.Call{
		Tool: "create_project", Arguments: json.RawMessage(`{"key":"APP","name":"App","leadId":"` + s.admin + `","visibility":"workspace"}`),
		Principal: adminP, Scopes: allScopes, Origin: change.MCP, Key: "project",
	})
	if proj.Err != nil {
		t.Fatalf("create project: %+v", proj.Err)
	}
	var column string
	if err := s.db.QueryRow(t.Context(), `SELECT c.id FROM columns c JOIN projects p ON p.id=c.project_id WHERE p.key='APP' ORDER BY c.position LIMIT 1`).Scan(&column); err != nil {
		t.Fatal(err)
	}
	made := s.token(t, "member", "exec-token", input("Executor token", []api.TokenScope{"read", "write"}, 30))
	secret := checkSecret(t, made)
	tok, err := tokens.Authenticate(t.Context(), s.db, secret)
	if err != nil {
		t.Fatal(err)
	}
	// A live token can run a read tool through its principal.
	ok := exec.Run(t.Context(), tools.Call{
		Tool: "get_context", Arguments: json.RawMessage(`{}`), Principal: tok.Principal,
		Scopes: tok.Scopes, Origin: change.MCP, Key: "context",
	})
	if ok.Err != nil {
		t.Fatalf("live token tool failed: %+v", ok.Err)
	}
	// Hold the workspace lock so the tool transaction waits after authentication.
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var locked string
	if err := tx.QueryRow(t.Context(), `SELECT id FROM workspaces WHERE id=$1 FOR UPDATE`, s.ws).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	type callResult struct{ res tools.Result }
	done := make(chan callResult, 1)
	go func() {
		done <- callResult{exec.Run(t.Context(), tools.Call{
			Tool:      "create_issue",
			Arguments: json.RawMessage(`{"project":"APP","title":"Blocked","columnId":"` + column + `"}`),
			Principal: tok.Principal, Scopes: tok.Scopes, Origin: change.MCP, Key: "issue-after-revoke",
		})}
	}()
	time.Sleep(150 * time.Millisecond)
	s.exec(t, `UPDATE personal_tokens SET revoked_at=statement_timestamp(),revoked_by=$2 WHERE id=$1`, made.Id, s.member)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	result := (<-done).res
	if result.Err == nil || result.Err.Code != "unauthorized" || len(result.Completed) != 0 {
		t.Fatalf("revoked token still ran a tool: %+v %+v", result.Err, result.Completed)
	}
	s.check(t, `SELECT NOT EXISTS(SELECT FROM issues WHERE title='Blocked')`)
	// A token as a Bearer header does not authenticate ordinary API routes.
	bearer := httptest.NewRequest("GET", "/api/v1/me", nil)
	bearer.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, bearer)
	if w.Code != 401 {
		t.Fatalf("bearer on ordinary API answered %d: %s", w.Code, w.Body.String())
	}
	// Token routes are browser-only and refuse in-process principals.
	ctx := auth.WithPrincipal(t.Context(), tok.Principal)
	r := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/account/tokens", nil)
	w = httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("token route accepted a principal: %d %s", w.Code, w.Body.String())
	}
}
