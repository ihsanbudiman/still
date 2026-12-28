package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/github/githubtest"
	"still/internal/instabox"
	"still/internal/instabox/instaboxtest"
	"still/internal/issues"
)

// again makes the next deletion due now instead of in a few minutes.
func (s *site) again() {
	s.exec(`UPDATE agent_sessions SET due_at=now() WHERE finished_at IS NOT NULL AND machine_deleted_at IS NULL AND due_at>now()`)
}

// refuse sends a request that must fail and returns the error code.
func (s *site) refuse(method, path string, body any, status int) string {
	s.t.Helper()
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(data)))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.owner})
	r.Header.Set("Idempotency-Key", strconv.FormatInt(time.Now().UnixNano(), 10))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	var out api.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != status {
		s.t.Fatalf("%s %s: want %d, got %d: %.300s", method, path, status, w.Code, w.Body)
	}
	return out.Code
}

// InstaBox's Free plan has one machine in all, so two of three sessions wait.
func TestFreePlanRunsOneSessionAfterAnother(t *testing.T) {
	s := setup(t, fix+hold+success)
	s.box.Limit(1)
	ids := []string{s.delegate(), s.delegate(), s.delegate()}
	s.start()
	s.until("two sessions wait for a machine", func() bool {
		return s.value(`SELECT count(*)::text FROM agent_sessions WHERE state='queued' AND waiting_since IS NOT NULL`) == "2"
	})
	// Far more tries than an outage may take.
	calls := s.box.Calls("create")
	s.until("they keep trying", func() bool { return s.box.Calls("create") > calls+2*maxFailures })
	if got := s.value(`SELECT max(failures)::text FROM agent_sessions`); got != "0" {
		t.Fatal("waiting counted as a failure", got)
	}
	left := slices.Clone(ids)
	s.until("all sessions are done", func() bool {
		for _, m := range s.box.Machines() {
			if id := m.Request.Metadata[labelSession]; s.box.Read(m.ID, instaboxtest.Home+"/"+id+"/pid") != nil {
				s.release(m.ID, id)
				left = slices.DeleteFunc(left, func(v string) bool { return v == id })
			}
		}
		return len(left) == 0 && s.value(`SELECT count(*)::text FROM agent_sessions WHERE state='done'`) == "3"
	})
	s.cleaned()
	if n := s.value(`SELECT count(*)::text FROM agent_activities WHERE body LIKE 'InstaBox cannot start another machine yet%'`); n != "2" {
		t.Fatalf("%s notes about waiting", n)
	}
	if n := s.value(`SELECT count(*)::text FROM agent_sessions WHERE waiting_since IS NOT NULL`); n != "0" || len(s.hub.PullsFor(repoName)) != 3 {
		t.Fatal(n)
	}
}

func TestEveryKindOfFullIsWaitedFor(t *testing.T) {
	s := setup(t, fix+success)
	for _, c := range []struct {
		status    int
		code      string
		retryable bool
	}{{429, "quota_exceeded", false}, {429, "concurrency_limit", true}, {429, "rate_limited", true}, {503, "no_capacity", true}} {
		s.box.Fail("create", 4, c.status, c.code, c.retryable)
	}
	// More often than an outage may last.
	s.box.CoolDown("create", maxFailures+1, 0)
	s.box.Fail("list", 2, 429, "rate_limited", true)
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionDone)
}

func TestWaitingEndsAfterADay(t *testing.T) {
	s := setup(t, fix+success)
	s.box.Limit(1)
	other := s.box.Add(map[string]string{"purpose": "something else"})
	id := s.delegate()
	s.start()
	s.until("the session waits", func() bool { return s.value(`SELECT count(waiting_since)::text FROM agent_sessions`) == "1" })
	s.exec(`UPDATE agent_sessions SET waiting_since=now()-interval '25 hours'`)
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "could not start a machine for 24 hours") {
		t.Fatal(text)
	}
	if left := s.box.Machines(); len(left) != 1 || left[0].ID != other {
		t.Fatal(left)
	}
}

// A deleted machine leaves room, so a waiting session must not sit out its minute.
func TestDeletionWakesTheOldestWaitingSession(t *testing.T) {
	s := setup(t, success)
	done, first, second := s.delegate(), s.delegate(), s.delegate()
	s.exec(`UPDATE agent_sessions SET state='done',finished_at=now(),machine_id='m_x',attempt_started_at=now() WHERE id=$1`, done)
	s.exec(`UPDATE agent_sessions SET waiting_since=now(),due_at=now()+interval '1 minute' WHERE id<>$1`, done)
	if job, err := s.service.Claim(t.Context()); job != nil || err != nil {
		t.Fatal(job, err)
	}
	if err := s.service.MachineDeleted(t.Context(), agents.Machine{SessionID: done, MachineID: "m_x"}); err != nil {
		t.Fatal(err)
	}
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != first {
		t.Fatal(job, err)
	}
	if job, err := s.service.Claim(t.Context()); job != nil || err != nil {
		t.Fatal("woke more than one", second, job, err)
	}
}

// Waking a machine needs room, too. The agent's work is on it, so the session
// waits instead of failing or starting over.
func TestPausedMachineWaitsForRoom(t *testing.T) {
	for _, code := range []string{"no_capacity", "concurrency_limit", "rate_limited", "quota_exceeded", "machine_cooldown"} {
		t.Run(code, func(t *testing.T) {
			s := setup(t, fix+hold+success)
			id := s.delegate()
			stop := s.start()
			machine := s.running(id)
			stop()
			s.box.SetState(machine, "suspended", false)
			s.box.Fail("resume", 10000, 429, code, code != "quota_exceeded")
			s.start()
			s.until("it keeps trying", func() bool { return s.box.Calls("resume") > 2*maxFailures })
			// A day in the queue ends a session, but this one is not in the queue.
			s.exec(`UPDATE agent_sessions SET waiting_since=now()-interval '25 hours'`)
			calls := s.box.Calls("resume")
			s.until("it still tries", func() bool { return s.box.Calls("resume") > calls+3 })
			if got := s.value(`SELECT concat_ws('|',state,failures,attempt,machine_id) FROM agent_sessions`); got != "working|0|1|"+machine {
				t.Fatal(got)
			}
			if n := s.value(`SELECT count(*)::text FROM agent_activities WHERE body LIKE 'InstaBox paused the machine%'`); n != "1" {
				t.Fatalf("%s notes about waiting", n)
			}
			s.box.Heal("resume")
			s.until("the machine is awake", func() bool { return s.box.Machines()[0].State == "running" })
			s.release(machine, id)
			s.reaches(id, api.AgentSessionDone)
			if n := s.box.Calls("create"); n != 1 {
				t.Fatal(n)
			}
			s.cleaned()
		})
	}
}

func TestPausedMachineWaitsOnlyUntilTheTimeLimit(t *testing.T) {
	s := setup(t, fix+hold+success)
	id := s.delegate()
	stop := s.start()
	machine := s.running(id)
	stop()
	s.box.SetState(machine, "suspended", false)
	s.box.Fail("resume", 10000, 503, "no_capacity", true)
	// The limit is 60 minutes, and the setup may take 10 more.
	s.exec(`UPDATE agent_sessions SET attempt_started_at=now()-interval '70 minutes'+interval '2 seconds'`)
	w := s.worker()
	w.o.full = time.Hour
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	w.handle(t.Context(), job)
	if got := s.value(`SELECT concat_ws('|',state,due_at<now()+interval '3 seconds') FROM agent_sessions`); got != "working|t" {
		t.Fatal("does not come back at the limit", got)
	}
	s.start()
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "could not wake it before the agent's time limit") {
		t.Fatal(text)
	}
	s.cleaned()
}

func TestDeletionWakesAPausedSessionFirst(t *testing.T) {
	s := setup(t, success)
	done, queued, paused := s.delegate(), s.delegate(), s.delegate()
	s.exec(`UPDATE agent_sessions SET state='done',finished_at=now(),machine_id='m_x',attempt_started_at=now() WHERE id=$1`, done)
	s.exec(`UPDATE agent_sessions SET waiting_since=now(),due_at=now()+interval '1 minute' WHERE id<>$1`, done)
	s.exec(`UPDATE agent_sessions SET state='working',machine_id='m_y',attempt_started_at=now() WHERE id=$1`, paused)
	if err := s.service.MachineDeleted(t.Context(), agents.Machine{SessionID: done, MachineID: "m_x"}); err != nil {
		t.Fatal(err)
	}
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != paused {
		t.Fatal(job, err, queued)
	}
}

// A lost machine puts the session back in the queue, where its day starts again.
func TestLostMachineStartsANewWait(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	s.exec(`UPDATE agent_sessions SET state='working',machine_id='m_x',attempt_started_at=now(),waiting_since=now()-interval '25 hours'`)
	if err := s.service.Retry(t.Context(), id, 1, false); err != nil {
		t.Fatal(err)
	}
	if got := s.value(`SELECT concat_ws('|',state,coalesce(waiting_since::text,'none')) FROM agent_sessions`); got != "queued|none" {
		t.Fatal(got)
	}
}

// lose leaves a session whose machine stopped and could not be deleted.
func (s *site) lose(id string) string {
	s.t.Helper()
	stop := s.start()
	machine := s.running(id)
	stop()
	s.box.SetState(machine, "stopped", false)
	s.box.Fail("delete", 1, 503, "host_unavailable", true)
	s.claim(s.worker())
	if got := s.value(`SELECT concat_ws('|',state,attempt,failures,machine_id IS NULL,create_requested_at IS NOT NULL) FROM agent_sessions`); got != "queued|2|0|t|t" || len(s.box.Machines()) != 1 {
		s.t.Fatal(got, s.box.Machines())
	}
	return machine
}

// The next attempt forgets the lost machine's ID, but only the saved key can
// still delete it.
func TestConnectionStaysUntilALostMachineIsGone(t *testing.T) {
	s := setup(t, fix+hold+success)
	id := s.delegate()
	s.lose(id)
	s.keyIsHeld()
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.keyIsHeld()
	w := s.worker()
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
	s.box.Fail("delete", 1, 503, "host_unavailable", true)
	w.sweep(t.Context())
	s.keyIsHeld()
	w.sweep(t.Context())
	if left := s.box.Machines(); len(left) != 0 || s.value(openRequests) != "0" {
		t.Fatal(left)
	}
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

// The lost machine deleted itself, so the sweep finds none.
func TestSweepSettlesALostMachineThatIsGone(t *testing.T) {
	s := setup(t, fix+hold+success)
	s.box.Lose(s.lose(s.delegate()))
	w := s.worker()
	w.sweep(t.Context())
	s.keyIsHeld()
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
	w.sweep(t.Context())
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

// nextRuns has w handle the session until the agent runs on another machine than
// old. The channel closes when w is done with it.
func (s *site) nextRuns(w *Worker, id, old string) (string, <-chan struct{}) {
	s.t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); s.claim(w) }()
	var next string
	s.until("the next machine runs", func() bool {
		for _, m := range s.box.Machines() {
			if m.ID != old && s.box.Read(m.ID, instaboxtest.Home+"/"+id+"/pid") != nil {
				next = m.ID
			}
		}
		return next != ""
	})
	return next, done
}

// The next attempt may start and end before any sweep. Its own machine says
// nothing about the lost one, not even if it was found after a lost answer.
func TestNewMachineDoesNotSettleTheLostOne(t *testing.T) {
	for name, answerLost := range map[string]bool{"created": false, "found": true} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, fix+hold+success)
			id := s.delegate()
			lost := s.lose(id)
			w := s.worker() // Not started, because that begins with a sweep.
			if answerLost {
				s.box.Fail("operation", 1, 502, "bad_gateway", true)
				s.claim(w)
				if len(s.box.Machines()) != 2 {
					t.Fatal(s.box.Machines())
				}
			}
			next, done := s.nextRuns(w, id, lost)
			s.release(next, id)
			<-done
			s.reaches(id, api.AgentSessionDone)
			w.deleteLeftovers(t.Context())
			if m := s.box.Machines(); len(m) != 1 || m[0].ID != lost || s.box.Calls("create") != 2 || s.value(`SELECT (machine_deleted_at IS NOT NULL)::text FROM agent_sessions`) != "true" {
				t.Fatal(m)
			}
			s.keyIsHeld()
			s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
			w.sweep(t.Context())
			if left := s.box.Machines(); len(left) != 0 || s.value(openRequests) != "0" {
				t.Fatal(left)
			}
			s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
		})
	}
}

// The second machine is lost and deleted. The first one, whose answer got lost,
// may still turn up.
func TestDeletedLostMachineKeepsAnEarlierLostCreate(t *testing.T) {
	s := setup(t, fix+hold+success)
	id := s.delegate()
	s.box.Fail("create", 1, 500, "internal", true)
	w := s.worker()
	s.claim(w)
	machine, done := s.nextRuns(w, id, "")
	s.box.SetState(machine, "error", false)
	<-done
	if got := s.value(`SELECT concat_ws('|',state,attempt) FROM agent_sessions`); got != "queued|2" || len(s.box.Machines()) != 0 {
		t.Fatal(got, s.box.Machines())
	}
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.keyIsHeld()
	s.box.Add(map[string]string{labelSession: id, labelAttempt: "1", labelWorkspace: s.ws})
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
	w.sweep(t.Context())
	if left := s.box.Machines(); len(left) != 0 || s.value(openRequests) != "0" {
		t.Fatal(left)
	}
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

// InstaBox counts a machine that failed to start, so it must make room.
func TestBrokenMachineIsReplaced(t *testing.T) {
	s := setup(t, fix+success)
	s.box.Limit(1)
	id := s.delegate()
	s.box.SetState(s.box.Add(map[string]string{labelSession: id, labelAttempt: "1", labelWorkspace: s.ws}), "error", false)
	s.start()
	s.reaches(id, api.AgentSessionDone)
	if n := s.box.Calls("create"); n != 1 {
		t.Fatal(n)
	}
	s.cleaned()
}

func TestUndeletedMachineIsReportedAndCanBeFixed(t *testing.T) {
	s := setup(t, fix+success)
	s.box.Fail("delete", 10000, 403, "missing_scope", false)
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionDone)
	machine := s.box.Machines()[0].ID
	const kept = `SELECT count(*)::text FROM audit_log WHERE action='agent.machine.kept'`
	replace := api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: instaboxtest.Key, ExpectedVersion: 2}
	if code := s.refuse("PUT", "/admin/agent-connection", replace, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	if s.value(kept) != "0" {
		t.Fatal("reported before several tries")
	}
	s.until("the third try fails", func() bool { s.again(); return s.value(kept) != "0" })
	tries := s.box.Calls("delete")
	s.until("more tries fail", func() bool { s.again(); return s.box.Calls("delete") > tries+10 })
	if n := s.value(kept); n != "1" {
		t.Fatalf("reported %s times", n)
	}
	entry := s.value(`SELECT concat_ws('|',category,coalesce(project_id::text,'none'),source,subject,detail) FROM audit_log WHERE action='agent.machine.kept'`)
	for _, want := range []string{"workspace|none|agent|InstaBox machine " + machine + "|", "missing_scope", "machines:delete"} {
		if !strings.Contains(entry, want) {
			t.Fatalf("the entry lacks %q: %s", want, entry)
		}
	}
	if strings.Contains(entry, "upstream") || strings.Contains(entry, "WR-") {
		t.Fatal(entry)
	}
	lines := logged.about(id)
	for _, want := range []string{"machine " + machine + " could not be deleted, try 3", "code=missing_scope", "status=403", "request=req_synthetic"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the log lacks %q: %s", want, lines)
		}
	}
	if strings.Contains(lines, "upstream-detail") || strings.Contains(lines, instaboxtest.Key) || strings.Contains(lines, "Fixed add") {
		t.Fatal(lines)
	}
	var result api.AgentTestResult
	s.send("POST", "/admin/agents/"+s.agentID+"/test", api.ExpectedVersion{ExpectedVersion: 1}, 200, &result)
	if result.Ok || !strings.Contains(result.Message, "machines:delete") {
		t.Fatalf("%+v", result)
	}

	// Only a better key helps now, so replacing works while disconnecting does not.
	if code := s.refuse("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	s.send("PUT", "/admin/agent-connection", replace, 200, nil)
	s.box.Heal("delete")
	s.until("the machine is deleted", func() bool { s.again(); return len(s.box.Machines()) == 0 })
	s.cleaned()
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 3}, 200, nil)
}

// A key without the delete scope is refused for a machine that InstaBox has
// already deleted, too.
func TestMachineThatDeletedItselfIsDone(t *testing.T) {
	s := setup(t, fix+success)
	s.box.Fail("delete", 10000, 403, "missing_scope", false)
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionDone)
	s.box.Lose(s.box.Machines()[0].ID)
	s.until("the machine is recorded as gone", func() bool {
		s.again()
		return s.value(`SELECT count(machine_deleted_at)::text FROM agent_sessions`) == "1"
	})
}

func TestNotFoundWithANewKeyProvesNothing(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	// The machine is in the account of the earlier key.
	s.exec(`UPDATE agent_sessions SET state='stopped',finished_at=now(),machine_id='m_other',sandbox_provider='instabox',attempt_started_at=now()-interval '1 hour',due_at=now()`)
	w := s.worker()
	w.deleteLeftovers(t.Context())
	if s.value(`SELECT count(machine_deleted_at)::text FROM agent_sessions`) != "0" || !strings.Contains(logged.about(id), "code=not_found") {
		t.Fatal("not found with another key counted as deleted")
	}
	// After a day InstaBox has deleted it, wherever it was.
	s.exec(`UPDATE agent_sessions SET attempt_started_at=now()-interval '26 hours',due_at=now()`)
	w.deleteLeftovers(t.Context())
	if s.value(`SELECT count(machine_deleted_at)::text FROM agent_sessions`) != "1" {
		t.Fatal("kept asking for a machine that cannot exist")
	}
}

// InstaBox deletes every machine within a day, so Still may stop asking then,
// even if it has no key to ask with.
func TestOldMachineIsNotAskedForForever(t *testing.T) {
	s := setup(t, success)
	old, recent := s.delegate(), s.delegate()
	s.exec(`UPDATE agent_sessions SET state='stopped',finished_at=now(),due_at=now(),machine_id='m_'||id,sandbox_provider='instabox'`)
	s.exec(`UPDATE agent_sessions SET attempt_started_at=now()-interval '26 hours' WHERE id=$1`, old)
	s.exec(`UPDATE agent_sessions SET attempt_started_at=now()-interval '24 hours' WHERE id=$1`, recent)
	s.exec(`UPDATE agent_settings SET provider=NULL,credentials_ciphertext=NULL,connected_by=NULL,connected_at=NULL`)
	w := s.worker()
	for range 4 {
		s.again()
		w.deleteLeftovers(t.Context())
	}
	if got := s.value(`SELECT string_agg(id::text,',') FROM agent_sessions WHERE machine_deleted_at IS NOT NULL`); got != old {
		t.Fatal(got)
	}
	if got := s.value(`SELECT string_agg(subject,',') FROM audit_log WHERE action='agent.machine.kept'`); got != "InstaBox machine m_"+recent {
		t.Fatal(got)
	}
	if lines := logged.about(old); lines != "" {
		t.Fatal(lines)
	}
}

// Whoever stops a session while its machine is being created leaves a machine
// that only the saved key can find.
func TestConnectionStaysWhileAStoppedMachineIsCreated(t *testing.T) {
	for name, stop := range map[string]func(s *site, id string){
		"stop": func(s *site, id string) { s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil) },
		"remove the agent": func(s *site, _ string) {
			s.send("DELETE", "/admin/agents/"+s.agentID, api.ExpectedVersion{ExpectedVersion: 1}, 200, nil)
		},
		"delete the issue": func(s *site, id string) {
			s.send("DELETE", "/issues/"+s.value(`SELECT issue_id::text FROM agent_sessions WHERE id=$1`, id), struct{}{}, 200, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, fix+success)
			issues.Register(s.mux, s.db)
			id := s.delegate()
			refused := func() {
				t.Helper()
				for method, body := range map[string]any{
					"DELETE": api.ExpectedVersion{ExpectedVersion: 2},
					"PUT":    api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "ibk_other", ExpectedVersion: 2},
				} {
					if code := s.refuse(method, "/admin/agent-connection", body, 409); code != "agent_machines_active" {
						t.Fatal(method, code)
					}
				}
			}
			s.box.Hook("create", func() { stop(s, id); refused() })
			w := s.worker()
			w.o.beat = time.Minute // Notice only when the machine is there.
			job, err := s.service.Claim(t.Context())
			if err != nil || job == nil {
				t.Fatal(job, err)
			}
			w.handle(t.Context(), job)
			if s.value(`SELECT state FROM agent_sessions`) != "stopped" || s.box.Calls("create") != 1 || len(s.box.Machines()) != 0 {
				t.Fatal("left a machine behind", s.box.Machines())
			}
			// The worker found and deleted the machine, so nothing needs the key now.
			s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
		})
	}
}

// The worker notices the stop and gives up while InstaBox is still creating the
// machine, so its own look comes too early. The next sweep needs the key.
func TestMachineThatTurnsUpLateIsDeleted(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	handled := make(chan struct{})
	s.box.Hook("create", func() {
		s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
		<-handled
	})
	w := s.worker()
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	w.handle(t.Context(), job)
	early := len(s.box.Machines())
	close(handled)
	s.until("the machine turns up", func() bool { return len(s.box.Machines()) == 1 })
	if early != 0 {
		t.Fatal("the machine was there too early for this test")
	}
	if code := s.refuse("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	w.sweep(t.Context())
	if left := s.box.Machines(); len(left) != 0 {
		t.Fatal(left)
	}
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

const openRequests = `SELECT count(create_requested_at)::text FROM agent_sessions`

// claim makes the only session due and has one worker handle it once.
func (s *site) claim(w *Worker) {
	s.t.Helper()
	s.exec(`UPDATE agent_sessions SET due_at=now()`)
	job, err := s.service.Claim(s.t.Context())
	if err != nil || job == nil {
		s.t.Fatal(job, err)
	}
	w.handle(s.t.Context(), job)
}

// keyIsHeld checks that nobody can take or replace the saved key.
func (s *site) keyIsHeld() {
	s.t.Helper()
	for method, body := range map[string]any{
		"DELETE": api.ExpectedVersion{ExpectedVersion: 2},
		"PUT":    api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "ibk_other", ExpectedVersion: 2},
	} {
		if code := s.refuse(method, "/admin/agent-connection", body, 409); code != "agent_machines_active" {
			s.t.Fatal(method, code)
		}
	}
}

// InstaBox makes the machine, but the answer gets lost. Until the next try finds
// it, only the saved key can.
func TestConnectionStaysAfterALostCreate(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	s.box.Fail("operation", 1, 502, "bad_gateway", true)
	s.claim(s.worker())
	if got := s.value(`SELECT concat_ws('|',state,leased_until IS NULL,failures,machine_id IS NULL) FROM agent_sessions`); got != "queued|t|1|t" || len(s.box.Machines()) != 1 {
		t.Fatal(got, s.box.Machines())
	}
	s.keyIsHeld()
	s.start()
	s.reaches(id, api.AgentSessionDone)
	if s.box.Calls("create") != 1 {
		t.Fatal("did not continue on the machine that was there")
	}
	s.cleaned()
	// That machine may not be the one that was asked for, so a sweep has to settle it.
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
	s.until("the sweep settles it", func() bool { return s.value(openRequests) == "0" })
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

func TestConnectionStaysAfterTheLastLostCreate(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	s.exec(`UPDATE agent_sessions SET failures=$1`, maxFailures-1)
	s.box.Fail("operation", 1, 502, "bad_gateway", true)
	w := s.worker()
	s.claim(w)
	if s.session(id).Session.State != api.AgentSessionFailed || len(s.box.Machines()) != 1 {
		t.Fatal(s.last(id), s.box.Machines())
	}
	s.keyIsHeld()
	// While the machine cannot be deleted, it still needs the key.
	s.box.Fail("delete", 1, 503, "host_unavailable", true)
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
	w.sweep(t.Context())
	s.keyIsHeld()
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()`)
	w.sweep(t.Context())
	if left := s.box.Machines(); len(left) != 0 || s.value(openRequests) != "0" {
		t.Fatal(left)
	}
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

// No machine ever turns up. A list that is too early does not prove that.
func TestSweepSettlesACreateWithoutAMachine(t *testing.T) {
	for _, state := range []string{"queued", "failed"} {
		t.Run(state, func(t *testing.T) {
			s := setup(t, success)
			s.delegate()
			if state == "failed" {
				s.exec(`UPDATE agent_sessions SET failures=$1`, maxFailures-1)
			}
			s.box.Fail("create", 1, 500, "internal", true)
			w := s.worker()
			s.claim(w)
			if got := s.value(`SELECT state FROM agent_sessions`); got != state {
				t.Fatal(got)
			}
			w.sweep(t.Context())
			s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '9 minutes'`)
			w.sweep(t.Context())
			s.keyIsHeld()
			s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes'`)
			s.box.Fail("list", 1, 503, "unavailable", true)
			w.sweep(t.Context())
			s.keyIsHeld()
			w.sweep(t.Context())
			if n := s.value(openRequests); n != "0" {
				t.Fatal(n)
			}
			s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
		})
	}
}

// The saved key cannot even list machines any more. A new one is the only way on.
func TestLostCreateDoesNotKeepABrokenKey(t *testing.T) {
	s := setup(t, success)
	s.delegate()
	s.exec(`UPDATE agent_sessions SET failures=$1`, maxFailures-1)
	s.box.Fail("create", 1, 500, "internal", true)
	w := s.worker()
	s.claim(w)
	s.box.Fail("list", 100, 401, "revoked_key", false)
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes',finished_at=now()-interval '11 minutes'`)
	w.sweep(t.Context())
	if code := s.refuse("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	s.send("PUT", "/admin/agent-connection", api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: instaboxtest.Key, ExpectedVersion: 2}, 200, nil)
	// InstaBox has deleted whatever there was after a day.
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '26 hours'`)
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 3}, 200, nil)
}

// InstaBox said no, so there is no machine and a bad key can go at once.
func TestRefusedCreateHoldsNothing(t *testing.T) {
	for _, c := range []struct {
		kind   string
		status int
		code   string
		state  string
	}{
		{"create", 400, "bad_request", "failed"}, {"create", 401, "revoked_key", "failed"}, {"create", 402, "credit_exhausted", "failed"},
		{"create", 403, "missing_scope", "failed"}, {"create", 409, "feature_disabled", "failed"},
		{"create", 429, "quota_exceeded", "queued"}, {"create", 503, "no_capacity", "queued"}, {"operation", 200, "no_capacity", "queued"},
	} {
		t.Run(c.kind+" "+c.code, func(t *testing.T) {
			s := setup(t, success)
			s.delegate()
			s.box.Fail(c.kind, 1, c.status, c.code, false)
			s.claim(s.worker())
			if got := s.value(`SELECT concat_ws('|',state,create_requested_at IS NULL) FROM agent_sessions`); got != c.state+"|t" || s.box.Calls("create") != 1 {
				t.Fatal(got)
			}
			s.send("PUT", "/admin/agent-connection", api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "ibk_other", ExpectedVersion: 2}, 200, nil)
		})
	}
}

func TestConnectionGoesAfterStoppingAWaitingSession(t *testing.T) {
	s := setup(t, success)
	s.box.Limit(1)
	s.box.Add(map[string]string{"purpose": "something else"})
	id := s.delegate()
	s.claim(s.worker())
	if got := s.value(`SELECT concat_ws('|',state,waiting_since IS NOT NULL,base_commit IS NOT NULL) FROM agent_sessions`); got != "queued|t|t" {
		t.Fatal(got)
	}
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

// The plan may be full because of the very machine whose answer got lost.
func TestRefusalKeepsAnEarlierLostCreate(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	s.box.Fail("create", 1, 500, "internal", true)
	s.box.Fail("create", 1, 429, "quota_exceeded", false)
	w := s.worker()
	s.claim(w)
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '3 minutes'`)
	s.claim(w)
	if got := s.value(`SELECT concat_ws('|',waiting_since IS NOT NULL,create_requested_at<now()-interval '2 minutes') FROM agent_sessions`); got != "t|t" || s.box.Calls("create") != 2 {
		t.Fatal(got)
	}
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.keyIsHeld()
}

// The refusal arrives after somebody stopped the session.
func TestRefusalAfterAStopHoldsNothing(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	s.box.Fail("create", 1, 429, "quota_exceeded", false)
	s.box.Hook("create", func() { s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil); s.keyIsHeld() })
	w := s.worker()
	w.o.beat = time.Minute
	s.claim(w)
	if n := s.value(openRequests); n != "0" || s.session(id).Session.State != api.AgentSessionStopped {
		t.Fatal(n)
	}
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

func TestOldMachineDoesNotSettleANewAttempt(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	other := s.delegate()
	s.exec(`UPDATE agent_sessions SET attempt=2,create_requested_at=now() WHERE id=$1`, id)
	s.exec(`UPDATE agent_sessions SET create_requested_at=now()-interval '11 minutes' WHERE id=$1`, other)
	s.box.Add(map[string]string{labelSession: id, labelAttempt: "1", labelWorkspace: s.ws})
	w := s.worker()
	// A look at one session says nothing about another.
	w.sweepSession(t.Context(), &agents.Job{SessionID: id, WorkspaceID: s.ws})
	if n := s.value(openRequests); n != "2" || len(s.box.Machines()) != 0 {
		t.Fatal(n, s.box.Machines())
	}
	w.sweep(t.Context())
	if got := s.value(`SELECT string_agg(id::text,',') FROM agent_sessions WHERE create_requested_at IS NOT NULL`); got != id {
		t.Fatal(got)
	}
}

// Another worker has the session, or somebody stopped it: ask for nothing.
func TestOnlyTheClaimMayAskForAMachine(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	for _, change := range []string{`leases=leases+1`, `leased_until=now()-interval '1 second'`, `state='stopped',finished_at=now()`} {
		s.exec(`UPDATE agent_sessions SET state='queued',finished_at=NULL,leases=$1,leased_until=now()+interval '1 minute'`, job.Lease)
		s.exec(`UPDATE agent_sessions SET ` + change)
		if _, err := s.service.CreateRequested(t.Context(), job); err != agents.ErrNotActive || s.value(openRequests) != "0" {
			t.Fatal(id, change, err)
		}
	}
}

// InstaBox pauses a machine at the plan's longest run and then lets nothing wake
// it for up to 135 minutes. It says for how long, usually.
func TestPausedMachineComesBackAfterItsCooldown(t *testing.T) {
	for name, c := range map[string]struct{ after, from, to time.Duration }{
		"told":            {40 * time.Minute, 39 * time.Minute, 41 * time.Minute},
		"past the limit":  {135 * time.Minute, 68 * time.Minute, 71 * time.Minute},
		"not told":        {0, 0, time.Minute},
		"sooner than us":  {time.Second, 0, time.Minute},
		"an odd big wait": {240 * time.Hour, 68 * time.Minute, 71 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, fix+hold+success)
			id := s.delegate()
			stop := s.start()
			machine := s.running(id)
			stop()
			s.box.SetState(machine, "suspended", false)
			s.box.CoolDown("resume", 1, c.after)
			w := s.worker()
			w.o.full = 30 * time.Second
			s.claim(w)
			if got := s.value(`SELECT concat_ws('|',state,failures,waiting_since IS NOT NULL,due_at-now() BETWEEN $1 AND $2) FROM agent_sessions`, c.from, c.to); got != "working|0|t|t" {
				t.Fatal(got, s.value(`SELECT (due_at-now())::text FROM agent_sessions`))
			}
			s.exec(`UPDATE agent_sessions SET due_at=now()`)
			s.start()
			s.until("the machine is awake", func() bool { return s.box.Machines()[0].State == "running" })
			s.release(machine, id)
			s.reaches(id, api.AgentSessionDone)
			if n := s.value(`SELECT count(*)::text FROM agent_activities WHERE body LIKE 'InstaBox paused the machine%'`); n != "1" || s.box.Calls("create") != 1 {
				t.Fatalf("%s notes about waiting", n)
			}
			s.cleaned()
		})
	}
}

// The pause can also come between two commands.
func TestCooldownDuringARunIsWaitedFor(t *testing.T) {
	s := setup(t, fix+hold+success)
	id := s.delegate()
	s.start()
	machine := s.running(id)
	s.box.CoolDown("exec", 3*maxFailures, 0)
	calls := s.box.Calls("exec")
	s.until("it keeps trying", func() bool { return s.box.Calls("exec") > calls+2*maxFailures })
	if got := s.value(`SELECT concat_ws('|',state,failures,attempt) FROM agent_sessions`); got != "working|0|1" {
		t.Fatal(got)
	}
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	s.cleaned()
}

// Before the code is recorded no machine can exist, so nothing holds the key.
func TestConnectionGoesWhenNoMachineWasAskedFor(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

func TestMachineThatCannotBeLookedForIsLogged(t *testing.T) {
	s := setup(t, fix+success)
	id := s.delegate()
	s.box.Hook("create", func() {
		s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
		s.exec(`UPDATE agent_settings SET credentials_ciphertext='\x00'`)
	})
	w := s.worker()
	w.o.beat = time.Minute
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	w.handle(t.Context(), job)
	lines := logged.about(id)
	for _, want := range []string{"workspace=" + s.ws, "a machine may be left in InstaBox"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the log lacks %q: %s", want, lines)
		}
	}
	if strings.Contains(lines, instaboxtest.Key) || strings.Contains(lines, "Fix add") {
		t.Fatal(lines)
	}
}

func TestConnectionStaysWhileMachinesNeedIt(t *testing.T) {
	s := setup(t, fix+hold+success)
	id := s.delegate()
	disconnect := func(status int) {
		t.Helper()
		if status == 200 {
			s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, status, nil)
		} else if code := s.refuse("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, status); code != "agent_machines_active" {
			t.Fatal(code)
		}
	}
	// Claimed, so a machine may be on its way although no ID is saved.
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	disconnect(409)
	if err := s.service.Release(t.Context(), job, 0, false); err != nil {
		t.Fatal(err)
	}
	stop := s.start()
	machine := s.running(id)
	disconnect(409)
	if code := s.refuse("PUT", "/admin/agent-connection", api.SaveAgentConnectionInput{Provider: api.SandboxInstaBox, ApiKey: "ibk_other", ExpectedVersion: 2}, 409); code != "agent_machines_active" {
		t.Fatal(code)
	}
	if s.value(`SELECT version::text FROM agent_settings`) != "2" {
		t.Fatal("a refused change was saved")
	}
	stop()
	s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil)
	disconnect(409)
	s.start()
	s.cleaned()
	// A session that waits for its turn has nothing to delete.
	s.exec(`UPDATE agent_sessions SET machine_id=NULL,machine_deleted_at=NULL,state='queued',finished_at=NULL,due_at=now()+interval '1 hour'`)
	disconnect(200)
	_ = machine
}

func TestUnreadableKeyCanBeRemoved(t *testing.T) {
	s := setup(t, success)
	s.delegate()
	s.exec(`UPDATE agent_sessions SET state='working',machine_id='m_x',attempt_started_at=now()`)
	s.exec(`UPDATE agent_settings SET credentials_ciphertext='\x00'`)
	s.send("DELETE", "/admin/agent-connection", api.ExpectedVersion{ExpectedVersion: 2}, 200, nil)
}

func TestRefusedPullRequestFailsAtOnce(t *testing.T) {
	s := setup(t, fix+success)
	s.hub.SetRouteStatus(githubtest.RouteCreatePull, 422, "")
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "GitHub did not accept the request.") || !strings.Contains(text, "draft pull requests") {
		t.Fatal(text)
	}
	if n := s.hub.Calls(githubtest.RouteCreatePull); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	if lines := logged.about(id); !strings.Contains(lines, "no pull request: GitHub code=rejected") {
		t.Fatal(lines)
	}
	s.cleaned()
}

func TestFailedRunLeavesARedactedTrace(t *testing.T) {
	s := setup(t, `echo "padding padding" >&2
echo "Error: provider answered 529" >&2
echo "ANTHROPIC_API_KEY=s3cr3tvalue" >&2
echo "while working on: add() subtracts" >&2
exit 3
`)
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionFailed)
	lines := logged.about(id)
	for _, want := range []string{`status="3"`, "provider answered 529", "[hidden]", "[ticket text]", "failed: Claude Code ended with an error"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the log lacks %q: %s", want, lines)
		}
	}
	if strings.Contains(lines, "s3cr3t") || strings.Contains(lines, "subtracts") {
		t.Fatal(lines)
	}
	if text := s.last(id).Text; strings.Contains(text, "529") {
		t.Fatal("the error output reached the ticket", text)
	}
	s.cleaned()
}

func TestKilledIsNotTheTimeLimit(t *testing.T) {
	s := setup(t, thinking+"kill -9 $$\n")
	id := s.delegate()
	s.start()
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "out of memory") || strings.Contains(text, "time limit") {
		t.Fatal(text)
	}
}

// The machine answers, but its disk is new: the agent and its work are gone.
func TestEmptyDiskIsALostMachine(t *testing.T) {
	s := setup(t, hold+fix+success)
	id := s.delegate()
	s.start()
	machine := s.running(id)
	client, err := instabox.New(instabox.Options{BaseURL: s.box.URL(), APIKey: instaboxtest.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Exec(t.Context(), machine, instabox.ExecRequest{Cmd: `mv "$DIR" "$DIR.gone" && rm -rf "$DIR.gone"`,
		Envs: map[string]string{"DIR": instaboxtest.Home + "/" + id}, TimeoutSeconds: 10}); err != nil {
		t.Fatal(err)
	}
	s.until("a second attempt starts", func() bool { return s.value(`SELECT attempt::text FROM agent_sessions`) == "2" })
	s.release(s.running(id), id)
	s.reaches(id, api.AgentSessionDone)
}

// onMachine prepares a machine without Still's database around it.
func onMachine(t *testing.T, claude string, prepare func(*instaboxtest.Fake)) (*instaboxtest.Fake, machine) {
	t.Helper()
	t.Parallel()
	fake := instaboxtest.New(t, claude, "CALVIN_KEY")
	prepare(fake)
	box, err := newInstaBox(agents.Connection{Key: instaboxtest.Key}, Options{InstaBoxURL: fake.URL(), home: instaboxtest.Home})
	if err != nil {
		t.Fatal(err)
	}
	created, err := box.Create(t.Context(), machineRequest(&agents.Job{SessionID: "s", Attempt: 1, WorkspaceID: "w", Sandbox: api.SandboxInstaBox,
		Settings: agents.Settings{Provider: "anthropic", Endpoint: &agents.Endpoint{BaseURL: "https://api.anthropic.com"}, KeyName: "CALVIN_KEY", MaxMinutes: 60}}, ""))
	if err != nil {
		t.Fatal(err)
	}
	m := machine{box: box, id: created.ID, dir: instaboxtest.Home + "/s"}
	for name, data := range map[string][]byte{"repo.tar.gz": archive(t, map[string]string{"a": "a\n"}), "prompt.md": []byte("Hi"), "run.sh": runScript} {
		if err := m.upload(t.Context(), name, data); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.run(t.Context(), "setup", setupScript, time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	return fake, m
}

func (m machine) launch(t *testing.T, seconds, keyWait string) {
	t.Helper()
	if _, err := m.run(t.Context(), "launch", launchScript, time.Minute, map[string]string{
		"KEY_NAME": "CALVIN_KEY", "MODEL": "m", "MAX_USD": "1.00", "MAX_SECONDS": seconds, "KEY_WAIT": keyWait}); err != nil {
		t.Fatal(err)
	}
}

func (m machine) state(t *testing.T, want string) {
	t.Helper()
	var state string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var err error
		if state, _, err = peek(t.Context(), m, 0); err != nil {
			t.Fatal(err)
		}
		if state == want {
			return
		}
	}
	t.Fatalf("want %q, got %q", want, state)
}

func TestMachineEndsTheAgentAtTheLimit(t *testing.T) {
	fake, m := onMachine(t, "while true; do sleep 0.1; done\n", func(*instaboxtest.Fake) {})
	m.state(t, "ready")
	m.launch(t, "2", "0")
	m.state(t, "running")
	// The agent must outlive the command that started it, so it leads its own session.
	pid := strings.TrimSpace(string(fake.Read(m.id, m.dir+"/pid")))
	if group, err := exec.Command("ps", "-o", "pgid=", "-p", pid).Output(); err != nil || strings.TrimSpace(string(group)) != pid {
		t.Fatalf("not detached: pid %s in group %s %v", pid, group, err)
	}
	// Starting twice must not run it twice.
	m.launch(t, "2", "0")
	if now := strings.TrimSpace(string(fake.Read(m.id, m.dir+"/pid"))); now != pid {
		t.Fatal("started again")
	}
	m.state(t, "exited 124")
}

func TestMachineWaitsForALateKey(t *testing.T) {
	fake, m := onMachine(t, `printf '%s' "$ANTHROPIC_API_KEY" >"$STILL_DIR/key"`+"\n", (*instaboxtest.Fake).HoldSecrets)
	m.launch(t, "30", "25")
	m.state(t, "running")
	fake.DeliverSecrets()
	m.state(t, "exited 0")
	if key := string(fake.Read(m.id, m.dir+"/key")); key != "ibsec_placeholder_CALVIN_KEY" {
		t.Fatal(key)
	}
}

func TestPeekNeverRestartsAStartedAgent(t *testing.T) {
	_, m := onMachine(t, "", func(*instaboxtest.Fake) {})
	for script, want := range map[string]string{
		`cd "$STILL_DIR" && mkdir -p started && rm -f ready pid status`: "gone",
		`cd "$STILL_DIR" && rm -rf started ready status`:                "absent",
	} {
		if _, err := m.run(t.Context(), "test", script, time.Minute, nil); err != nil {
			t.Fatal(err)
		}
		m.state(t, want)
	}
}

// timeout itself returns 137 when it had to kill the agent after the limit.
func TestKillAfterTheLimitIsTheLimit(t *testing.T) {
	for limit, want := range map[string]string{"1": "124", "100": "137"} {
		dir := t.TempDir()
		for name, data := range map[string]string{"run.sh": string(runScript), "bin/claude": "#!/bin/bash\n", "bin/timeout": "#!/bin/bash\nsleep 1.1\nexit 137\n", "repo/x": "", "prompt.md": ""} {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		cmd := exec.CommandContext(ctx, "bash", filepath.Join(dir, "run.sh"))
		cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"), "HOME=" + dir, "STILL_DIR=" + dir,
			"KEY_NAME=K", "K=x", "KEY_WAIT=0", "MODEL=m", "MAX_USD=1", "MAX_SECONDS=" + limit}
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatal(err, string(out))
		}
		if status, _ := os.ReadFile(filepath.Join(dir, "status")); strings.TrimSpace(string(status)) != want {
			t.Fatalf("limit %s: want %s, got %s", limit, want, status)
		}
	}
}
