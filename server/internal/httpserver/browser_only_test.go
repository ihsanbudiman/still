package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"still/internal/auth"
	"still/internal/testdb"
)

type browserRoute struct {
	id, method, path string
	admin            bool
}

var browserRoutes = []browserRoute{
	{"getAssistant", "GET", "/api/v1/assistant", false},
	{"listConversations", "GET", "/api/v1/assistant/conversations", false},
	{"getConversation", "GET", "/api/v1/assistant/conversations/11111111-1111-4111-8111-111111111111", false},
	{"deleteConversation", "DELETE", "/api/v1/assistant/conversations/11111111-1111-4111-8111-111111111111", false},
	{"sendAssistantMessage", "POST", "/api/v1/assistant/messages", false},
	{"continueConversation", "POST", "/api/v1/assistant/conversations/11111111-1111-4111-8111-111111111111/continue", false},
	{"decideAssistantAction", "POST", "/api/v1/assistant/actions/11111111-1111-4111-8111-111111111111/decision", false},
	{"getAiSettings", "GET", "/api/v1/admin/ai", true},
	{"updateAiSettings", "PATCH", "/api/v1/admin/ai", true},
	{"checkAiModel", "POST", "/api/v1/admin/ai/check", true},
	{"getAiUsage", "GET", "/api/v1/admin/ai/usage", true},
	{"getGithubConnection", "GET", "/api/v1/admin/github", true},
	{"saveGithubConnection", "PUT", "/api/v1/admin/github", true},
	{"disconnectGithub", "DELETE", "/api/v1/admin/github", true},
	{"syncGithubConnection", "POST", "/api/v1/admin/github/sync", true},
	{"linkGithubRepository", "PUT", "/api/v1/admin/github/repositories/11111111-1111-4111-8111-111111111111", true},
	{"listAgents", "GET", "/api/v1/admin/agents", true},
	{"createAgent", "POST", "/api/v1/admin/agents", true},
	{"updateAgent", "PUT", "/api/v1/admin/agents/11111111-1111-4111-8111-111111111111", true},
	{"deleteAgent", "DELETE", "/api/v1/admin/agents/11111111-1111-4111-8111-111111111111", true},
	{"pauseAgent", "PUT", "/api/v1/admin/agents/11111111-1111-4111-8111-111111111111/paused", true},
	{"testAgent", "POST", "/api/v1/admin/agents/11111111-1111-4111-8111-111111111111/test", true},
	{"createAgentProvider", "POST", "/api/v1/admin/agent-providers", true},
	{"updateAgentProvider", "PUT", "/api/v1/admin/agent-providers/example", true},
	{"deleteAgentProvider", "DELETE", "/api/v1/admin/agent-providers/example", true},
	{"getAgentConnection", "GET", "/api/v1/admin/agent-connection", true},
	{"saveAgentConnection", "PUT", "/api/v1/admin/agent-connection", true},
	{"deleteAgentConnection", "DELETE", "/api/v1/admin/agent-connection", true},
	{"testAgentConnection", "POST", "/api/v1/admin/agent-connection/test", true},
	{"getProjectAgents", "GET", "/api/v1/projects/WR/agents", false},
	{"updateProjectAgents", "PUT", "/api/v1/projects/WR/agents", false},
	{"getProjectAgentActivity", "GET", "/api/v1/projects/WR/agents/activity", false},
	{"listProjectAgentSessions", "GET", "/api/v1/projects/WR/agents/sessions", false},
	{"previewProjectAutoPickup", "GET", "/api/v1/projects/WR/agents/preview", false},
	{"setProjectAgentsPaused", "PUT", "/api/v1/projects/WR/agents/paused", false},
	{"tickProjectAutoPickup", "POST", "/api/v1/projects/WR/agents/tick", false},
	{"setIssueAgentHold", "PUT", "/api/v1/issues/11111111-1111-4111-8111-111111111111/agent-hold", false},
	{"listAdminAgentSessions", "GET", "/api/v1/admin/agent-sessions", true},
	{"setAdminAgentsPaused", "PUT", "/api/v1/admin/agents-paused", true},
	{"getIssueDelegation", "GET", "/api/v1/issues/11111111-1111-4111-8111-111111111111/delegation", false},
	{"delegateIssue", "POST", "/api/v1/issues/11111111-1111-4111-8111-111111111111/delegation", false},
	{"getAgentSession", "GET", "/api/v1/agent-sessions/11111111-1111-4111-8111-111111111111", false},
	{"replyToAgent", "POST", "/api/v1/agent-sessions/11111111-1111-4111-8111-111111111111/reply", false},
	{"stopAgentSession", "POST", "/api/v1/agent-sessions/11111111-1111-4111-8111-111111111111/stop", false},
	{"advanceAgentSession", "POST", "/api/v1/agent-sessions/11111111-1111-4111-8111-111111111111/advance", false},
	{"listMyTokens", "GET", "/api/v1/account/tokens", false},
	{"createToken", "POST", "/api/v1/account/tokens", false},
	{"revokeMyToken", "DELETE", "/api/v1/account/tokens/11111111-1111-4111-8111-111111111111", false},
	{"listAllTokens", "GET", "/api/v1/admin/tokens", true},
	{"revokeAnyToken", "DELETE", "/api/v1/admin/tokens/11111111-1111-4111-8111-111111111111", true},
}

func TestBrowserOnlyRouteAccess(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('Synthetic');
		INSERT INTO users(name,email,password_hash)
		SELECT n,n||'@example.test','unused' FROM unnest(ARRAY['admin','member']) n;
		INSERT INTO memberships(workspace_id,user_id,role)
		SELECT w.id,u.id,u.name FROM workspaces w, users u;
		INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		SELECT sha256(convert_to(u.name,'UTF8')),m.workspace_id,u.id,now()+interval '1 hour'
		FROM memberships m JOIN users u ON u.id=m.user_id;`); err != nil {
		t.Fatal(err)
	}
	var ws, adminID string
	if err := pool.QueryRow(ctx, `SELECT w.id,u.id FROM workspaces w, users u WHERE u.name='admin'`).Scan(&ws, &adminID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte(shellHTML), 0600); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	app, err := NewApplication(web, "test", pool.Ping, pool, matrixOrigin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(h http.Handler, actor, method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", matrixOrigin)
		if actor != "" {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, route := range browserRoutes {
		if w := send(app, "", route.method, route.path); w.Code != 401 {
			t.Fatalf("%s without session: %d %s", route.id, w.Code, w.Body.String())
		}
		// The empty body may be refused first; the permission matrix sends real input.
		if w := send(app, "member", route.method, route.path); w.Code == 401 || w.Code >= 500 ||
			w.Code != 400 && (w.Code == 403) != route.admin {
			t.Fatalf("%s as member: %d %s", route.id, w.Code, w.Body.String())
		}
		if w := send(app, "admin", route.method, route.path); w.Code == 401 || w.Code == 403 || w.Code >= 500 {
			t.Fatalf("%s as admin: %d %s", route.id, w.Code, w.Body.String())
		}
		// In-process tools carry a trusted principal; browser-only routes
		// refuse it even when it names an administrator.
		p := auth.CredentialPrincipal(ws, adminID, func(context.Context, auth.Querier) (bool, error) { return true, nil })
		r := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, p), route.method, route.path, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		app.API.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s in-process: %d %s", route.id, w.Code, w.Body.String())
		}
	}
	mcp := httptest.NewRequestWithContext(auth.WithPrincipal(ctx,
		auth.CredentialPrincipal(ws, adminID, func(context.Context, auth.Querier) (bool, error) { return true, nil })),
		"POST", "/mcp", strings.NewReader(`{}`))
	mw := httptest.NewRecorder()
	app.API.ServeHTTP(mw, mcp)
	if mw.Code != 403 {
		t.Fatalf("/mcp in-process: %d %s", mw.Code, mw.Body.String())
	}
}
