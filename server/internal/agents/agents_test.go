package agents_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/admin"
	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/inbox"
	"still/internal/issues"
	"still/internal/projects"
	"still/internal/testdb"
)

type site struct {
	t                         *testing.T
	db                        *pgxpool.Pool
	service                   *agents.Service
	mux                       *http.ServeMux
	ws, owner, member, viewer string
	seq                       int
}

func setup(t *testing.T) *site { return setupRunner(t, agents.RunnerFake) }

func setupRunner(t *testing.T, runner agents.Runner) *site {
	t.Helper()
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	s := &site{t: t, db: testdb.New(t), mux: http.NewServeMux()}
	s.service = agents.NewService(s.db, agents.Options{Runner: runner})
	agents.Register(s.mux, s.service)
	admin.Register(s.mux, s.db, "https://example.test")
	auth.Register(s.mux, s.db, true)
	projects.Register(s.mux, s.db)
	issues.RegisterWithServices(s.mux, s.db, nil, s.service)
	inbox.Register(s.mux, s.db)
	s.ws = s.value(`INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.owner, s.member, s.viewer = s.person("owner", "admin"), s.person("member", "member"), s.person("viewer", "viewer")
	return s
}

func (s *site) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) value(sql string, args ...any) string {
	s.t.Helper()
	var out string
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *site) check(sql string, args ...any) {
	s.t.Helper()
	var ok bool
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&ok); err != nil {
		s.t.Fatal(err)
	}
	if !ok {
		s.t.Fatalf("failed invariant: %s", sql)
	}
}

func (s *site) person(name, role string) string {
	s.t.Helper()
	id := s.value(`INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`, name, name+"@example.test")
	s.exec(`INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.ws, id, role)
	digest := sha256.Sum256([]byte(id))
	s.exec(`INSERT INTO sessions(workspace_id,user_id,token_hash,expires_at) VALUES ($1,$2,$3,now()+interval '1 hour')`, s.ws, id, digest[:])
	return id
}

type response struct {
	status int
	body   string
}

func (s *site) sendKey(actor, method, path, key string, body any) response {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return response{w.Code, w.Body.String()}
}

func (s *site) send(actor, method, path string, body any) response {
	s.seq++
	return s.sendKey(actor, method, path, fmt.Sprintf("key-%d", s.seq), body)
}

func (s *site) get(actor, path string) response { return s.send(actor, "GET", path, nil) }

func (s *site) refuse(r response, status int, code string) {
	s.t.Helper()
	var problem api.APIError
	_ = json.Unmarshal([]byte(r.body), &problem)
	if r.status != status || problem.Code != code {
		s.t.Fatalf("want %d %s, got %d: %.300s", status, code, r.status, r.body)
	}
}

func decode[T any](s *site, r response, status int) T {
	s.t.Helper()
	var v T
	if r.status != status {
		s.t.Fatalf("want %d, got %d: %.300s", status, r.status, r.body)
	}
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		s.t.Fatal(err)
	}
	return v
}

func (s *site) project(key string, visibility api.Visibility) api.Project {
	s.t.Helper()
	return decode[api.Project](s, s.send(s.owner, "POST", "/projects", api.CreateProjectInput{Key: key, Name: key, LeadId: s.owner, Visibility: visibility}), 201)
}

func (s *site) issue(p api.Project, title string) api.Issue {
	s.t.Helper()
	column := s.value(`SELECT id FROM columns WHERE project_id=$1 AND position=0`, p.Id)
	return decode[api.Issue](s, s.send(s.owner, "POST", "/projects/"+p.Key+"/issues", api.CreateIssueInput{Title: title, ColumnId: column, AssigneeId: &s.owner}), 201)
}

func (s *site) reload(i api.Issue) api.Issue {
	s.t.Helper()
	key, _, _ := strings.Cut(i.Key, "-")
	return decode[api.Issue](s, s.get(s.owner, fmt.Sprintf("/projects/%s/issues/%d", key, i.Number)), 200)
}

func input(name string, projects ...api.Project) api.AgentInput {
	in := api.AgentInput{
		Name: name, AvatarColor: "#465BC9", Tool: api.AgentToolClaudeCode, Provider: "anthropic", Model: "claude-opus-5-6",
		KeyName: "CALVIN_KEY", Instructions: "Fix bugs. Always add a test.", MaxMinutes: 60, MaxCostCents: 500, ProjectIds: []string{},
	}
	for _, p := range projects {
		in.ProjectIds = append(in.ProjectIds, p.Id)
	}
	return in
}

func (s *site) agent(name string, projects ...api.Project) api.AgentProfile {
	s.t.Helper()
	return decode[api.AgentProfile](s, s.send(s.owner, "POST", "/admin/agents", input(name, projects...)), 201)
}

func (s *site) delegate(actor string, i api.Issue, a api.AgentProfile) api.AgentSession {
	s.t.Helper()
	out := decode[api.IssueDelegation](s, s.send(actor, "POST", "/issues/"+i.Id+"/delegation", api.DelegateIssueInput{AgentId: a.Id}), 201)
	if out.Session == nil || out.Delegate == nil || out.Delegate.Id != a.Id || out.Session.State != api.AgentSessionQueued {
		s.t.Fatalf("wrong delegation: %+v", out)
	}
	return *out.Session
}

func (s *site) advance(session string, step *api.AgentStep) api.AgentSession {
	s.t.Helper()
	return decode[api.AgentSession](s, s.send(s.owner, "POST", "/agent-sessions/"+session+"/advance", api.AdvanceAgentInput{Step: step}), 200)
}

func (s *site) detail(session string) api.AgentSessionDetail {
	s.t.Helper()
	return decode[api.AgentSessionDetail](s, s.get(s.viewer, "/agent-sessions/"+session), 200)
}

func (s *site) alerts(user string) []string {
	s.t.Helper()
	page := decode[api.InboxPage](s, s.get(user, "/inbox"), 200)
	kinds := make([]string, len(page.Items))
	for i, item := range page.Items {
		kinds[i] = item.Actor.Name + " " + item.Kind
	}
	return kinds
}

func step(s api.AgentStep) *api.AgentStep { return &s }

func TestProfileLifecycle(t *testing.T) {
	s := setup(t)
	open, private := s.project("OPEN", api.Workspace), s.project("PRIV", api.Private)
	other := s.person("other", "admin")

	s.refuse(s.get(s.member, "/admin/agents"), 403, "forbidden")
	s.refuse(s.send(s.member, "POST", "/admin/agents", input("Calvin")), 403, "forbidden")
	first := s.sendKey(s.owner, "POST", "/admin/agents", "create", input(" Calvin ", open, private))
	calvin := decode[api.AgentProfile](s, first, 201)
	if calvin.Name != "Calvin" || calvin.Version != 1 || calvin.Paused || len(calvin.Projects) != 2 || calvin.RestrictedProjects != 0 ||
		calvin.KeyName != "CALVIN_KEY" || calvin.MaxMinutes != 60 || calvin.MaxCostCents != 500 {
		t.Fatalf("wrong profile: %+v", calvin)
	}
	if again := s.sendKey(s.owner, "POST", "/admin/agents", "create", input(" Calvin ", open, private)); again != first {
		t.Fatal("a retry created another agent")
	}
	s.check(`SELECT kind='agent' AND email IS NULL AND password_hash IS NULL AND role='member' AND active
		FROM users u JOIN memberships m ON m.user_id=u.id WHERE u.id=$1`, calvin.Id)
	s.refuse(s.send(s.owner, "POST", "/admin/agents", input("calvin")), 409, "agent_name_taken")

	for name, spoil := range map[string]func(*api.AgentInput){
		"name":            func(in *api.AgentInput) { in.Name = " " },
		"avatar":          func(in *api.AgentInput) { in.AvatarColor = "red" },
		"tool":            func(in *api.AgentInput) { in.Tool = "vim" },
		"provider":        func(in *api.AgentInput) { in.Provider = "An Example" },
		"no provider":     func(in *api.AgentInput) { in.Tool, in.Provider = api.AgentToolPi, "gone" },
		"no price":        func(in *api.AgentInput) { in.Tool, in.Model = api.AgentToolPi, "claude-opus" },
		"claude provider": func(in *api.AgentInput) { in.Provider = "fireworks" },
		"model flag":      func(in *api.AgentInput) { in.Model = "--dangerous" },
		"key value":       func(in *api.AgentInput) { in.KeyName = "sk-synthetic" },
		"key name":        func(in *api.AgentInput) { in.KeyName = "a key" },
		"key hyphen":      func(in *api.AgentInput) { in.KeyName = "calvin-key" },
		"instructions":    func(in *api.AgentInput) { in.Instructions = strings.Repeat("a", 10001) },
		"minutes":         func(in *api.AgentInput) { in.MaxMinutes = 0 },
		"cost":            func(in *api.AgentInput) { in.MaxCostCents = 100001 },
		"project":         func(in *api.AgentInput) { in.ProjectIds = []string{s.owner} },
	} {
		in := input("Broken")
		spoil(&in)
		if r := s.send(s.owner, "POST", "/admin/agents", in); r.status != 400 {
			t.Errorf("%s: got %d %s", name, r.status, r.body)
		}
	}
	// An administrator without access cannot grant a private project.
	s.refuse(s.send(other, "POST", "/admin/agents", input("Sneaky", private)), 400, "invalid_request")
	s.check(`SELECT count(*)=1 FROM users WHERE kind='agent'`)

	// That administrator's edit keeps the project they cannot see.
	seen := decode[api.AgentDirectory](s, s.get(other, "/admin/agents"), 200)
	if !seen.Available || len(seen.Items) != 1 || len(seen.Items[0].Projects) != 1 || seen.Items[0].RestrictedProjects != 1 || strings.Contains(s.get(other, "/admin/agents").body, "PRIV") {
		t.Fatalf("private project disclosed or missing: %+v", seen)
	}
	in := input("Huang")
	in.Tool, in.Provider, in.Model = api.AgentToolPi, "fireworks", "accounts/fireworks/models/kimi-k3"
	s.refuse(s.send(other, "PUT", "/admin/agents/"+calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 9}), 409, "version_conflict")
	huang := decode[api.AgentProfile](s, s.send(other, "PUT", "/admin/agents/"+calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 1}), 200)
	if huang.Version != 2 || huang.Name != "Huang" || huang.Tool != api.AgentToolPi || len(huang.Projects) != 0 || huang.RestrictedProjects != 1 {
		t.Fatalf("wrong update: %+v", huang)
	}
	s.check(`SELECT count(*)=1 AND bool_and(project_id=$2) FROM project_access WHERE user_id=$1`, calvin.Id, private.Id)

	paused := decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id+"/paused", api.PauseAgentInput{Paused: true, ExpectedVersion: 2}), 200)
	if !paused.Paused || paused.Version != 3 {
		t.Fatal("not paused")
	}
	if r := decode[api.AgentTestResult](s, s.send(s.owner, "POST", "/admin/agents/"+calvin.Id+"/test", api.ExpectedVersion{ExpectedVersion: 3}), 200); !r.Ok {
		t.Fatal("test failed", r)
	}
	in.KeyName = agents.FakeMissingKey
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 3}), 200)
	if r := decode[api.AgentTestResult](s, s.send(s.owner, "POST", "/admin/agents/"+calvin.Id+"/test", api.ExpectedVersion{ExpectedVersion: 4}), 200); r.Ok || r.Message == "" {
		t.Fatal("a missing key passed the test", r)
	}
	decode[api.BatchResult](s, s.send(s.owner, "DELETE", "/admin/agents/"+calvin.Id, api.ExpectedVersion{ExpectedVersion: 4}), 200)
	s.refuse(s.send(s.owner, "DELETE", "/admin/agents/"+calvin.Id, api.ExpectedVersion{ExpectedVersion: 5}), 404, "not_found")
	s.check(`SELECT NOT active AND NOT EXISTS(SELECT FROM project_access WHERE user_id=$1) FROM memberships WHERE user_id=$1`, calvin.Id)
	s.agent("Huang") // The name is free again.

	actions := s.value(`SELECT string_agg(action,' ' ORDER BY created_at,id) FROM audit_log WHERE action LIKE 'agent.%' AND project_id IS NULL AND category='workspace'`)
	if actions != "agent.created agent.updated agent.paused agent.tested agent.updated agent.tested agent.deleted agent.created" {
		t.Fatal(actions)
	}
	s.check(`SELECT count(*)=0 FROM audit_log WHERE detail||after_state::text LIKE '%Always add%'`)
}

func TestAgentAccountsAreNotPeople(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i := s.issue(p, "Refund bug")
	a := s.agent("Calvin", p)

	for _, path := range []string{"/members", "/admin/people", "/projects/WR/settings", "/boards/" + p.DefaultBoardId + "/cards"} {
		r := s.get(s.owner, path)
		if r.status != 200 || strings.Contains(r.body, a.Id) {
			t.Fatalf("%s lists an agent or failed: %d %.300s", path, r.status, r.body)
		}
	}
	// Issue options offer the agent for delegation and mentions, never as a person.
	options := decode[api.IssueOptions](s, s.get(s.owner, "/projects/WR/issue-options"), 200)
	for _, person := range options.People {
		if person.Id == a.Id {
			t.Fatal("issue options list an agent as a person")
		}
	}
	if options.Agents == nil || len(*options.Agents) != 1 || (*options.Agents)[0].Id != a.Id {
		t.Fatal("issue options do not offer the agent", options.Agents)
	}
	s.refuse(s.send(s.owner, "PATCH", "/issues/"+i.Id, map[string]any{"changes": []map[string]any{{"field": "assigneeId", "expected": s.owner, "value": a.Id}}}), 404, "not_found")
	s.refuse(s.send(s.owner, "POST", "/projects/WR/issues", api.CreateIssueInput{Title: "X", ColumnId: i.ColumnId, AssigneeId: &a.Id}), 404, "not_found")
	s.refuse(s.send(s.owner, "POST", "/projects", api.CreateProjectInput{Key: "NO", Name: "No", LeadId: a.Id, Visibility: api.Workspace}), 404, "not_found")
	p = decode[api.Project](s, s.get(s.owner, "/projects/WR"), 200)
	s.refuse(s.send(s.owner, "PATCH", "/projects/WR/settings", api.ProjectSettingsInput{Name: p.Name, Color: p.Color, Visibility: p.Visibility, LeadId: a.Id, ExpectedRevision: p.Revision}), 409, "lead_access")
	s.refuse(s.send(s.owner, "PUT", "/projects/WR/access", api.ProjectAccessInput{UserId: a.Id, Granted: false, ExpectedRevision: p.Revision}), 404, "not_found")
	s.refuse(s.send(s.owner, "PATCH", "/admin/people/"+a.Id, api.UpdateMemberInput{Active: true, Role: "admin", ExpectedVersion: 1}), 404, "not_found")

	// The database refuses what a missed check might let through.
	for name, sql := range map[string]string{
		"admin":    `UPDATE memberships SET role='admin' WHERE user_id=$1`,
		"lead":     `UPDATE projects SET lead_id=$1`,
		"assignee": `UPDATE issues SET assignee_id=$1`,
		"kind":     `UPDATE users SET kind='person',email='x@example.test',password_hash='x',avatar_color=NULL WHERE id=$1`,
		"password": `UPDATE users SET password_hash='x' WHERE id=$1`,
		"session":  `INSERT INTO sessions(workspace_id,user_id,token_hash,expires_at) SELECT workspace_id,user_id,decode(repeat('aa',32),'hex'),now() FROM memberships WHERE user_id=$1`,
		"token": `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,expires_at)
			SELECT workspace_id,user_id,'x','x',decode(repeat('aa',32),'hex'),now()+interval '1 day' FROM memberships WHERE user_id=$1`,
	} {
		if _, err := s.db.Exec(t.Context(), sql, a.Id); err == nil || !strings.Contains(err.Error(), "23514") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.db.Exec(t.Context(), `UPDATE users SET email=NULL WHERE id=$1`, s.owner); err == nil {
		t.Error("a person lost their email")
	}
}

func TestAgentsAreExemptFromTwoStepPolicy(t *testing.T) {
	s := setup(t)
	a := s.agent("Calvin")
	valid := func(context.Context, auth.Querier) (bool, error) { return true, nil }
	// /me authenticates once and checks again inside its transaction.
	me := func(user string) int {
		p := auth.CredentialPrincipal(s.ws, user, valid)
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), "GET", "/api/v1/me", nil))
		return w.Code
	}
	if me(a.Id) != 200 || me(s.member) != 200 {
		t.Fatal("a member was refused without a policy")
	}
	s.exec(`UPDATE workspaces SET require_totp=true`)
	if me(a.Id) != 200 {
		t.Fatal("the agent needs a second step it can never have")
	}
	if me(s.member) != 401 {
		t.Fatal("the exemption reached a person")
	}
	s.exec(`UPDATE memberships SET active=false WHERE user_id=$1`, a.Id)
	if me(a.Id) != 401 {
		t.Fatal("an inactive agent was accepted")
	}
}

func TestDelegationRules(t *testing.T) {
	s := setup(t)
	open, private := s.project("OPEN", api.Workspace), s.project("PRIV", api.Private)
	i, hidden := s.issue(open, "Refund bug"), s.issue(private, "Secret")
	calvin, huang := s.agent("Calvin", open), s.agent("Huang")
	path := "/issues/" + i.Id + "/delegation"
	in := api.DelegateIssueInput{AgentId: calvin.Id}

	s.refuse(s.send(s.viewer, "POST", path, in), 403, "forbidden")
	s.refuse(s.send(s.member, "POST", "/issues/"+hidden.Id+"/delegation", in), 404, "not_found")
	s.refuse(s.get(s.member, "/issues/"+hidden.Id+"/delegation"), 404, "not_found")
	for _, id := range []string{huang.Id, s.owner, "nobody"} {
		s.refuse(s.send(s.member, "POST", path, api.DelegateIssueInput{AgentId: id}), 400, "invalid_request")
	}
	// Calvin may work in OPEN only, whatever the person can open.
	s.refuse(s.send(s.owner, "POST", "/issues/"+hidden.Id+"/delegation", in), 400, "invalid_request")

	view := decode[api.IssueDelegation](s, s.get(s.viewer, path), 200)
	if !view.Available || view.Delegate != nil || view.Session != nil || len(view.Agents) != 1 || view.Agents[0].Id != calvin.Id {
		t.Fatalf("wrong options: %+v", view)
	}
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id+"/paused", api.PauseAgentInput{Paused: true, ExpectedVersion: 1}), 200)
	s.refuse(s.send(s.member, "POST", path, in), 409, "agent_paused")
	s.check(`SELECT count(*)=0 FROM agent_sessions`)
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id+"/paused", api.PauseAgentInput{Paused: false, ExpectedVersion: 2}), 200)

	before := s.reload(i)
	s.delegate(s.member, i, calvin)
	after := s.reload(i)
	if after.Assignee == nil || after.Assignee.Id != before.Assignee.Id || after.Delegate == nil || after.Delegate.Name != "Calvin" {
		t.Fatalf("delegating changed the assignee or missed the delegate: %+v", after)
	}
	s.refuse(s.send(s.member, "POST", path, in), 409, "session_active")
	// The owner is assignee and watcher, and still gets one alert.
	if got := s.alerts(s.owner); !slices.Equal(got, []string{"member delegated"}) {
		t.Fatal(got)
	}
	if got := s.alerts(s.member); len(got) != 0 {
		t.Fatal("alerted about their own action", got)
	}
	history := decode[api.HistoryPage](s, s.get(s.viewer, "/issues/"+i.Id+"/history"), 200)
	if e := history.Items[0]; e.Action != "delegate" || len(e.Changes) != 1 || e.Changes[0].Field != "Delegate" || *e.Changes[0].After != "Calvin" {
		t.Fatalf("wrong history: %+v", history.Items[0])
	}
	s.check(`SELECT count(*)=1 AND bool_and(project_id=$1 AND category='project' AND subject='OPEN-1' AND actor_id=$2) FROM audit_log WHERE action='agent.delegated'`, open.Id, s.member)
	// A copy starts without the original's agent.
	if c := decode[api.Issue](s, s.send(s.member, "POST", "/issues/"+i.Id+"/duplicate", struct{}{}), 201); c.Delegate != nil {
		t.Fatal("the copy was delegated too")
	}
}

func TestDelegationNeedsARunner(t *testing.T) {
	s := setupRunner(t, agents.RunnerOff)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	s.refuse(s.send(s.owner, "POST", "/issues/"+i.Id+"/delegation", api.DelegateIssueInput{AgentId: a.Id}), 409, "agents_unavailable")
	s.refuse(s.send(s.owner, "POST", "/admin/agents/"+a.Id+"/test", api.ExpectedVersion{ExpectedVersion: 1}), 409, "agents_unavailable")
	if view := decode[api.IssueDelegation](s, s.get(s.owner, "/issues/"+i.Id+"/delegation"), 200); view.Available {
		t.Fatal("offered agents that nothing can run")
	}
	s.exec(`INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings) VALUES ($1,$2,$3,$4,$5,'{}')`, s.ws, p.Id, i.Id, a.Id, s.owner)
	s.refuse(s.send(s.owner, "POST", "/agent-sessions/"+s.value(`SELECT id FROM agent_sessions`)+"/advance", struct{}{}), 404, "not_found")
}

func TestConcurrentDelegationsCreateOneSession(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, calvin, huang := s.issue(p, "Refund bug"), s.agent("Calvin", p), s.agent("Huang", p)
	const n = 8
	results := make([]response, n)
	var group sync.WaitGroup
	for j := range n {
		group.Go(func() {
			actor, agent := s.owner, calvin
			if j%2 == 1 {
				actor, agent = s.member, huang
			}
			results[j] = s.sendKey(actor, "POST", "/issues/"+i.Id+"/delegation", fmt.Sprintf("race-%d", j), api.DelegateIssueInput{AgentId: agent.Id})
		})
	}
	group.Wait()
	created := 0
	for _, r := range results {
		if r.status == 201 {
			created++
			continue
		}
		s.refuse(r, 409, "session_active")
	}
	if created != 1 {
		t.Fatalf("%d delegations succeeded", created)
	}
	s.check(`SELECT count(*)=1 AND bool_and(s.agent_id=i.delegate_id) FROM agent_sessions s JOIN issues i ON i.id=s.issue_id`)
	// The index holds without the project lock.
	if _, err := s.db.Exec(t.Context(), `INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings)
		SELECT workspace_id,project_id,issue_id,agent_id,delegated_by,settings FROM agent_sessions`); err == nil || !strings.Contains(err.Error(), "agent_sessions_unfinished") {
		t.Fatal(err)
	}
}

func TestSessionKeepsItsSettings(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	session := s.delegate(s.member, i, a)
	frozen := s.value(`SELECT settings::text FROM agent_sessions WHERE id=$1`, session.Id)
	in := input("Huang", p)
	in.Tool, in.Provider, in.Model, in.KeyName, in.Instructions = api.AgentToolPi, "fireworks", "accounts/fireworks/models/kimi-k3", "HUANG_KEY", "Small changes."
	in.MaxMinutes, in.MaxCostCents = 5, 10
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+a.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 1}), 200)
	if now := s.value(`SELECT settings::text FROM agent_sessions WHERE id=$1`, session.Id); now != frozen {
		t.Fatalf("editing the profile changed a session: %s", now)
	}
	s.check(`SELECT settings @> '{"name":"Calvin","tool":"claude-code","provider":"anthropic","model":"claude-opus-5-6","keyName":"CALVIN_KEY",
		"instructions":"Fix bugs. Always add a test.","maxMinutes":60,"maxCostCents":500,"profileVersion":1}' FROM agent_sessions WHERE id=$1`, session.Id)
	r := s.get(s.viewer, "/agent-sessions/"+session.Id)
	got := decode[api.AgentSessionDetail](s, r, 200).Session
	if got.Model != "claude-opus-5-6" || got.Provider != "anthropic" || got.MaxMinutes != 60 || got.MaxCostCents != 500 {
		t.Fatalf("wrong settings: %+v", got)
	}
	if strings.Contains(r.body, "Always add") || strings.Contains(r.body, "CALVIN_KEY") {
		t.Fatal("administrator settings disclosed to a viewer")
	}
}

func TestFakeSessionFromStartToPullRequest(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	session := s.delegate(s.member, i, a)
	path := "/agent-sessions/" + session.Id
	early := api.ReplyAgentInput{Text: "Hello", ExpectedVersion: session.Version}
	s.refuse(s.send(s.member, "POST", path+"/reply", early), 409, "session_not_waiting")
	s.refuse(s.send(s.member, "POST", path+"/advance", api.AdvanceAgentInput{Step: step(api.AgentStepResult)}), 409, "invalid_step")

	working := s.advance(session.Id, nil)
	if working.State != api.AgentSessionWorking || working.StartedAt == nil {
		t.Fatalf("not started: %+v", working)
	}
	s.advance(session.Id, step(api.AgentStepAction))
	asked := s.advance(session.Id, nil)
	if asked.State != api.AgentSessionNeedsReply {
		t.Fatalf("no question: %+v", asked)
	}
	if got := s.alerts(s.member); !slices.Equal(got, []string{"Calvin agent_question"}) {
		t.Fatal(got)
	}
	s.refuse(s.send(s.viewer, "POST", path+"/reply", api.ReplyAgentInput{Text: "Yes", ExpectedVersion: asked.Version}), 403, "forbidden")
	s.refuse(s.send(s.owner, "POST", path+"/reply", api.ReplyAgentInput{Text: " ", ExpectedVersion: asked.Version}), 400, "invalid_request")
	s.refuse(s.send(s.owner, "POST", path+"/reply", api.ReplyAgentInput{Text: "Yes", ExpectedVersion: asked.Version - 1}), 409, "version_conflict")
	replied := decode[api.AgentSession](s, s.send(s.owner, "POST", path+"/reply", api.ReplyAgentInput{Text: " Yes ", ExpectedVersion: asked.Version}), 200)
	if replied.State != api.AgentSessionWorking {
		t.Fatalf("still waiting: %+v", replied)
	}
	s.refuse(s.send(s.member, "POST", path+"/reply", api.ReplyAgentInput{Text: "No", ExpectedVersion: replied.Version}), 409, "session_not_waiting")
	done := s.advance(session.Id, nil)
	if done.State != api.AgentSessionDone || done.PullUrl == nil || !strings.HasPrefix(*done.PullUrl, "https://") || done.FinishedAt == nil || done.Usage.CostCents == 0 {
		t.Fatalf("not finished: %+v", done)
	}
	s.refuse(s.send(s.member, "POST", path+"/stop", struct{}{}), 409, "session_finished")

	detail := s.detail(session.Id)
	var log []string
	for n, entry := range detail.Activities {
		if entry.Seq != n+1 {
			t.Fatal("entries out of order")
		}
		log = append(log, entry.Author.Name+" "+string(entry.Kind))
	}
	if want := []string{"member note", "Calvin note", "Calvin action", "Calvin question", "owner reply", "Calvin result"}; !slices.Equal(log, want) || detail.Activities[4].Text != "Yes" {
		t.Fatal(log)
	}
	if rest := decode[api.AgentSessionDetail](s, s.get(s.viewer, path+"?after=4"), 200); len(rest.Activities) != 2 || rest.NextAfter != nil {
		t.Fatal("wrong cursor")
	}
	for _, query := range []string{"?after=-1", "?after=x", "?after=1&after=2", "?before=1"} {
		s.refuse(s.get(s.viewer, path+query), 400, "invalid_request")
	}
	if got := s.alerts(s.member); !slices.Equal(got, []string{"Calvin agent_done", "Calvin agent_question"}) {
		t.Fatal(got)
	}
	s.check(`SELECT count(*)=1 AND bool_and(actor_id=$1 AND source='agent') FROM audit_log WHERE action='agent.finished'`, a.Id)
	// The assignee follows along without having delegated the issue.
	if got := s.alerts(s.owner); !slices.Equal(got, []string{"Calvin agent_done", "Calvin agent_question", "member delegated"}) {
		t.Fatal(got)
	}
	// A finished issue can be delegated again. The first session stays.
	s.delegate(s.member, i, a)
	s.check(`SELECT count(*)=2 FROM agent_sessions`)
}

func TestStopEndsAnyUnfinishedSession(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	for name, steps := range map[string]int{"queued": 0, "working": 1, "needs reply": 2} {
		session := s.delegate(s.member, i, a)
		for range steps {
			s.advance(session.Id, nil)
		}
		path := "/agent-sessions/" + session.Id
		s.refuse(s.send(s.viewer, "POST", path+"/stop", struct{}{}), 403, "forbidden")
		stopped := decode[api.AgentSession](s, s.send(s.owner, "POST", path+"/stop", struct{}{}), 200)
		if stopped.State != api.AgentSessionStopped || stopped.FinishedAt == nil {
			t.Fatalf("%s: %+v", name, stopped)
		}
		s.refuse(s.send(s.owner, "POST", path+"/advance", struct{}{}), 409, "invalid_step")
		if err := s.service.Report(t.Context(), session.Id, 1, agents.Report{Step: agents.StepError, Text: "late"}); err != agents.ErrNotActive {
			t.Fatalf("%s: a late report was accepted: %v", name, err)
		}
	}
	s.check(`SELECT count(*)=3 FROM notifications WHERE kind='agent_stopped' AND recipient_id=$1 AND actor_id=$2`, s.member, s.owner)
	s.check(`SELECT count(*)=3 FROM audit_log WHERE action='agent.stopped' AND actor_id=$1`, s.owner)
}

func TestDeletingAnIssueOrAgentStopsItsSessions(t *testing.T) {
	s := setup(t)
	open, private := s.project("OPEN", api.Workspace), s.project("PRIV", api.Private)
	other := s.person("other", "admin")
	a := s.agent("Calvin", open, private)
	i, j, secret := s.issue(open, "One"), s.issue(open, "Two"), s.issue(private, "Three")
	first := s.delegate(s.member, i, a)
	batch := decode[api.BatchResult](s, s.send(s.owner, "DELETE", "/issues/"+i.Id, struct{}{}), 200)
	s.refuse(s.get(s.member, "/agent-sessions/"+first.Id), 404, "not_found")
	s.check(`SELECT state='stopped' FROM agent_sessions WHERE id=$1`, first.Id)
	decode[api.BatchResult](s, s.send(s.owner, "POST", "/delete-batches/"+*batch.BatchId+"/restore", struct{}{}), 200)
	if s.detail(first.Id).Session.State != api.AgentSessionStopped {
		t.Fatal("restoring the issue restarted the agent")
	}

	second, third := s.delegate(s.member, j, a), s.delegate(s.owner, secret, a)
	revision := s.value(`SELECT revision::text FROM projects WHERE id=$1`, open.Id)
	r := s.send(other, "DELETE", "/admin/agents/"+a.Id, api.ExpectedVersion{ExpectedVersion: 1})
	decode[api.BatchResult](s, r, 200)
	s.check(`SELECT count(*)=2 AND bool_and(state='stopped') FROM agent_sessions WHERE id=ANY($1::uuid[])`, []string{second.Id, third.Id})
	s.check(`SELECT revision=$2::bigint+1 FROM projects WHERE id=$1`, open.Id, revision)
	if got := s.alerts(s.member); !slices.Contains(got, "other agent_stopped") {
		t.Fatal(got)
	}
	// The issue still says who worked on it, and offers the agent no more.
	view := decode[api.IssueDelegation](s, s.get(s.member, "/issues/"+j.Id+"/delegation"), 200)
	if view.Delegate == nil || view.Delegate.Name != "Calvin" || len(view.Agents) != 0 {
		t.Fatalf("%+v", view)
	}
	s.refuse(s.send(s.member, "POST", "/issues/"+j.Id+"/delegation", api.DelegateIssueInput{AgentId: a.Id}), 400, "invalid_request")
}

func TestRunnerReportsRetriesAndCleanup(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	id := s.delegate(s.member, i, a).Id
	ctx := t.Context()
	report := func(attempt int, r agents.Report) {
		t.Helper()
		if err := s.service.Report(ctx, id, attempt, r); err != nil {
			t.Fatal(err)
		}
	}
	report(1, agents.Report{Step: agents.StepStart, Text: "Started.", MachineID: "machine-1"})
	report(1, agents.Report{Step: agents.StepNote, Text: "bad\x00 " + strings.Repeat("界", 20000), Usage: &agents.Usage{InputTokens: 50, CostCents: 7}})
	report(1, agents.Report{Step: agents.StepNote, Text: "Late totals.", Usage: &agents.Usage{InputTokens: 10}})
	if d := s.detail(id); d.Session.Usage.InputTokens != 50 || d.Session.Usage.CostCents != 7 || len([]rune(d.Activities[2].Text)) != 10000 {
		t.Fatalf("usage went down or text was not bounded: %+v", d.Session)
	}
	for name, r := range map[string]agents.Report{
		"no text":      {Step: agents.StepNote, Text: " "},
		"unknown step": {Step: "dance", Text: "x"},
		"script link":  {Step: agents.StepResult, Text: "x", PullURL: "javascript:alert(1)"},
		"early link":   {Step: agents.StepNote, Text: "x", PullURL: "https://example.test/1"},
	} {
		if err := s.service.Report(ctx, id, 1, r); err == nil {
			t.Errorf("accepted: %s", name)
		}
	}
	if left, err := s.service.Leftovers(ctx, 10); err != nil || len(left) != 0 {
		t.Fatal("a running machine was offered for cleanup", left, err)
	}

	// The machine is lost once: start again, and shut out the lost machine.
	if err := s.service.Retry(ctx, id, 1, false); err != nil {
		t.Fatal(err)
	}
	if got := s.detail(id).Session.State; got != api.AgentSessionQueued {
		t.Fatal(got)
	}
	if err := s.service.Report(ctx, id, 1, agents.Report{Step: agents.StepStart, Text: "Still here."}); err != agents.ErrNotActive {
		t.Fatal("the lost machine reported", err)
	}
	if err := s.service.Retry(ctx, id, 1, false); err != agents.ErrNotActive {
		t.Fatal("retried the same attempt twice", err)
	}
	report(2, agents.Report{Step: agents.StepStart, Text: "Started.", MachineID: "machine-2"})
	if err := s.service.Retry(ctx, id, 2, false); err != nil {
		t.Fatal(err)
	}
	if got := s.detail(id).Session.State; got != api.AgentSessionFailed {
		t.Fatal(got)
	}
	if got := s.alerts(s.member); !slices.Equal(got, []string{"Calvin agent_failed"}) {
		t.Fatal(got)
	}
	left, err := s.service.Leftovers(ctx, 10)
	if err != nil || len(left) != 1 || left[0] != (agents.Leftover{Machine: agents.Machine{SessionID: id, MachineID: "machine-2"}, Tries: 1}) {
		t.Fatal(left, err)
	}
	if err := s.service.MachineDeleted(ctx, left[0].Machine); err != nil {
		t.Fatal(err)
	}
	if left, err := s.service.Leftovers(ctx, 10); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

func TestConnectionKeepsItsKeySecret(t *testing.T) {
	s := setup(t)
	const path, secret = "/admin/agent-connection", "synthetic-instabox-key"
	s.refuse(s.get(s.member, path), 403, "forbidden")
	s.refuse(s.send(s.member, "PUT", path, api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: secret, ExpectedVersion: 1}), 403, "forbidden")
	if c := decode[api.AgentConnection](s, s.get(s.owner, path), 200); c.Connected || c.Version != 1 {
		t.Fatalf("%+v", c)
	}
	s.refuse(s.send(s.owner, "PUT", path, api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "two words", ExpectedVersion: 1}), 400, "invalid_request")
	saved := s.send(s.owner, "PUT", path, api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: secret, ExpectedVersion: 1})
	if c := decode[api.AgentConnection](s, saved, 200); !c.Connected || c.Version != 2 || c.ConnectedBy == nil || c.ConnectedBy.Id != s.owner || c.ConnectedAt == nil {
		t.Fatalf("%+v", c)
	}
	s.check(`SELECT position(convert_to($1,'UTF8') IN credentials_ciphertext)=0 FROM agent_settings`, secret)
	s.check(`SELECT NOT EXISTS(SELECT FROM audit_log WHERE detail||after_state::text LIKE '%'||$1||'%')
		AND NOT EXISTS(SELECT FROM idempotency_keys WHERE response::text LIKE '%'||$1||'%')`, secret)
	if strings.Contains(saved.body+s.get(s.owner, path).body, secret) {
		t.Fatal("the key was returned")
	}
	if err := agents.VerifyDeploymentKey(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
	s.refuse(s.send(s.owner, "PUT", path, api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "old-form", ExpectedVersion: 1}), 409, "version_conflict")
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("cd", 32))
	if err := agents.VerifyDeploymentKey(t.Context(), s.db); err == nil || strings.Contains(err.Error(), s.ws) || strings.Contains(err.Error(), secret) {
		t.Fatal("wrong key accepted or details leaked", err)
	}
	t.Setenv("STILL_TOTP_KEY", "")
	s.refuse(s.send(s.owner, "PUT", path, api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: secret, ExpectedVersion: 2}), 409, "encryption_key_required")
	// Disconnecting must work even when the key can no longer be read.
	if c := decode[api.AgentConnection](s, s.send(s.owner, "DELETE", path, api.ExpectedVersion{ExpectedVersion: 2}), 200); c.Connected || c.Version != 3 || c.ConnectedBy != nil {
		t.Fatalf("%+v", c)
	}
	s.check(`SELECT provider IS NULL AND credentials_ciphertext IS NULL FROM agent_settings`)
	if err := agents.VerifyDeploymentKey(t.Context(), s.db); err != nil {
		t.Fatal(err)
	}
}

func TestEveryoneOnTheIssueHearsFromTheAgentOnce(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	a := s.agent("Calvin", p)
	other := s.person("other", "member")
	for name, last := range map[string]agents.Step{"agent_done": agents.StepResult, "agent_failed": agents.StepError} {
		// The owner reported the issue and has it assigned.
		i := s.issue(p, "Refund bug")
		for _, watcher := range []string{s.owner, s.member, s.viewer} {
			s.exec(`INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, s.ws, p.Id, i.Id, watcher)
		}
		session := s.delegate(s.member, i, a)
		s.exec(`DELETE FROM notifications`)
		for _, step := range []agents.Step{agents.StepStart, agents.StepNote, last} {
			if err := s.service.Report(t.Context(), session.Id, 1, agents.Report{Step: step, Text: "Text."}); err != nil {
				t.Fatal(err)
			}
		}
		for _, person := range []string{s.owner, s.member, s.viewer} {
			if got := s.alerts(person); !slices.Equal(got, []string{"Calvin " + name}) {
				t.Fatalf("%s: %v", name, got)
			}
		}
		if got := s.alerts(other); len(got) != 0 {
			t.Fatal(got)
		}
	}
}
