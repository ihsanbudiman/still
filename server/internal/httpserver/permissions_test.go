package httpserver

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/github"
	"still/internal/github/githubtest"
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

const matrixGithubSecret = "matrix-webhook-secret"

type permissionMatrix struct {
	t             *testing.T
	db            *pgxpool.Pool
	h             http.Handler
	role, session string
	seen          map[string]bool
	seq           int
	githubFake    *githubtest.Fake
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
			m.github()
			m.agents()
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
	m.githubFake = githubtest.New()
	t.Cleanup(m.githubFake.Close)
	m.h, err = NewApplication(web, "matrix", db.Ping, db, matrixOrigin, nil, matrixStore{},
		ApplicationOptions{
			GitHub: github.NewService(db, github.Options{BaseURL: m.githubFake.URL()}),
			Agents: agents.NewService(db, agents.Options{Runner: agents.RunnerFake}),
		})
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
	if id == "receiveGithubWebhook" {
		mac := hmac.New(sha256.New, []byte(matrixGithubSecret))
		_, _ = mac.Write(body.Bytes())
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-GitHub-Event", "pull_request")
		r.Header.Set("X-GitHub-Delivery", fmt.Sprintf("matrix-delivery-%d", m.seq))
		r.Header.Set("X-GitHub-Hook-Installation-Target-Type", "integration")
		r.Header.Set("X-GitHub-Hook-Installation-Target-ID", strconv.FormatInt(m.githubFake.AppID, 10))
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

func (m *permissionMatrix) github() {
	m.githubFake.AddInstallation(1001, false)
	m.githubFake.AddRepository(1001, 9001, "example/synthetic", "main")
	key := string(m.githubFake.PrivateKeyPEM)
	secret := matrixGithubSecret
	m.run("saveGithubConnection", "", api.SaveGithubConnectionInput{
		AppId: m.githubFake.AppID, PrivateKey: &key, WebhookSecret: &secret, ExpectedVersion: 1,
	}, nil)
	m.run("getGithubConnection", "", nil, nil)
	m.run("syncGithubConnection", "", api.GithubVersionInput{ExpectedVersion: 2}, nil)

	projectID := m.value(`SELECT id FROM projects WHERE key='PX'`)
	repoID := m.value(`SELECT id FROM github_repositories WHERE workspace_id=(SELECT workspace_id FROM projects WHERE id=$1) AND external_id=9001`, projectID)
	base := "main"
	m.run("linkGithubRepository", repoID, api.LinkGithubRepositoryInput{
		Links: []api.GithubRepositoryLinkInput{{ProjectId: projectID, BaseBranch: &base}}, ExpectedVersion: 1,
	}, nil)
	m.run("getProjectGithub", "", nil, nil)
	columnID := m.value(`SELECT id FROM columns WHERE project_id=$1 ORDER BY position LIMIT 1`, projectID)
	column2 := m.value(`SELECT id FROM columns WHERE project_id=$1 ORDER BY position OFFSET 1 LIMIT 1`, projectID)
	m.run("saveGithubRules", "", api.SaveGithubRulesInput{
		ExpectedVersion: 1,
		Rules: []api.GithubRule{
			{Event: api.GithubBranchCreated, ColumnId: &columnID, Enabled: true},
			{Event: api.GithubPullOpened, ColumnId: &column2, Enabled: true},
			{Event: api.GithubPullMerged, ColumnId: &column2, Enabled: false},
			{Event: api.GithubPullClosed, ColumnId: nil, Enabled: false},
		},
	}, nil)
	issueID := m.value(`SELECT id FROM issues WHERE project_id=$1 AND number=1`, projectID)
	m.run("getIssueDevelopment", issueID, nil, nil)
	m.run("createIssueBranch", issueID, api.CreateIssueBranchInput{
		RepositoryId: repoID, Name: "PX-1-matrix",
	}, nil)
	m.run("receiveGithubWebhook", "", map[string]any{
		"repository": map[string]any{"id": 9001},
	}, nil)
	m.run("disconnectGithub", "", api.GithubVersionInput{ExpectedVersion: 2}, nil)
}

func (m *permissionMatrix) agents() {
	projectID := m.value(`SELECT id FROM projects WHERE key='PX'`)
	issueID := m.value(`SELECT id FROM issues WHERE project_id=$1 AND number=1`, projectID)
	in := api.AgentInput{
		Name: "Calvin", AvatarColor: "#465BC9", Tool: api.AgentToolClaudeCode, Provider: "anthropic", Model: "test-model",
		KeyName: "CALVIN_KEY", MaxMinutes: 60, MaxCostCents: 500, ProjectIds: []string{projectID},
	}
	var agent api.AgentProfile
	m.run("getAgentConnection", "", nil, nil)
	m.run("saveAgentConnection", "", api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "synthetic-instabox-key", ExpectedVersion: 1}, nil)
	m.run("testAgentConnection", "", api.TestAgentConnectionInput{}, nil)
	m.run("deleteAgentConnection", "", api.ExpectedVersion{ExpectedVersion: 2}, nil)
	gateway := api.AgentProviderInput{Name: "Example", Protocol: api.AgentProtocolOpenAI, BaseUrl: "https://ai.example.com/v1", Models: []api.AgentModel{}}
	var provider api.AgentProvider
	m.run("createAgentProvider", "", gateway, &provider)
	m.run("updateAgentProvider", provider.Id, api.UpdateAgentProviderInput{Provider: gateway, ExpectedVersion: provider.Version}, &provider)
	m.run("deleteAgentProvider", provider.Id, api.ExpectedVersion{ExpectedVersion: provider.Version}, nil)
	m.run("createAgent", "", in, &agent)
	m.run("updateAgent", agent.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: agent.Version}, &agent)
	m.run("pauseAgent", agent.Id, api.PauseAgentInput{Paused: false, ExpectedVersion: agent.Version}, nil)
	m.run("testAgent", agent.Id, api.ExpectedVersion{ExpectedVersion: agent.Version}, nil)
	var directory api.AgentDirectory
	m.run("listAgents", "", nil, &directory)
	if len(directory.Items) != 1 || len(directory.Items[0].Projects) != 1 {
		m.t.Fatal("agent or its project missing")
	}
	// Another administrator without access to the private project sees that
	// one exists, not which.
	m.send("hidden", "listAgents", "", nil, 200, &directory)
	if len(directory.Items[0].Projects) != 0 || directory.Items[0].RestrictedProjects != 1 {
		m.t.Fatal("private project disclosed through an agent")
	}
	m.send("outside", "listAgents", "", nil, 200, &directory)
	if len(directory.Items) != 0 {
		m.t.Fatal("agents crossed workspaces")
	}

	var settings api.ProjectAgentSettings
	m.run("getProjectAgents", "", nil, &settings)
	m.run("updateProjectAgents", "", api.UpdateProjectAgentsInput{Instructions: "Run make check.", Repositories: []api.ProjectAgentNotesInput{}, ExpectedVersion: settings.Version}, nil)
	m.run("getProjectAgentActivity", "", nil, nil)
	m.run("listProjectAgentSessions", "", nil, nil)
	m.run("previewProjectAutoPickup", "", nil, nil)
	m.run("setProjectAgentsPaused", "", api.SetProjectAgentsPausedInput{Paused: false}, nil)
	m.run("setIssueAgentHold", issueID, api.IssueAgentHoldInput{Held: true}, nil)
	m.run("setIssueAgentHold", issueID, api.IssueAgentHoldInput{Held: false}, nil)
	m.run("tickProjectAutoPickup", "", api.EmptyAction{}, nil)
	m.run("listAdminAgentSessions", "", nil, nil)
	m.run("setAdminAgentsPaused", "", api.SetAdminAgentsPausedInput{Paused: false}, nil)

	var delegation api.IssueDelegation
	m.run("getIssueDelegation", issueID, nil, nil)
	m.run("delegateIssue", issueID, api.DelegateIssueInput{AgentId: agent.Id}, &delegation)
	session := delegation.Session.Id
	m.run("advanceAgentSession", session, struct{}{}, nil)
	var asked api.AgentSession
	m.run("advanceAgentSession", session, struct{}{}, &asked)
	m.run("replyToAgent", session, api.ReplyAgentInput{Text: "Yes, please.", ExpectedVersion: asked.Version}, nil)
	m.run("getAgentSession", session, nil, nil)
	m.run("stopAgentSession", session, struct{}{}, nil)
	m.run("deleteAgent", agent.Id, api.ExpectedVersion{ExpectedVersion: agent.Version}, nil)
}
