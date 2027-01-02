package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/github"
	"still/internal/github/githubtest"
	"still/internal/instabox/instaboxtest"
	"still/internal/testdb"
)

func TestMain(m *testing.M) {
	os.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	log.SetOutput(&logged)
	os.Exit(m.Run())
}

var databases = make(chan struct{}, 3)

const repoName = "acme/widget"

// site is a workspace with a linked repository and an agent called Calvin.
type site struct {
	t                                   *testing.T
	db                                  *pgxpool.Pool
	mux                                 *http.ServeMux
	service                             *agents.Service
	hub                                 *githubtest.Fake
	github                              *github.Service
	box                                 *instaboxtest.Fake
	ws, owner, project, column, agentID string
	issues                              int
	mcpOrigin                           string
	wrapUpTimeout                       time.Duration
	maxRateLimitRetries                 int
}

// events prints lines like Claude Code does. The rest of a script edits files.
const (
	thinking = `echo '{"type":"system","subtype":"init"}'
echo '{"type":"assistant","message":{"id":"a","content":[{"type":"text","text":"I found the bug."}],"usage":{"input_tokens":100,"output_tokens":10}}}'
echo '{"type":"assistant","message":{"id":"a","content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/x/src/calc.mjs"}}],"usage":{"input_tokens":100,"output_tokens":10}}}'
`
	success = `echo '{"type":"result","subtype":"success","is_error":false,"result":"Fixed add() and ran the tests.","total_cost_usd":0.1234,"usage":{"input_tokens":1000,"cache_read_input_tokens":500,"output_tokens":200}}'
`
	fix = `echo 'export const add = (a, b) => a + b' > src/calc.mjs
`
	// The stand-in waits here until the test lets go or the machine is deleted.
	hold = `while [ ! -e "$STILL_DIR/go" ]; do [ -d "$STILL_DIR/repo" ] || exit 1; sleep 0.02; done
`
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	for name, content := range files {
		mode := int64(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := w.WriteHeader(&tar.Header{Name: "acme-widget-abc123/" + name, Mode: mode, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if w.Close() != nil || z.Close() != nil {
		t.Fatal("cannot build the archive")
	}
	return out.Bytes()
}

func setup(t *testing.T, claude string) *site {
	t.Helper()
	t.Parallel()
	// Every test drops a whole schema, and PostgreSQL has room for few of
	// those at once.
	databases <- struct{}{}
	t.Cleanup(func() { <-databases })
	s := &site{t: t, db: testdb.New(t), mux: http.NewServeMux(), hub: githubtest.New()}
	t.Cleanup(s.hub.Close)
	s.box = instaboxtest.New(t, claude, "CALVIN_KEY")
	s.service = agents.NewService(s.db, agents.Options{Runner: agents.RunnerAuto, Ping: Options{InstaBoxURL: s.box.URL()}.Ping})
	s.github = github.NewService(s.db, github.Options{BaseURL: s.hub.URL()})
	agents.Register(s.mux, s.service)

	s.ws = s.value(`INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.owner = s.value(`INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused') RETURNING id`)
	s.exec(`INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin')`, s.ws, s.owner)
	digest := sha256.Sum256([]byte(s.owner))
	s.exec(`INSERT INTO sessions(workspace_id,user_id,token_hash,expires_at) VALUES ($1,$2,$3,now()+interval '1 hour')`, s.ws, s.owner, digest[:])
	s.project = s.value(`INSERT INTO projects(workspace_id,key,name,lead_id) VALUES ($1,'WR','Widget',$2) RETURNING id`, s.ws, s.owner)
	s.column = s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'To do','todo','#000000',0) RETURNING id`, s.project)

	s.hub.AddInstallation(77, false)
	s.hub.AddRepository(77, 9001, repoName, "main")
	s.hub.SetTarball(archive(t, map[string]string{
		"src/calc.mjs": "export const add = (a, b) => a - b\n", "old.txt": "old\n", "run.sh": "#!/bin/sh\n",
		".gitignore": "ignored/\nkept.log\n", "kept.log": "committed although ignored\n",
	}))
	sealed, err := github.Seal(s.ws, "private-key", string(s.hub.PrivateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`INSERT INTO github_connections(workspace_id,app_id,private_key_ciphertext,connected_by,connected_at) VALUES ($1,$2,$3,$4,now())`,
		s.ws, s.hub.AppID, sealed, s.owner)
	s.exec(`WITH r AS (INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		VALUES ($1,9001,77,$2,'https://github.com/acme/widget','main') RETURNING id)
		INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch) SELECT $1,$3,id,'main' FROM r`, s.ws, repoName, s.project)
	s.send("PUT", "/admin/agent-connection", api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: instaboxtest.Key, ExpectedVersion: 1}, 200, nil)
	s.agentID = s.agent("Calvin", api.AgentToolClaudeCode, "anthropic", "CALVIN_KEY").Id
	return s
}

func (s *site) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) value(sql string, args ...any) string {
	s.t.Helper()
	var out string
	if err := s.db.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *site) send(method, path string, body any, status int, out any) {
	s.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.owner})
	r.Header.Set("Idempotency-Key", fmt.Sprint(time.Now().UnixNano()))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != status {
		s.t.Fatalf("%s %s: want %d, got %d: %.300s", method, path, status, w.Code, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			s.t.Fatal(err)
		}
	}
}

func (s *site) agent(name string, tool api.AgentTool, provider, key string) api.AgentProfile {
	s.t.Helper()
	model := map[string]string{"anthropic": "claude-opus-5-6", "coralbricks": "deepseek-v4.1-flash-abliterated-value",
		"fireworks": "accounts/fireworks/models/deepseek-v4p1-flash"}[provider]
	var out api.AgentProfile
	s.send("POST", "/admin/agents", api.AgentInput{Name: name, AvatarColor: "#465BC9", Tool: tool, Provider: provider, Model: model,
		KeyName: key, Instructions: "Always add a test.", MaxMinutes: 60, MaxCostCents: 500, ProjectIds: []string{s.project}}, 201, &out)
	return out
}

// delegate opens a session on a new issue.
func (s *site) delegate() string {
	s.t.Helper()
	return s.delegateTo(s.agentID)
}

func (s *site) delegateTo(agent string) string {
	s.t.Helper()
	s.issues++
	issue := s.value(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,description,body)
		VALUES ($1,$2,$3,'Fix add',$4,$5,$3,'add() subtracts','{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"add() subtracts"}]}]}') RETURNING id`,
		s.ws, s.project, s.issues, s.column, s.owner)
	var out api.IssueDelegation
	s.send("POST", "/issues/"+issue+"/delegation", api.DelegateIssueInput{AgentId: agent}, 201, &out)
	return out.Session.Id
}

func (s *site) session(id string) api.AgentSessionDetail {
	s.t.Helper()
	var out api.AgentSessionDetail
	s.send("GET", "/agent-sessions/"+id, nil, 200, &out)
	return out
}

func (s *site) last(id string) api.AgentActivity {
	s.t.Helper()
	list := s.session(id).Activities
	return list[len(list)-1]
}

func (s *site) worker() *Worker {
	wrapTimeout := s.wrapUpTimeout
	if wrapTimeout == 0 {
		wrapTimeout = 2 * time.Second
	}
	return New(s.service, s.github, Options{InstaBoxURL: s.box.URL(), MCPOrigin: s.mcpOrigin, WrapUpTimeout: wrapTimeout,
		home: instaboxtest.Home, tick: 20 * time.Millisecond,
		beat: 30 * time.Millisecond, poll: 20 * time.Millisecond, sweep: 50 * time.Millisecond, backoff: 5 * time.Millisecond, silence: 5 * time.Second,
		full: 50 * time.Millisecond, keyWait: time.Second, ready: 3 * time.Second,
		rateLimitBackoff: 10 * time.Millisecond, maxRateLimitRetries: s.maxRateLimitRetries,
		mergeRetryWait: 10 * time.Millisecond})
}

// start runs a worker until the returned function stops it, like a restart.
func (s *site) start() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w := s.worker()
	go func() { defer close(done); w.Run(ctx) }()
	stop := func() { cancel(); <-done }
	s.t.Cleanup(stop)
	return stop
}

func (s *site) until(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	s.t.Fatalf("timed out waiting until %s; sessions: %s; last entries: %s", what,
		s.value(`SELECT coalesce(jsonb_agg(jsonb_build_array(state,attempt,leases,failures,machine_id)),'[]')::text FROM agent_sessions`),
		s.value(`SELECT coalesce(jsonb_agg(body),'[]')::text FROM agent_activities`))
}

func (s *site) reaches(id string, state api.AgentSessionState) api.AgentSession {
	s.t.Helper()
	s.until("the session is "+string(state), func() bool { return s.session(id).Session.State == state })
	return s.session(id).Session
}

func (s *site) cleaned() {
	s.t.Helper()
	s.until("no machine is left", func() bool {
		return len(s.box.Machines()) == 0 && s.value(`SELECT count(*)::text FROM agent_sessions WHERE machine_id IS NOT NULL AND machine_deleted_at IS NULL`) == "0"
	})
}

func (s *site) running(id string) string {
	s.t.Helper()
	var machine string
	s.until("the agent runs", func() bool {
		for _, m := range s.box.Machines() {
			if m.Request.Metadata[labelSession] == id && s.box.Read(m.ID, instaboxtest.Home+"/"+id+"/pid") != nil {
				machine = m.ID
				return true
			}
		}
		return false
	})
	return machine
}

func (s *site) release(machine, session string) {
	s.box.Put(machine, instaboxtest.Home+"/"+session+"/go", nil)
}

func TestTicketBecomesDraftPull(t *testing.T) {
	s := setup(t, thinking+`printf '%s\n' "$@" > "$STILL_DIR/args"
cat > "$STILL_DIR/received"
printf '%s' "$ANTHROPIC_API_KEY" > "$STILL_DIR/key"
`+fix+`git add -A && git commit -qm "agent commit"
rm old.txt
chmod +x src/calc.mjs
mkdir ignored docs && echo junk > ignored/x
printf 'caf\xc3\xa9\n' > 'docs/read me é.md'
echo changed >> kept.log
`+hold+success)
	id := s.delegate()
	s.start()
	machine := s.running(id)

	request := s.box.Machines()[0].Request
	if request.TemplateID != "agent-browser" || request.VCPUs != 4 || request.MemMiB != 8192 || request.DeleteAfterSeconds != 7200 ||
		request.Vault == nil || *request.Vault || !slices.Equal(request.Secrets, []string{"CALVIN_KEY"}) || request.Metadata[labelSession] != id {
		t.Fatalf("wrong machine: %+v", request)
	}
	if p := request.NetworkPolicy; p.Outbound != "restricted" || !slices.Contains(p.AllowDomains, "api.anthropic.com") || slices.Contains(p.AllowDomains, "github.com") || slices.Contains(p.AllowDomains, "storage.googleapis.com") ||
		!slices.Contains(p.AllowDomains, "registry.npmjs.org") || len(p.AllowDomains) > 100 {
		t.Fatalf("wrong network policy: %+v", p)
	}
	s.until("progress is shown", func() bool { return strings.Contains(s.last(id).Text, "I found the bug.") })
	if note := s.last(id); note.Kind != api.AgentActivityNote || !strings.Contains(note.Text, "Edited calc.mjs.") {
		t.Fatalf("wrong progress: %+v", note)
	}
	dir := instaboxtest.Home + "/" + id
	args := string(s.box.Read(machine, dir+"/args"))
	if want := "-p\n--model\nclaude-opus-5-6\n--output-format\nstream-json\n--verbose\n--max-budget-usd\n5.00\n--permission-mode\nbypassPermissions\n"; args != want {
		t.Fatalf("wrong command: %q", args)
	}
	received := string(s.box.Read(machine, dir+"/received"))
	for _, want := range []string{"WR-1: Fix add", "subtracts", "Always add a test."} {
		if !strings.Contains(received, want) {
			t.Fatalf("the prompt lacks %q: %s", want, received)
		}
	}
	if key := string(s.box.Read(machine, dir+"/key")); key != "ibsec_placeholder_CALVIN_KEY" {
		t.Fatalf("wrong key: %q", key)
	}

	s.release(machine, id)
	done := s.reaches(id, api.AgentSessionDone)
	if done.PullUrl == nil || *done.PullUrl != "https://github.com/acme/widget/pull/1" || done.Usage.CostCents != 13 ||
		done.Usage.InputTokens != 1500 || done.Usage.OutputTokens != 200 {
		t.Fatalf("wrong result: %+v", done)
	}
	if text := s.last(id).Text; text != "Fixed add() and ran the tests." {
		t.Fatalf("wrong summary: %q", text)
	}
	pulls := s.hub.PullsFor(repoName)
	if len(pulls) != 1 || !pulls[0].Draft || pulls[0].Title != "WR-1 Fix add" || pulls[0].BaseBranch != "main" || pulls[0].HeadBranch != "WR-1-agent-"+id[:8] || !strings.Contains(pulls[0].Body, "WR-1") {
		t.Fatalf("wrong pull request: %+v", pulls)
	}
	files, _ := s.hub.Commit(repoName, pulls[0].HeadBranch)
	if len(files) != 4 || files["old.txt"].SHA != nil || files["src/calc.mjs"].Mode != "100755" ||
		string(files["src/calc.mjs"].Content) != "export const add = (a, b) => a + b\n" || string(files["docs/read me é.md"].Content) != "café\n" ||
		string(files["kept.log"].Content) != "committed although ignored\nchanged\n" {
		t.Fatalf("wrong changes: %+v", files)
	}
	s.cleaned()
	if s.box.Calls("create") != 1 {
		t.Fatal("created more than one machine")
	}
}

// Someone else merges while the agent works. The pull request must start from
// the commit the agent saw, or it would undo that change.
func TestPullStartsFromTheCommitTheAgentSaw(t *testing.T) {
	s := setup(t, fix+hold+success)
	seen := strings.Repeat("a1", 20)
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main", SHA: seen})
	id := s.delegate()
	s.start()
	machine := s.running(id)
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main", SHA: strings.Repeat("b2", 20)}, githubtest.Branch{Name: "tag", SHA: seen})
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	if _, parents := s.hub.Commit(repoName, "WR-1-agent-"+id[:8]); !slices.Equal(parents, []string{seen}) {
		t.Fatal("wrong parent", parents)
	}
}

func TestRestartContinuesOnTheSameMachine(t *testing.T) {
	s := setup(t, thinking+fix+hold+success)
	id := s.delegate()
	stop := s.start()
	machine := s.running(id)
	s.until("progress is shown", func() bool { return len(s.session(id).Activities) == 3 })
	stop()
	// InstaBox pauses an idle machine while Still is away.
	s.box.SetState(machine, "suspended", false)
	s.start()
	s.until("the machine is awake", func() bool { return s.box.Machines()[0].State == "running" })
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	if s.box.Calls("create") != 1 || s.value(`SELECT machine_id FROM agent_sessions`) != machine || s.value(`SELECT attempt::text FROM agent_sessions`) != "1" {
		t.Fatal("the restart did not continue the same attempt")
	}
	if n := len(s.session(id).Activities); n != 4 {
		t.Fatalf("%d entries: progress was shown twice", n)
	}
	s.cleaned()
}

// The worker can stop between InstaBox accepting the machine and the ID being
// saved. The label leads the next worker to it.
func TestRestartAdoptsAnUnsavedMachine(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	machine := s.box.Add(map[string]string{labelSession: id, labelAttempt: "1", labelWorkspace: s.ws})
	s.exec(`UPDATE agent_sessions SET leases=1,leased_until=now()-interval '1 second'`)
	s.box.Fail("create", 100, 500, "internal", true)
	s.start()
	// The adopted machine has no key here, so the run ends early, but on it.
	s.reaches(id, api.AgentSessionFailed)
	if s.box.Calls("create") != 0 || s.value(`SELECT machine_id FROM agent_sessions`) != machine {
		t.Fatal("did not use the machine that was already there")
	}
	if text := s.last(id).Text; !strings.Contains(text, "a key named CALVIN_KEY") {
		t.Fatal(text)
	}
	s.cleaned()
}

func TestStopDeletesTheMachine(t *testing.T) {
	s := setup(t, thinking+hold+success)
	id := s.delegate()
	s.start()
	s.running(id)
	s.box.Fail("delete", 1, 503, "host_unavailable", true)
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.until("the first deletion fails", func() bool { return s.box.Calls("delete") > 0 })
	// The next try waits a minute, but the sweep comes first.
	s.cleaned()
	if s.session(id).Session.State != api.AgentSessionStopped || len(s.hub.PullsFor(repoName)) != 0 {
		t.Fatal("a stopped session went on")
	}
}

func TestStopWhileTheMachineIsCreated(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	s.box.Hook("create", func() { s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil) })
	w := s.worker()
	w.o.beat = time.Minute // Notice only when the machine is there.
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	w.handle(t.Context(), job)
	if s.box.Calls("create") != 1 || len(s.box.Machines()) != 0 {
		t.Fatal("left a machine behind", s.box.Machines())
	}
	if got := s.session(id); got.Session.State != api.AgentSessionStopped || len(got.Activities) != 2 {
		t.Fatalf("a stopped session went on: %+v", got)
	}
}

func TestLostMachineIsRetriedOnce(t *testing.T) {
	s := setup(t, hold+fix+success)
	id := s.delegate()
	s.start()
	first := s.running(id)
	s.box.Lose(first)
	s.until("a second attempt starts", func() bool { return s.value(`SELECT attempt::text FROM agent_sessions`) == "2" })
	second := s.running(id)
	if second == first {
		t.Fatal("reused a lost machine")
	}
	// Stopped is as good as gone: the agent's process ended with it.
	s.box.SetState(second, "stopped", false)
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "lost twice") || s.box.Calls("create") != 2 {
		t.Fatal(text, s.box.Calls("create"))
	}
	s.cleaned()
}

func TestSecondAttemptUsesItsOwnBranch(t *testing.T) {
	s := setup(t, hold+fix+success)
	id := s.delegate()
	s.start()
	s.box.Lose(s.running(id))
	s.until("a second attempt starts", func() bool { return s.value(`SELECT attempt::text FROM agent_sessions`) == "2" })
	s.release(s.running(id), id)
	s.reaches(id, api.AgentSessionDone)
	if got := s.hub.PullsFor(repoName)[0].HeadBranch; got != "WR-1-agent-"+id[:8]+"-2" {
		t.Fatal(got)
	}
}

func TestSweepDeletesOnlyForgottenMachines(t *testing.T) {
	s := setup(t, hold+success)
	id := s.delegate()
	stop := s.start()
	current := s.running(id)
	stop()
	labels := func(session, attempt string) map[string]string {
		return map[string]string{labelSession: session, labelAttempt: attempt, labelWorkspace: s.ws}
	}
	finished := s.delegate()
	s.send("POST", "/agent-sessions/"+finished+"/stop", struct{}{}, 200, nil)
	queued := s.delegate()
	s.box.Add(labels(id, "1"))       // A second machine for the same attempt.
	s.box.Add(labels(finished, "1")) // Its session has ended.
	creating := s.box.Add(labels(queued, "1"))
	other := s.box.Add(labels("6f1d9a52-0d0e-4a51-9d0c-0c7a4a0f7a11", "1")) // Another Still's session.
	mine := s.box.Add(map[string]string{"purpose": "something else"})
	s.worker().sweep(t.Context())
	var left []string
	for _, m := range s.box.Machines() {
		left = append(left, m.ID)
	}
	if !slices.Equal(left, []string{current, creating, other, mine}) {
		t.Fatal(left)
	}
}

func TestThreeSessionsRunAtOnce(t *testing.T) {
	s := setup(t, fix+hold+success)
	var ids []string
	for range 5 {
		ids = append(ids, s.delegate())
	}
	// Two replicas compete for every session.
	s.start()
	s.start()
	for _, id := range ids[:3] {
		s.running(id)
	}
	time.Sleep(200 * time.Millisecond)
	if n := s.value(`SELECT count(*)::text FROM agent_sessions WHERE state='queued' AND leased_until IS NULL`); n != "2" || len(s.box.Machines()) != 3 {
		t.Fatalf("%s wait, %d machines", n, len(s.box.Machines()))
	}
	for _, id := range ids {
		s.release(s.running(id), id)
	}
	for _, id := range ids {
		s.reaches(id, api.AgentSessionDone)
	}
	s.cleaned()
	if s.box.Calls("create") != 5 || len(s.hub.PullsFor(repoName)) != 5 {
		t.Fatalf("%d machines, %d pull requests", s.box.Calls("create"), len(s.hub.PullsFor(repoName)))
	}
}

func TestClaimBelongsToOneWorker(t *testing.T) {
	s := setup(t, success)
	s.delegate()
	ctx := t.Context()
	first, err := s.service.Claim(ctx)
	if err != nil || first == nil {
		t.Fatal(first, err)
	}
	if again, err := s.service.Claim(ctx); err != nil || again != nil {
		t.Fatal("claimed twice", again, err)
	}
	s.exec(`UPDATE agent_sessions SET leased_until=now()-interval '1 second'`)
	second, err := s.service.Claim(ctx)
	if err != nil || second == nil || second.Lease != first.Lease+1 {
		t.Fatal(second, err)
	}
	report := agents.Report{Step: agents.StepStart, Text: "Late.", MachineID: "m", Lease: first.Lease}
	if err := s.service.Report(ctx, first.SessionID, first.Attempt, report); err != agents.ErrNotActive {
		t.Fatal("the first worker could still report", err)
	}
	if err := s.service.Renew(ctx, first); err != agents.ErrNotActive {
		t.Fatal("the first worker could still renew", err)
	}
	if err := s.service.Renew(ctx, second); err != nil {
		t.Fatal(err)
	}
}

func TestRunsThatEndWithoutAPull(t *testing.T) {
	result := func(kind string, cost string) string {
		return `echo '{"type":"result","subtype":"` + kind + `","is_error":false,"result":"Nothing to do.","total_cost_usd":` + cost + `}'` + "\n"
	}
	for name, c := range map[string]struct{ claude, want string }{
		"time without changes":      {thinking + "exit 124", "time limit of 60 minutes"},
		"budget without changes":    {result("error_max_budget_usd", "5.01") + "exit 1", "cost limit of $5.00"},
		"overspent without changes": {result("success", "7"), "cost limit of $5.00"},
		"error":                     {thinking + "echo upstream-secret-detail >&2; exit 1", "ended with an error"},
		"no result":                 {fix, "ended with an error"},
		"no changes":                {success, "without changing any files"},
		"workflow":                  {"mkdir -p .github/workflows; echo x > .github/workflows/x.yml\n" + success, "GitHub Actions file"},
		"symlink":                   {"ln -s /etc/passwd link\n" + success, "symbolic link"},
		"too many":                  {"for i in $(seq 301); do echo $i > f$i; done\n" + success, "changed 301 files"},
		"too large":                 {"head -c 9000000 /dev/zero > big\n" + success, "larger than 8 MB"},
		"broken git":                {"rm -rf .git\n" + success, "could not read the agent's changes"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, c.claude)
			id := s.delegate()
			s.start()
			s.reaches(id, api.AgentSessionFailed)
			if last := s.last(id); last.Kind != api.AgentActivityError || !strings.Contains(last.Text, c.want) || strings.Contains(last.Text, "upstream") {
				t.Fatalf("%+v", last)
			}
			if len(s.hub.PullsFor(repoName)) != 0 {
				t.Fatal("opened a pull request")
			}
			s.cleaned()
		})
	}
}

// The machine's own limit normally ends a run. Still also has one, for a
// machine that does not keep to it.
func TestStillEnforcesTheTimeLimit(t *testing.T) {
	s := setup(t, thinking+hold+success)
	id := s.delegate()
	s.start()
	s.running(id)
	s.exec(`UPDATE agent_sessions SET attempt_started_at=now()-interval '71 minutes',leases=leases+1,leased_until=NULL`)
	failed := s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "time limit") || failed.Usage.ActiveSeconds < 4200 {
		t.Fatal(text, failed.Usage)
	}
	s.cleaned()
}

func TestSessionsThatCannotStart(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(*site)
		want  string
	}{
		"no InstaBox": {func(s *site) {
			s.exec(`UPDATE agent_settings SET provider=NULL,credentials_ciphertext=NULL,connected_by=NULL,connected_at=NULL`)
		}, "is not connected"},
		"no GitHub": {func(s *site) {
			s.exec(`UPDATE github_connections SET app_id=NULL,private_key_ciphertext=NULL,connected_by=NULL,connected_at=NULL`)
		}, "GitHub is not connected"},
		"no repository": {func(s *site) { s.exec(`UPDATE github_repositories SET available=false`) }, "no linked GitHub repository"},
		"no access":     {func(s *site) { s.hub.SetRouteStatus(githubtest.RouteToken, 422, "") }, "GitHub rejected"},
		"other tool":    {func(s *site) { s.exec(`UPDATE agent_profiles SET tool='opencode'`) }, "only run Claude Code and Pi"},
		"provider":      {func(s *site) { s.exec(`UPDATE agent_profiles SET provider='gone'`) }, `no AI provider "gone"`},
		"model":         {func(s *site) { s.exec(`UPDATE agent_profiles SET tool='pi',model='gone'`) }, `Anthropic has no model "gone"`},
		"Claude Code":   {func(s *site) { s.exec(`UPDATE agent_profiles SET provider='fireworks'`) }, "Claude models from Anthropic"},
		"key name":      {func(s *site) { s.exec(`UPDATE agent_profiles SET key_name='calvin-key'`) }, "letters, digits and underscores"},
		"billing":       {func(s *site) { s.box.Fail("create", 1, 402, "credit_exhausted", false) }, "billing"},
		"refused":       {func(s *site) { s.box.Fail("list", 100, 401, "revoked_key", false) }, "refused the request"},
		"missing key":   {func(s *site) { s.exec(`UPDATE agent_profiles SET key_name='OTHER_KEY'`) }, "a key named OTHER_KEY"},
		"outage":        {func(s *site) { s.box.Fail("create", 1000, 503, "host_unavailable", true) }, "host_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, success)
			c.spoil(s)
			id := s.delegate()
			s.start()
			s.reaches(id, api.AgentSessionFailed)
			if text := s.last(id).Text; !strings.Contains(text, c.want) || strings.Contains(text, "upstream") {
				t.Fatal(text)
			}
			if len(s.box.Machines()) != 0 {
				t.Fatal("started a machine")
			}
		})
	}
}

func TestShortOutagesPass(t *testing.T) {
	s := setup(t, thinking+fix+success)
	s.box.Fail("create", 2, 503, "no_capacity", true)
	s.box.Fail("upload", 2, 503, "host_unavailable", true)
	s.box.Fail("exec", 2, 503, "host_unavailable", true)
	s.box.Fail("download", 1, 503, "host_unavailable", true)
	s.hub.FailNext(githubtest.RouteCreatePull, 502, "")
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionDone)
	if len(s.hub.PullsFor(repoName)) != 1 || s.value(`SELECT attempt::text FROM agent_sessions`) != "1" {
		t.Fatal("an outage started the work again")
	}
	s.cleaned()
}

func TestAdminTestChecksTheSetup(t *testing.T) {
	s := setup(t, success)
	check := func(agent string, version int64, ok bool, want string) {
		t.Helper()
		var out api.AgentTestResult
		s.send("POST", "/admin/agents/"+agent+"/test", api.ExpectedVersion{ExpectedVersion: version}, 200, &out)
		if out.Ok != ok || !strings.Contains(out.Message, want) {
			t.Fatalf("%+v", out)
		}
	}
	check(s.agentID, 1, true, "Calvin is set up")
	dash := s.agent("Dash", api.AgentToolClaudeCode, "anthropic", "DASH_KEY")
	s.exec(`UPDATE agent_profiles SET key_name='dash-key' WHERE id=$1`, dash.Id)
	check(dash.Id, 1, false, "underscores")
	huang := s.agent("Huang", api.AgentToolPi, "fireworks", "HUANG_KEY").Id
	check(huang, 1, true, "Huang is set up")
	s.exec(`UPDATE agent_profiles SET model='deepseek-v4p1-flash' WHERE id=$1`, huang)
	check(huang, 1, false, `Fireworks has no model "deepseek-v4p1-flash"`)
	s.exec(`UPDATE agent_profiles SET provider='gone' WHERE id=$1`, huang)
	check(huang, 1, false, `no AI provider "gone"`)
	check(s.agent("Ada", api.AgentToolPi, "coralbricks", "ADA_KEY").Id, 1, true, "Ada is set up")
	check(s.agent("Alan", api.AgentToolPi, "anthropic", "ALAN_KEY").Id, 1, true, "Alan is set up")
	check(s.agent("Grace", api.AgentToolOpenCode, "fireworks", "GRACE_KEY").Id, 1, false, "only run Claude Code and Pi")
	s.exec(`DELETE FROM github_project_repositories`)
	check(s.agentID, 1, false, "linked GitHub repository")
	s.exec(`UPDATE github_connections SET app_id=NULL,private_key_ciphertext=NULL,connected_by=NULL,connected_at=NULL`)
	check(s.agentID, 1, false, "GitHub is not connected")
	s.exec(`UPDATE agent_settings SET provider=NULL,credentials_ciphertext=NULL,connected_by=NULL,connected_at=NULL`)
	check(s.agentID, 1, false, "No sandbox is connected")
	if len(s.box.Machines()) != 0 || s.box.Calls("create") != 0 {
		t.Fatal("the test started a machine")
	}
}
