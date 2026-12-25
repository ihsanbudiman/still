package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/testdb"
)

const matrixOrigin = "https://still.test"
const matrixPassword = "synthetic-matrix-password"

// Only the object store is substituted. The application still authenticates,
// validates, stores metadata, checks references and verifies downloaded bytes.
type matrixStore map[string][]byte

func (s matrixStore) Put(_ context.Context, key string, data []byte) error {
	s[key] = bytes.Clone(data)
	return nil
}

func (s matrixStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	if data, ok := s[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return nil, os.ErrNotExist
}

func (s matrixStore) Delete(_ context.Context, key string) error {
	delete(s, key)
	return nil
}

type permissionMatrix struct {
	t             *testing.T
	db            *pgxpool.Pool
	h             http.Handler
	role, session string
	seen          map[string]bool
	seq           int
}

func TestPermissionMatrix(t *testing.T) {
	for _, role := range []string{"admin", "member", "viewer"} {
		t.Run(role, func(t *testing.T) {
			m := newPermissionMatrix(t, role)
			m.identity()
			m.administration()
			board := m.project()
			m.workflow(board)
			m.issues(board)
			m.assistant()
			m.account()
			for id := range permissionRoutes {
				if !m.seen[id] {
					t.Errorf("%s not exercised for %s", id, role)
				}
			}
		})
	}
}

func newPermissionMatrix(t *testing.T, role string) *permissionMatrix {
	t.Helper()
	db := testdb.New(t)
	m := &permissionMatrix{t: t, db: db, role: role, seen: map[string]bool{}}
	m.exec(`INSERT INTO workspaces(name) VALUES ('Home'),('Elsewhere');
		INSERT INTO users(name,email,password_hash)
		SELECT n,n||'@example.test','unused' FROM unnest(ARRAY['admin','member','viewer','peer','hidden','outside']) n;
		INSERT INTO memberships(workspace_id,user_id,role)
		SELECT w.id,u.id,CASE WHEN u.name IN ('hidden','outside') THEN 'admin' WHEN u.name='peer' THEN 'viewer' ELSE u.name END
		FROM users u JOIN workspaces w ON (u.name='outside')=(w.name='Elsewhere');
		INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		SELECT sha256(convert_to(u.name,'UTF8')),m.workspace_id,u.id,now()+interval '1 hour'
		FROM memberships m JOIN users u ON u.id=m.user_id;`)
	m.exec(`UPDATE users SET password_hash=$1 WHERE name=$2`, auth.HashPassword(matrixPassword), role)
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("cd", 32))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte(shellHTML), 0600); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { web.Close() })
	m.h, err = NewApplication(web, "matrix", db.Ping, db, matrixOrigin, nil, matrixStore{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *permissionMatrix) exec(sql string, args ...any) {
	m.t.Helper()
	if _, err := m.db.Exec(m.t.Context(), sql, args...); err != nil {
		m.t.Fatal(err)
	}
}

func (m *permissionMatrix) value(sql string, args ...any) string {
	m.t.Helper()
	var value string
	if err := m.db.QueryRow(m.t.Context(), sql, args...).Scan(&value); err != nil {
		m.t.Fatal(err)
	}
	return value
}

func (m *permissionMatrix) user(name string) string {
	m.t.Helper()
	return m.value(`SELECT id FROM users WHERE name=$1`, name)
}

// Negative probes precede the write, while its IDs, versions, proof and
// preview are live. An admin performs denied steps to supply the same real
// objects for subsequent steps (e.g. a viewer reads but cannot create a Doc).
func (m *permissionMatrix) run(id, target string, in, out any) {
	m.t.Helper()
	route, ok := permissionRoutes[id]
	if !ok {
		m.t.Fatalf("unknown operation %s", id)
	}
	m.seen[id] = true
	actor := m.role
	if route.scope == publicRoute {
		actor = ""
	} else {
		m.send("", id, target, in, 401, nil)
	}
	switch route.scope {
	case projectAdmin, projectEditor, projectReader:
		m.send("hidden", id, target, in, 404, nil)
		m.send("outside", id, target, in, 404, nil)
	case workspaceAdmin:
		if strings.Contains(route.path, "{id}") || id == "createProject" {
			m.send("outside", id, target, in, 404, nil)
		}
	case publicRoute, self:
	default:
		m.t.Fatalf("missing permission for %s", id)
	}
	adminOnly := route.scope == workspaceAdmin || route.scope == projectAdmin
	if (adminOnly && actor != "admin") || (route.scope == projectEditor && actor == "viewer") {
		m.send(actor, id, target, in, 403, nil)
		actor = "admin"
	}
	m.send(actor, id, target, in, route.success, out)
}

func (m *permissionMatrix) send(actor, id, target string, in any, want int, out any) {
	m.t.Helper()
	t := m.t
	route := permissionRoutes[id]
	path := strings.NewReplacer("{key}", "PX", "{number}", "1", "{id}", target).Replace(route.path)
	switch id {
	case "searchIssues":
		path += "?project=PX&q=Needle"
	case "getDocVersion":
		path += "?version=1"
	}
	var body bytes.Buffer
	contentType := "application/json"
	if id == "uploadIssueAttachment" || id == "uploadDocAttachment" {
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", "note.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(part, "matrix attachment"); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		contentType = form.FormDataContentType()
	} else if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequestWithContext(t.Context(), route.method, path, &body)
	r.Header.Set("Origin", matrixOrigin)
	if actor != "" {
		token := actor
		if actor == m.role {
			token = m.session
		}
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	if route.method != "GET" {
		m.seq++
		r.Header.Set("Content-Type", contentType)
		r.Header.Set("Idempotency-Key", fmt.Sprintf("matrix-%d", m.seq))
	}
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, r)
	if actor == "hidden" || actor == "outside" {
		for _, marker := range []string{`"PX"`, `"PX-`, `"Changed"`, `"Needle"`, `matrix attachment`} {
			if bytes.Contains(w.Body.Bytes(), []byte(marker)) {
				t.Fatalf("%s disclosed project data in raw response to %s", id, actor)
			}
		}
	}
	if w.Code != want || want >= 400 {
		var problem api.APIError
		_ = json.Unmarshal(w.Body.Bytes(), &problem)
		code := map[int]string{401: "unauthorized", 403: "forbidden", 404: "not_found", 409: "not_configured"}[want]
		if want == 400 {
			code = "invalid_link"
			if id == "completeChallenge" {
				code = "invalid_proof"
			}
		}
		if w.Code != want || problem.Code != code || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s as %q: want %d %s, got %d %s", id, actor, want, code, w.Code, problem.Code)
		}
		return
	}
	if id == "downloadAttachment" && w.Body.String() != "matrix attachment" {
		t.Fatal("wrong attachment content")
	}
	if out != nil {
		// Unmarshal reuses slices and leaves omitted fields in their elements
		// untouched. Never inherit e.g. an authorized audit entry's projectKey.
		reflect.ValueOf(out).Elem().SetZero()
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if actor == m.role || id == "login" {
		for _, c := range w.Result().Cookies() {
			if c.Name == auth.CookieName {
				m.session = c.Value
			}
		}
	}
}

// No AI provider is configured here, so an allowed assistant call stops at a
// state check after its access rules passed.
func (m *permissionMatrix) assistant() {
	const id = "11111111-1111-4111-8111-111111111111"
	self := []struct {
		id, target string
		in         any
		want       int
	}{
		{"getAssistant", "", nil, 200},
		{"listConversations", "", nil, 200},
		{"getConversation", id, nil, 404},
		{"deleteConversation", id, struct{}{}, 404},
		{"sendAssistantMessage", "", api.SendAssistantMessageInput{Text: "hello"}, 409},
		{"continueConversation", id, nil, 404},
		{"decideAssistantAction", id, api.AssistantDecisionInput{Decision: api.Approve}, 404},
		{"listMyTokens", "", nil, 200},
		{"createToken", "", api.CreateTokenInput{Name: "Synthetic", ExpiresInDays: 30}, 201},
		{"revokeMyToken", id, struct{}{}, 404},
	}
	for _, r := range self {
		m.seen[r.id] = true
		m.send("", r.id, r.target, r.in, 401, nil)
		m.send(m.role, r.id, r.target, r.in, r.want, nil)
	}
	admin := []struct {
		id, target string
		in         any
		want       int
	}{
		{"getAiSettings", "", nil, 200},
		{"updateAiSettings", "", api.UpdateAiSettingsInput{Enabled: false, DailyMessagesPerUser: 100, MonthlyTokens: 5000000, TokenMaxDays: 90, ExpectedVersion: 1}, 200},
		{"checkAiModel", "", api.CheckAiModelInput{Model: "test-model"}, 409},
		{"getAiUsage", "", nil, 200},
		{"listAllTokens", "", nil, 200},
		{"revokeAnyToken", id, struct{}{}, 404},
	}
	for _, r := range admin {
		m.seen[r.id] = true
		m.send("", r.id, r.target, r.in, 401, nil)
		if m.role != "admin" {
			m.send(m.role, r.id, r.target, r.in, 403, nil)
		}
		m.send("admin", r.id, r.target, r.in, r.want, nil)
	}
}
