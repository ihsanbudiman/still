package agents_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
)

// says builds a comment. A part that is an ID becomes a mention.
func says(parts ...string) api.RichText {
	content := []any{}
	for _, part := range parts {
		if change.ValidID(part) {
			content = append(content, map[string]any{"type": "mention", "attrs": map[string]any{"id": part}})
		} else {
			content = append(content, map[string]any{"type": "text", "text": part})
		}
	}
	return api.RichText{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": content}}}
}

func (s *site) comment(actor string, i api.Issue, parts ...string) api.IssueComment {
	s.t.Helper()
	return decode[api.IssueComment](s, s.send(actor, "POST", "/issues/"+i.Id+"/comments", api.CreateCommentInput{Body: says(parts...)}), 201)
}

func (s *site) trigger(c api.IssueComment, status api.AgentTriggerStatus, message string) {
	s.t.Helper()
	if c.AgentTrigger == nil || c.AgentTrigger.Status != status || !strings.Contains(c.AgentTrigger.Message, message) {
		s.t.Fatalf("want %s %q, got %+v", status, message, c.AgentTrigger)
	}
	s.check(`SELECT count(*)=1 FROM comments WHERE id=$1`, c.Id)
}

func TestDelegationPrompt(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	path := "/issues/" + i.Id + "/delegation"
	for _, bad := range []string{strings.Repeat("é", 5001), "a\x00b"} {
		s.refuse(s.send(s.member, "POST", path, api.DelegateIssueInput{AgentId: a.Id, Prompt: &bad}), 400, "invalid_request")
	}
	prompt := "  Only touch the zebra API.  "
	out := decode[api.IssueDelegation](s, s.send(s.member, "POST", path, api.DelegateIssueInput{AgentId: a.Id, Prompt: &prompt}), 201)
	if out.Session.Prompt == nil || *out.Session.Prompt != "Only touch the zebra API." {
		t.Fatalf("wrong prompt: %+v", out.Session)
	}
	s.check(`SELECT settings->>'prompt'='Only touch the zebra API.' FROM agent_sessions`)
	s.check(`SELECT count(*)=0 FROM audit_log l WHERE l::text LIKE '%zebra%'`)
	decode[api.AgentSession](s, s.send(s.member, "POST", "/agent-sessions/"+out.Session.Id+"/stop", struct{}{}), 200)
	blank := " \n "
	if out := decode[api.IssueDelegation](s, s.send(s.member, "POST", path, api.DelegateIssueInput{AgentId: a.Id, Prompt: &blank}), 201); out.Session.Prompt != nil {
		t.Fatal("kept an empty prompt")
	}
}

func TestIssueOptionsKeepAgentsApartFromPeople(t *testing.T) {
	s := setup(t)
	p, other := s.project("WR", api.Workspace), s.project("OT", api.Workspace)
	calvin := s.agent("Calvin", p)
	s.agent("Huang", other)
	options := decode[api.IssueOptions](s, s.get(s.viewer, "/projects/WR/issue-options"), 200)
	if options.Agents == nil || !reflect.DeepEqual(*options.Agents, []api.ProjectAgent{{Id: calvin.Id, Name: "Calvin", AvatarColor: "#465BC9"}}) {
		t.Fatalf("wrong agents: %+v", options.Agents)
	}
	for _, person := range options.People {
		if person.Id == calvin.Id {
			t.Fatal("an agent is offered as a person")
		}
	}
	s.send(s.owner, "DELETE", "/admin/agents/"+calvin.Id, api.ExpectedVersion{ExpectedVersion: 1})
	if raw := s.get(s.viewer, "/projects/WR/issue-options"); !strings.Contains(raw.body, `"agents":[]`) {
		t.Fatalf("wrong empty list: %.300s", raw.body)
	}
}

func TestCommentStartsAndAnswersAnAgent(t *testing.T) {
	s := setup(t)
	p := s.project("WR", api.Workspace)
	i := s.issue(p, "Refund bug")
	calvin, huang := s.agent("Calvin", p), s.agent("Huang", p)
	if c := s.comment(s.member, i, "No agent here ", s.owner); c.AgentTrigger != nil {
		t.Fatal("a person was treated as an agent")
	}

	c := s.comment(s.member, i, calvin.Id, " ask ", s.owner, " and ", huang.Id, ", then fix it")
	s.trigger(c, api.AgentTriggerStarted, "Started Calvin. Only one agent")
	session := *c.AgentTrigger.SessionId
	if got := s.detail(session).Session; got.Prompt == nil || *got.Prompt != "ask @owner and @Huang, then fix it" ||
		got.State != api.AgentSessionQueued || got.DelegatedBy.Id != s.member || c.AgentTrigger.Agent.Id != calvin.Id {
		t.Fatalf("wrong session: %+v", got)
	}
	if d := s.reload(i).Delegate; d == nil || d.Id != calvin.Id {
		t.Fatal("the issue does not show its agent")
	}
	s.check(`SELECT count(*)=1 FROM audit_log WHERE action='agent.delegated'`)
	s.check(`SELECT due_at<=now() FROM agent_sessions`)

	s.trigger(s.comment(s.member, i, calvin.Id, " faster"), api.AgentTriggerSkipped, "Calvin is already working")
	s.trigger(s.comment(s.member, i, huang.Id, " help"), api.AgentTriggerSkipped, "Calvin is already working on this issue. Stop")

	s.advance(session, nil)
	s.advance(session, step(api.AgentStepQuestion))
	s.trigger(s.comment(s.member, i, calvin.Id, " "), api.AgentTriggerSkipped, "Write a reply after @Calvin")
	s.check(`SELECT state='needs_reply' FROM agent_sessions`)
	version := s.detail(session).Session.Version
	s.trigger(s.comment(s.member, i, "Use the second one ", calvin.Id), api.AgentTriggerReplied, "resumed")
	detail := s.detail(session)
	last := detail.Activities[len(detail.Activities)-1]
	if detail.Session.State != api.AgentSessionWorking || detail.Session.Version != version+1 ||
		last.Kind != api.AgentActivityReply || last.Text != "Use the second one" || last.Author.Id != s.member {
		t.Fatalf("wrong reply: %+v", detail)
	}
	s.check(`SELECT count(*)=1 FROM agent_sessions`)

	// Reading the comments does not repeat what they did.
	if raw := s.get(s.viewer, "/issues/"+i.Id+"/comments"); raw.status != 200 || strings.Contains(raw.body, "agentTrigger") {
		t.Fatalf("%.300s", raw.body)
	}
}

func TestCommentIsSavedWhenTheAgentCannotStart(t *testing.T) {
	s := setup(t)
	p, other := s.project("WR", api.Workspace), s.project("OT", api.Workspace)
	i := s.issue(p, "Refund bug")
	calvin, elsewhere := s.agent("Calvin", p), s.agent("Huang", other)
	path := "/issues/" + i.Id + "/comments"

	s.trigger(s.comment(s.viewer, i, calvin.Id, " go"), api.AgentTriggerSkipped, "permission")
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id+"/paused", api.PauseAgentInput{Paused: true, ExpectedVersion: 1}), 200)
	s.trigger(s.comment(s.member, i, calvin.Id, " go"), api.AgentTriggerSkipped, "Calvin is paused")
	decode[api.AgentProfile](s, s.send(s.owner, "PUT", "/admin/agents/"+calvin.Id+"/paused", api.PauseAgentInput{Paused: false, ExpectedVersion: 2}), 200)

	// Adding the mention later is an edit, not a request.
	plain := s.comment(s.member, i, "Hello")
	edited := decode[api.IssueComment](s, s.send(s.member, "PATCH", "/comments/"+plain.Id, api.EditCommentInput{Body: says(calvin.Id, " go"), ExpectedVersion: plain.Version}), 200)
	if edited.AgentTrigger != nil {
		t.Fatal("an edit started an agent")
	}

	// A program, such as MCP or the assistant, only writes the comment.
	principal := auth.CredentialPrincipal(s.ws, s.member, func(ctx context.Context, db auth.Querier) (bool, error) { return true, nil })
	body, _ := json.Marshal(api.CreateCommentInput{Body: says(calvin.Id, " go")})
	r := httptest.NewRequest("POST", "/api/v1"+path, bytes.NewReader(body))
	r = r.WithContext(auth.WithPrincipal(r.Context(), principal))
	r.Header.Set("Idempotency-Key", "program")
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "agentTrigger") {
		t.Fatalf("%d %.300s", w.Code, w.Body)
	}

	s.refuse(s.send(s.member, "POST", path, api.CreateCommentInput{Body: says(elsewhere.Id, " go")}), 404, "not_found")
	// Agents have no part in descriptions.
	s.refuse(s.send(s.member, "PUT", "/issues/"+i.Id+"/body", api.SaveBodyInput{Body: says(calvin.Id), ExpectedBodyVersion: 1}), 404, "not_found")
	s.check(`SELECT count(*)=0 FROM agent_sessions`)

	// A repeated request does not start a second session.
	in := api.CreateCommentInput{Body: says(calvin.Id, " ", strings.Repeat("é", 6000))}
	first := s.sendKey(s.member, "POST", path, "again", in)
	s.trigger(decode[api.IssueComment](s, first, 201), api.AgentTriggerStarted, "Started Calvin.")
	if again := s.sendKey(s.member, "POST", path, "again", in); again.status != 201 || !sameJSON(first.body, again.body) {
		t.Fatalf("the replay differs: %.300s", again.body)
	}
	s.check(`SELECT count(*)=1 AND bool_and(char_length(settings->>'prompt')=5000) FROM agent_sessions`)

	s.send(s.owner, "DELETE", "/admin/agents/"+calvin.Id, api.ExpectedVersion{ExpectedVersion: 3})
	s.refuse(s.send(s.member, "POST", path, api.CreateCommentInput{Body: says(calvin.Id, " go")}), 404, "not_found")
}

func sameJSON(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

func TestCommentWithoutARunner(t *testing.T) {
	s := setupRunner(t, agents.RunnerOff)
	p := s.project("WR", api.Workspace)
	i, a := s.issue(p, "Refund bug"), s.agent("Calvin", p)
	s.trigger(s.comment(s.member, i, a.Id, " go"), api.AgentTriggerSkipped, "cannot run on this server")
	s.check(`SELECT count(*)=0 FROM agent_sessions`)
}
