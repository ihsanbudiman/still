package assistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/admin"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/docs"
	"still/internal/files"
	"still/internal/inbox"
	"still/internal/issues"
	"still/internal/llm"
	"still/internal/llm/llmtest"
	"still/internal/projects"
	"still/internal/testdb"
	"still/internal/tools"
)

const chatTestOrigin = "https://still.test"

type chatMemoryStore map[string][]byte

func (s chatMemoryStore) Put(_ context.Context, key string, data []byte) error {
	s[key] = bytes.Clone(data)
	return nil
}

func (s chatMemoryStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	if data, ok := s[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return nil, os.ErrNotExist
}

func (s chatMemoryStore) Delete(_ context.Context, key string) error {
	delete(s, key)
	return nil
}

type chatSite struct {
	mu         sync.Mutex
	t          *testing.T
	db         *pgxpool.Pool
	exec       *tools.Executor
	mux        *http.ServeMux
	server     *chatServer
	fake       *llmtest.Server
	cfg        llm.Config
	provider   llm.Provider
	workspace  string
	admin      string
	member     string
	viewer     string
	boss       string
	status     api.AssistantStatus
	settings   Settings
	reserveErr error
	reserves   int
	usages     []llm.Usage
	seedKeys   int
}

func newChatSite(t *testing.T, providerName string) *chatSite {
	t.Helper()
	s := &chatSite{t: t, db: testdb.New(t), mux: http.NewServeMux()}
	s.workspace = s.value(`INSERT INTO workspaces(name,timezone) VALUES ('Home','Asia/Jakarta') RETURNING id`)
	person := func(name, role string) string {
		id := s.value(`INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`, name, name+"@example.test")
		s.execSQL(`INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.workspace, id, role)
		digest := sha256.Sum256([]byte(name))
		s.execSQL(`INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at) VALUES ($1,$2,$3,now()+interval '1 hour')`, digest[:], s.workspace, id)
		return id
	}
	s.admin = person("admin", "admin")
	s.member = person("member", "member")
	s.viewer = person("viewer", "viewer")
	s.boss = person("boss", "admin")

	s.fake = llmtest.New(t)
	s.cfg = s.fake.Config(providerName)
	provider, err := llm.New(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.provider = provider

	apiMux := http.NewServeMux()
	auth.Register(apiMux, s.db, true)
	admin.Register(apiMux, s.db, chatTestOrigin)
	projects.Register(apiMux, s.db)
	issues.RegisterWithCache(apiMux, s.db, nil)
	issues.RegisterCSV(apiMux, s.db)
	docs.Register(apiMux, s.db)
	files.Register(apiMux, s.db, chatMemoryStore{})
	inbox.Register(apiMux, s.db)
	s.exec = tools.New(apiMux)
	s.status = api.AssistantStatus{
		Enabled: true, Configured: true, Provider: s.cfg.Provider, Model: "test-model", MessagesLeftToday: 100,
	}
	s.settings = Settings{Enabled: true, Model: "test-model", DailyMessagesPerUser: 100, MonthlyTokens: 1000000, TokenMaxDays: 90, Version: 1}
	s.settings.CheckedFingerprint = settingsFingerprint(s.cfg.Provider, s.cfg.BaseURL, "test-model")
	s.server = newChatServer(Deps{Pool: s.db, Exec: s.exec, Config: &s.cfg, Provider: s.provider})
	s.server.statusFn = func(context.Context, access.Actor) (api.AssistantStatus, error) { return s.status, nil }
	s.server.reserveFn = func(context.Context, access.Actor) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.reserves++
		return s.reserveErr
	}
	s.server.recordUsageFn = func(_ context.Context, _ access.Actor, _, _ string, u llm.Usage) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.usages = append(s.usages, u)
		return nil
	}
	s.server.loadSettingsFn = func(context.Context, querier, string) (Settings, error) {
		return s.settings, nil
	}
	s.server.register(s.mux)
	return s
}

func (s *chatSite) execSQL(query string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), query, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *chatSite) value(query string, args ...any) string {
	s.t.Helper()
	var out string
	if err := s.db.QueryRow(s.t.Context(), query, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *chatSite) count(query string, args ...any) int {
	s.t.Helper()
	var out int
	if err := s.db.QueryRow(s.t.Context(), query, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *chatSite) principal(name string) auth.Principal {
	s.t.Helper()
	userID := s.value(`SELECT id FROM users WHERE name=$1`, name)
	return auth.CredentialPrincipal(s.workspace, userID, func(context.Context, auth.Querier) (bool, error) { return true, nil })
}

func (s *chatSite) runTool(actor, tool string, args map[string]any, key string) any {
	s.t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		s.t.Fatal(err)
	}
	if key == "" {
		entry, ok := tools.Find(tool)
		if ok && entry.Writes() {
			s.seedKeys++
			key = fmt.Sprintf("seed-%d", s.seedKeys)
		}
	}
	result := s.exec.Run(s.t.Context(), tools.Call{
		Tool: tool, Arguments: data, Principal: s.principal(actor),
		Scopes: []tools.Scope{tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin},
		Origin: change.Assistant, Key: key,
	})
	if result.Err != nil {
		s.t.Fatalf("seed %s: %+v", tool, result.Err)
	}
	if len(result.Content) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(result.Content))
	d.UseNumber()
	var out any
	if err := d.Decode(&out); err != nil {
		s.t.Fatalf("seed %s decode: %v", tool, err)
	}
	return out
}

func (s *chatSite) seedProject(key string) (columnID string) {
	s.t.Helper()
	s.runTool("admin", "create_project", map[string]any{
		"key": key, "name": "Project " + key, "leadId": s.admin, "visibility": "workspace",
	}, "")
	project := s.runTool("admin", "get_project", map[string]any{"project": key}, "").(map[string]any)
	columns := project["columns"].([]any)
	return columns[0].(map[string]any)["id"].(string)
}

func (s *chatSite) seedIssue(project, columnID, title, description string) map[string]any {
	s.t.Helper()
	args := map[string]any{"project": project, "title": title, "columnId": columnID}
	if description != "" {
		args["description"] = description
	}
	out := s.runTool("admin", "create_issue", args, "").(map[string]any)
	return out
}

func (s *chatSite) seedDoc(project, title, text string) map[string]any {
	s.t.Helper()
	out := s.runTool("admin", "save_doc", map[string]any{
		"action": "create", "project": project, "title": title, "text": text,
	}, "").(map[string]any)
	return out
}

func (s *chatSite) request(actor, method, path string, body any, key string) *httptest.ResponseRecorder {
	s.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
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
	return w
}

func (s *chatSite) send(actor string, body map[string]any) *httptest.ResponseRecorder {
	return s.request(actor, "POST", "/assistant/messages", body, "")
}

func (s *chatSite) continueConv(actor, id string) *httptest.ResponseRecorder {
	return s.request(actor, "POST", "/assistant/conversations/"+id+"/continue", nil, "")
}

func (s *chatSite) decide(actor, id, decision string) *httptest.ResponseRecorder {
	return s.request(actor, "POST", "/assistant/actions/"+id+"/decision", map[string]any{"decision": decision}, "")
}

type chatEvent struct {
	Name string
	Data map[string]any
	Raw  string
}

func parseSSE(t *testing.T, body string) []chatEvent {
	t.Helper()
	var events []chatEvent
	for _, block := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var name, data string
		for _, line := range strings.Split(block, "\n") {
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				name = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				data = strings.TrimPrefix(line, "data: ")
			}
		}
		if name == "" || data == "" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			t.Fatalf("bad event data %q: %v", data, err)
		}
		events = append(events, chatEvent{Name: name, Data: payload, Raw: data})
	}
	return events
}

func eventNames(events []chatEvent) []string {
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = e.Name
	}
	return names
}

func eventBy(events []chatEvent, name string) *chatEvent {
	for i := range events {
		if events[i].Name == name {
			return &events[i]
		}
	}
	return nil
}

func eventsBy(events []chatEvent, name string) []chatEvent {
	var out []chatEvent
	for _, e := range events {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

func requireStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %.500s", w.Code, want, w.Body.String())
	}
}

func decodeJSON[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v: %.500s", err, w.Body.String())
	}
	return out
}

func (s *chatSite) conversation(actor, id string) api.Conversation {
	s.t.Helper()
	w := s.request(actor, "GET", "/assistant/conversations/"+id, nil, "")
	requireStatus(s.t, w, 200)
	return decodeJSON[api.Conversation](s.t, w)
}

func (s *chatSite) actionRow(id string) chatStoredAction {
	s.t.Helper()
	var a chatStoredAction
	var argsRaw, previewRaw, resultRaw string
	err := s.db.QueryRow(s.t.Context(), `SELECT id,conversation_id,message_id,call_id,tool,arguments::text,risk,preview::text,
		status,coalesce(result::text,''),created_at,decided_at FROM ai_actions WHERE id=$1`, id).
		Scan(&a.ID, &a.ConversationID, &a.MessageID, &a.CallID, &a.Tool, &argsRaw, &a.Risk, &previewRaw,
			&a.Status, &resultRaw, &a.CreatedAt, &a.DecidedAt)
	if err != nil {
		s.t.Fatal(err)
	}
	a.Arguments = json.RawMessage(argsRaw)
	a.Preview = json.RawMessage(previewRaw)
	if resultRaw != "" && resultRaw != "null" {
		a.Result = json.RawMessage(resultRaw)
	}
	return a
}

func (s *chatSite) issueTitle(key string) string {
	s.t.Helper()
	return s.value(`SELECT i.title FROM issues i JOIN projects p ON p.id=i.project_id WHERE p.key||'-'||i.number=$1`, key)
}

func (s *chatSite) pushText(texts ...string) {
	turn := llmtest.Turn{Usage: llm.Usage{Input: 10, Output: 5}}
	turn.Text = append(turn.Text, texts...)
	s.fake.Push(turn)
}

func (s *chatSite) pushToolTurn(calls ...llm.ToolCall) {
	s.fake.Push(llmtest.Turn{Calls: calls, Usage: llm.Usage{Input: 12, Output: 7}})
}

func toolNamesFromRequest(body map[string]any) []string {
	var names []string
	switch list := body["tools"].(type) {
	case []any:
		for _, item := range list {
			m, _ := item.(map[string]any)
			if name, _ := m["name"].(string); name != "" {
				names = append(names, name)
			}
			if fn, ok := m["function"].(map[string]any); ok {
				if name, _ := fn["name"].(string); name != "" {
					names = append(names, name)
				}
			}
		}
	}
	return names
}

func toolCallsFromRequest(body map[string]any) []string {
	var out []string
	msgs, _ := body["messages"].([]any)
	for _, raw := range msgs {
		msg, _ := raw.(map[string]any)
		if calls, ok := msg["tool_calls"].([]any); ok {
			for _, c := range calls {
				cm, _ := c.(map[string]any)
				if fn, ok := cm["function"].(map[string]any); ok {
					if name, _ := fn["name"].(string); name != "" {
						out = append(out, name)
					}
				}
			}
		}
		if content, ok := msg["content"].([]any); ok {
			for _, block := range content {
				bm, _ := block.(map[string]any)
				if bm["type"] == "tool_use" {
					if name, _ := bm["name"].(string); name != "" {
						out = append(out, name)
					}
				}
			}
		}
	}
	return out
}

func hasString(list []string, want string) bool { return slices.Contains(list, want) }

func (s *chatSite) waitFor(cond func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

var _ = pgxpool.Pool{}
