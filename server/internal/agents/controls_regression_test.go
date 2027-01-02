package agents_test

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

func setupWorkflow(t *testing.T) (*pickupSite, string, string, string) {
	t.Helper()
	s := setupPickup(t, agents.RunnerFake)
	inProgress := s.column["In progress"]
	inReview := s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='In review'`, s.p.Id)
	done := s.column["Done"]
	return s, inProgress, inReview, done
}

func saveWorkflow(s *pickupSite, inProgress, inReview, done string, maxConcurrent int, edit func(*api.ProjectAgentAutoPickupInput)) api.ProjectAgentSettings {
	s.t.Helper()
	return s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
		in.ReviewColumnId = &inReview
		in.DoneColumnId = &done
		in.ReviewerAgentId = &s.calvin.Id
		in.MaxConcurrent = maxConcurrent
		if edit != nil {
			edit(in)
		}
	})
}

func seedWorkflowLanes(s *pickupSite, inProgress, inReview string) (fresh, review, rework api.Issue) {
	s.t.Helper()
	fresh = s.issue(s.p, "Fresh lane")
	review = s.issue(s.p, "Review lane")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='worker',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	rework = s.issue(s.p, "Rework lane")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, rework.Id, inProgress)
	r := s.delegate(s.owner, rework, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='review',origin='auto',review_verdict='changes_requested',review_round=1,started_at=now(),finished_at=now() WHERE id=$1`, r.Id)
	return fresh, review, rework
}

func TestWorkspacePauseStopModesAndRevisions(t *testing.T) {
	for _, mode := range []string{"automatic", "none", "all"} {
		t.Run(mode, func(t *testing.T) {
			s := setupPickup(t, agents.RunnerFake)
			autoIssue := s.issue(s.p, "Auto")
			s.save(s.owner, nil)
			s.tick(1)
			autoSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, autoIssue.Id)
			manualIssue := s.issue(s.p, "Manual")
			manual := s.delegate(s.owner, manualIssue, s.calvin)
			before := s.value(`SELECT revision::text FROM projects WHERE id=$1`, s.p.Id)
			stop := api.AgentStopSessions(mode)
			var state api.AdminAgentsPauseState
			if mode == "none" {
				state = decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
					api.SetAdminAgentsPausedInput{Paused: true}), 200)
			} else {
				state = decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
					api.SetAdminAgentsPausedInput{Paused: true, StopSessions: &stop}), 200)
			}
			if !state.Paused {
				t.Fatalf("state = %+v", state)
			}
			if got := s.value(`SELECT revision::text FROM projects WHERE id=$1`, s.p.Id); got <= before {
				t.Fatalf("revision did not advance on pause: %s <= %s", got, before)
			}
			switch mode {
			case "automatic":
				s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, autoSession)
				s.check(`SELECT state='queued' FROM agent_sessions WHERE id=$1`, manual.Id)
			case "none":
				s.check(`SELECT state='queued' FROM agent_sessions WHERE id=$1`, autoSession)
				s.check(`SELECT state='queued' FROM agent_sessions WHERE id=$1`, manual.Id)
			case "all":
				s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, autoSession)
				s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, manual.Id)
			}
			pausedRev := s.value(`SELECT revision::text FROM projects WHERE id=$1`, s.p.Id)
			decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
				api.SetAdminAgentsPausedInput{Paused: false}), 200)
			if got := s.value(`SELECT revision::text FROM projects WHERE id=$1`, s.p.Id); got <= pausedRev {
				t.Fatalf("revision did not advance on resume: %s <= %s", got, pausedRev)
			}
		})
	}
}

func TestPreviewBeforeFirstEnableAndEmptyClears(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Preview me")
	path := "/projects/AP/agents/preview?enabled=true&agentId=" + s.calvin.Id + "&columnId=" + s.column["To do"]
	preview := decode[api.ProjectAgentActivity](s.site, s.get(s.owner, path), 200)
	if !preview.AutoPickup.Enabled || preview.AutoPickup.EnabledBy == nil || preview.AutoPickup.EnabledBy.Id != s.owner {
		t.Fatalf("preview enabledBy = %+v", preview.AutoPickup)
	}
	if len(preview.Issues) != 1 || preview.Issues[0].State != api.AutoPickupReady {
		t.Fatalf("preview issues = %+v", preview.Issues)
	}
	_ = issue

	inProgress, inReview, done := s.column["In progress"], s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='In review'`, s.p.Id), s.column["Done"]
	budget := 500
	epic := s.issue(s.p, "Epic")
	s.exec(`UPDATE issues SET type='epic' WHERE id=$1`, epic.Id)
	scopeKind := api.AutoPickupScopeEpic
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
		in.ReviewColumnId = &inReview
		in.DoneColumnId = &done
		in.ReviewerAgentId = &s.calvin.Id
		in.DailyBudgetCents = &budget
		in.ScopeKind = &scopeKind
		in.ScopeEpicId = &epic.Id
	})
	cleared := decode[api.ProjectAgentActivity](s.site, s.get(s.owner,
		"/projects/AP/agents/preview?agentId=&columnId=&inProgressColumnId=&reviewColumnId=&doneColumnId=&reviewerAgentId=&dailyBudgetCents=&scopeType=&scopeEpicId=&scopeAssigneeId=&scopeLabelId="), 200)
	a := cleared.AutoPickup
	if a.AgentId != nil || a.ColumnId != nil || a.InProgressColumnId != nil || a.ReviewColumnId != nil ||
		a.DoneColumnId != nil || a.ReviewerAgentId != nil || a.DailyBudgetCents != nil ||
		a.ScopeType != nil || a.ScopeEpicId != nil || a.ScopeAssigneeId != nil || a.ScopeLabelId != nil {
		t.Fatalf("preview did not clear fields: %+v", a)
	}
}

func TestWorkflowLanesUnstrandedOnStopAndOff(t *testing.T) {
	for _, mode := range []string{"pause", "workspace", "off"} {
		t.Run(mode, func(t *testing.T) {
			s, inProgress, inReview, done := setupWorkflow(t)
			saveWorkflow(s, inProgress, inReview, done, 3, nil)
			fresh, review, rework := seedWorkflowLanes(s, inProgress, inReview)
			s.tick(3)
			if got := s.value(`SELECT count(*)::text FROM agent_sessions WHERE state='queued' AND origin='auto'`); got != "3" {
				t.Fatalf("queued auto sessions = %s", got)
			}
			s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, fresh.Id, inProgress)
			switch mode {
			case "pause":
				stop := api.StopSessionsAutomatic
				s.pauseProject(true, &stop)
			case "workspace":
				stop := api.StopSessionsAll
				decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
					api.SetAdminAgentsPausedInput{Paused: true, StopSessions: &stop}), 200)
			case "off":
				saveWorkflow(s, inProgress, inReview, done, 3, func(in *api.ProjectAgentAutoPickupInput) { in.Enabled = false })
			}
			s.check(`SELECT count(*)=3 FROM agent_sessions WHERE state='stopped' AND cancelled_before_start AND origin='auto' AND started_at IS NULL`)
			s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, fresh.Id, s.column["To do"])
			s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, review.Id, inReview)
			s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, rework.Id, inProgress)
			switch mode {
			case "pause":
				s.pauseProject(false, nil)
			case "workspace":
				decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
					api.SetAdminAgentsPausedInput{Paused: false}), 200)
			case "off":
				saveWorkflow(s, inProgress, inReview, done, 3, nil)
			}
			s.tick(3)
			s.check(`SELECT count(*)=3 FROM agent_sessions WHERE state='queued' AND origin='auto'`)
			s.check(`SELECT role='worker' AND review_round=0 FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, fresh.Id)
			s.check(`SELECT role='review' FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, review.Id)
			s.check(`SELECT role='worker' AND review_round=1 FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, rework.Id)
		})
	}
}

func TestQueuedAutoRetriedAndSweepCancel(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Retried")
	s.save(s.owner, nil)
	s.tick(1)
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	s.exec(`UPDATE agent_sessions SET started_at=now() WHERE id=$1`, session)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.Enabled = false })
	s.check(`SELECT state='stopped' AND NOT cancelled_before_start FROM agent_sessions WHERE id=$1`, session)
	// Re-enabling does not re-pick a session that had already started.
	s.save(s.owner, nil)
	s.state(issue, api.AutoPickupAlreadyAttempted)

	// SQL trigger disables are cleaned up by the tick sweep.
	sweepIssue := s.issue(s.p, "Sweep")
	s.tick(1)
	sweepSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, sweepIssue.Id)
	s.exec(`UPDATE project_agent_auto_pickup SET enabled=false WHERE project_id=$1`, s.p.Id)
	if n, err := s.service.TickAutoPickup(t.Context()); err != nil || n != 0 {
		t.Fatalf("tick after disable = %d, %v", n, err)
	}
	s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, sweepSession)
}

func TestRetryAutoPickupGates(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Gate")
	s.save(s.owner, nil)
	s.tick(1)
	s.end(issue, api.AgentStepResult)
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, issue.Id)
	retry := func() response {
		return s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
			"agentId": s.calvin.Id, "retryOf": session,
		})
	}
	check := func(status int, code, says string) {
		t.Helper()
		r := retry()
		s.refuse(r, status, code)
		if !strings.Contains(r.body, says) {
			t.Fatalf("body = %s", r.body)
		}
	}
	decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
		api.SetAdminAgentsPausedInput{Paused: true}), 200)
	check(409, "workspace_paused", "Resume them before retrying")
	decode[api.AdminAgentsPauseState](s.site, s.send(s.owner, "PUT", "/admin/agents-paused",
		api.SetAdminAgentsPausedInput{Paused: false}), 200)

	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.Enabled = false })
	check(409, "auto_pickup_off", "Auto-pickup is off in this project")
	s.save(s.owner, nil)

	s.pauseProject(true, nil)
	check(409, "auto_pickup_paused", "Resume auto-pickup before retrying")
	s.pauseProject(false, nil)

	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: true})
	check(409, "issue_held", "Release the hold before retrying")
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: false})

	s.exec(`UPDATE issues SET flagged=true WHERE id=$1`, issue.Id)
	check(409, "issue_flagged", "Unflag it before retrying")
	s.exec(`UPDATE issues SET flagged=false WHERE id=$1`, issue.Id)

	retried := decode[api.IssueDelegation](s.site, retry(), 201)
	if retried.Session.Origin != api.AgentSessionOriginAuto || retried.Session.Cycle != 2 {
		t.Fatalf("retried = %+v", retried.Session)
	}
}

func TestRetryReviewMovesToReviewColumn(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Retry review move")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inProgress)
	base := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='review',origin='auto',review_round=3,started_at=now(),finished_at=now() WHERE id=$1`, base.Id)
	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": base.Id,
	}), 201)
	if retried.Session.Role != api.AgentSessionRoleReview || retried.Session.ReviewRound != 3 {
		t.Fatalf("retried = %+v", retried.Session)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
}

func TestPickUpSecondCandidateAfterFirstFails(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	first, second := s.issue(s.p, "First"), s.issue(s.p, "Second")
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 1 })
	s.exec(`CREATE FUNCTION refuse_one() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken'; END $$`)
	s.exec(`CREATE TRIGGER refuse_one BEFORE INSERT ON agent_sessions FOR EACH ROW WHEN (NEW.issue_id='` + first.Id + `') EXECUTE FUNCTION refuse_one()`)
	n, err := s.service.TickAutoPickup(t.Context())
	if n != 1 || err == nil || s.sessions() != "Second" {
		t.Fatalf("started=%d err=%v sessions=%q", n, err, s.sessions())
	}
	if got := s.value(`SELECT last_error FROM project_agent_auto_pickup WHERE project_id=$1`, s.p.Id); got == "" {
		t.Fatal("last_error was cleared after a failed candidate")
	}
	_ = second
}

func TestEligibleTicketPast200NonMatching(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	for i := range 200 {
		s.issue(s.p, "Blocked "+strings.Repeat("x", i%3))
	}
	s.exec(`UPDATE issues SET flagged=true WHERE project_id=$1`, s.p.Id)
	eligible := s.issue(s.p, "Eligible past 200")
	s.save(s.owner, nil)
	s.tick(1)
	if got := s.sessions(); got != eligible.Title {
		t.Fatalf("sessions = %q, want %q", got, eligible.Title)
	}
}

func TestMemberUnchangedAutoPickupKeepsEnabledBy(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	before := s.value(`SELECT enabled_by::text FROM project_agent_auto_pickup WHERE project_id=$1`, s.p.Id)
	in := s.input(nil)
	in.Instructions = "Member instructions."
	got := decode[api.ProjectAgentSettings](s.site, s.send(s.member, "PUT", "/projects/AP/agents", in), 200)
	if got.Instructions != "Member instructions." || got.AutoPickup.EnabledBy == nil || got.AutoPickup.EnabledBy.Id != s.owner {
		t.Fatalf("member save = %+v", got)
	}
	if after := s.value(`SELECT enabled_by::text FROM project_agent_auto_pickup WHERE project_id=$1`, s.p.Id); after != before {
		t.Fatalf("enabled_by changed from %s to %s", before, after)
	}
}

func TestDeletedScopeTargetCanTurnOff(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	epic := s.issue(s.p, "Epic")
	s.exec(`UPDATE issues SET type='epic' WHERE id=$1`, epic.Id)
	scope := api.AutoPickupScopeEpic
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &scope
		in.ScopeEpicId = &epic.Id
	})
	s.exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`, epic.Id)
	res := s.send(s.owner, "PUT", "/projects/AP/agents", s.input(func(in *api.ProjectAgentAutoPickupInput) {
		in.Enabled = false
		in.ScopeKind = &scope
		in.ScopeEpicId = &epic.Id
	}))
	if res.status != 200 {
		t.Fatalf("turn off after delete = %d %s", res.status, res.body)
	}
	// Enabling with a missing scope is a clear validation error, not 404.
	s.refuse(s.send(s.owner, "PUT", "/projects/AP/agents", s.input(func(in *api.ProjectAgentAutoPickupInput) {
		in.Enabled = true
		in.ScopeKind = &scope
		in.ScopeEpicId = &epic.Id
	})), 400, "invalid_request")
}

func TestWorkFinishedDuringPauseNeedsAttention(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	fresh := s.issue(s.p, "Fresh")
	review := s.issue(s.p, "Review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='worker',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	s.tick(2)
	freshSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, fresh.Id)
	reviewSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, review.Id)
	s.pauseProject(true, nil)
	s.advance(freshSession, step(api.AgentStepStart))
	s.advance(freshSession, step(api.AgentStepResult))
	// Finished work advances its card even while paused.
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, fresh.Id, inReview)
	s.advance(reviewSession, step(api.AgentStepStart))
	if err := s.service.CompleteReview(t.Context(), reviewSession, 1,
		agents.Report{Step: agents.StepResult, Text: "Looks good."}, api.AgentReviewApproved, "Looks good."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, review.Id, done)

	// NeedsAttention still surfaces work that genuinely could not advance
	// because auto-pickup was disabled during the run.
	s.pauseProject(false, nil)
	disabled := s.issue(s.p, "Disabled")
	s.tick(2)
	disabledSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, disabled.Id)
	s.advance(disabledSession, step(api.AgentStepStart))
	s.exec(`UPDATE project_agent_auto_pickup SET enabled=false WHERE project_id=$1`, s.p.Id)
	s.advance(disabledSession, step(api.AgentStepResult))
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, disabled.Id, inProgress)
	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	found := map[string]bool{}
	for _, item := range act.NeedsAttention {
		found[item.Id] = true
	}
	if !found[disabledSession] {
		t.Fatalf("needs attention = %+v, want %s", act.NeedsAttention, disabledSession)
	}
}

func TestHoldCancelsQueuedAutoAndFreesSlot(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Hold me")
	s.tick(1)
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: true})
	s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, session)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, s.column["To do"])
	s.check(`SELECT count(*)=1 FROM agent_activities WHERE session_id=$1 AND body='Cancelled because the issue was put on hold.'`, session)

	// A flagged queued automatic session does not hold a slot.
	flagged := s.issue(s.p, "Flagged")
	s.tick(1)
	flaggedSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, flagged.Id)
	s.exec(`UPDATE issues SET flagged=true WHERE id=$1`, flagged.Id)
	other := s.issue(s.p, "Other")
	s.tick(1)
	s.check(`SELECT state='queued' FROM agent_sessions WHERE issue_id=$1`, other.Id)
	_ = flaggedSession
}

func TestReworkWhenInProgressEqualsPickupColumn(t *testing.T) {
	s, _, inReview, done := setupWorkflow(t)
	// Pickup column and in-progress column are the same.
	todo := s.column["To do"]
	saveWorkflow(s, todo, inReview, done, 1, nil)
	issue := s.issue(s.p, "Rework same column")
	s.tick(1)
	s.end(issue, api.AgentStepResult)
	s.tick(0)
	reviewSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, issue.Id)
	s.advance(reviewSession, step(api.AgentStepStart))
	if err := s.service.CompleteReview(t.Context(), reviewSession, 1,
		agents.Report{Step: agents.StepResult, Text: "Fix it."}, api.AgentReviewChangesRequested, "Fix it."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, todo)
	s.tick(0)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='worker' AND review_round=1 AND state='queued')`, issue.Id)
}

func TestBreakerOffOnResetsFailures(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	limit := 1
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit })
	first := s.issue(s.p, "First")
	s.tick(1)
	s.end(first, api.AgentStepError)
	if got := s.settings().AutoPickup; got.PausedAt == nil || got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("breaker did not trip: %+v", got)
	}
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.Enabled = false })
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.FailureLimit = &limit
		in.Enabled = true
	})
	if got := s.settings().AutoPickup; got.PausedAt != nil || got.LastError != nil {
		t.Fatalf("off/on did not reset breaker: %+v", got)
	}
	second := s.issue(s.p, "Second")
	s.tick(1)
	if got := s.sessions(); got != second.Title {
		t.Fatalf("sessions = %q, want %q", got, second.Title)
	}
}

func TestPauseNeedsSettingsRowAndManualOverridesFailures(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	in := api.SetProjectAgentsPausedInput{Paused: true}
	res := s.send(s.owner, "PUT", "/projects/AP/agents/paused", in)
	s.refuse(res, 400, "invalid_request")
	if !strings.Contains(res.body, "Set up auto-pickup in project settings before pausing it.") {
		t.Fatalf("body = %s", res.body)
	}

	limit := 1
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit })
	issue := s.issue(s.p, "Trip")
	s.tick(1)
	s.end(issue, api.AgentStepError)
	if got := s.settings().AutoPickup; got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("expected failures reason: %+v", got)
	}
	got := s.pauseProject(true, nil)
	if got.AutoPickup.PausedReason == nil || *got.AutoPickup.PausedReason != api.AutoPickupPausedReasonManual {
		t.Fatalf("manual pause did not override failures reason: %+v", got.AutoPickup)
	}
}

func TestAdminSessionsLiveOnlyAndHistoryHidesDeletedIssues(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	live := s.issue(s.p, "Live")
	s.save(s.owner, nil)
	s.tick(1)
	liveSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, live.Id)

	doneIssue := s.issue(s.p, "Done")
	doneSession := s.delegate(s.owner, doneIssue, s.calvin)
	s.advance(doneSession.Id, step(api.AgentStepStart))
	s.advance(doneSession.Id, step(api.AgentStepResult))

	admin := decode[api.AdminAgentSessions](s.site, s.get(s.owner, "/admin/agent-sessions"), 200)
	if len(admin.Items) != 1 || admin.Items[0].Id != liveSession {
		t.Fatalf("admin sessions = %+v", admin.Items)
	}
	deleted := s.issue(s.p, "Deleted")
	deletedSession := s.delegate(s.owner, deleted, s.calvin)
	s.exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`, deleted.Id)
	page := decode[api.AgentSessionPage](s.site, s.get(s.viewer, "/projects/AP/agents/sessions?state=all"), 200)
	for _, item := range page.Items {
		if item.Id == deletedSession.Id {
			t.Fatalf("session of deleted issue leaked: %+v", item)
		}
	}
}

func TestSubtaskUsesParentSprintForActiveSprintScope(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	active := true
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.ActiveSprintOnly = &active })
	sprint := s.value(`INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,started_at,baseline_at)
		VALUES ($1,$2,'Active','active','2025-01-01','2025-01-10','UTC',now(),now()) RETURNING id`, s.ws, s.p.Id)
	parent := s.issue(s.p, "Parent")
	s.exec(`UPDATE issues SET type='story',sprint_id=$2 WHERE id=$1`, parent.Id, sprint)
	child := s.issue(s.p, "Subtask")
	s.exec(`UPDATE issues SET type='subtask',parent_id=$2 WHERE id=$1`, child.Id, parent.Id)
	s.state(child, api.AutoPickupReady)
}

func TestStoppedSessionDoesNotResetFailureStreak(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	limit := 2
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit })
	first := s.issue(s.p, "First")
	s.tick(1)
	s.end(first, api.AgentStepError)
	second := s.issue(s.p, "Second")
	s.tick(1)
	secondSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, second.Id)
	if res := s.send(s.owner, "POST", "/agent-sessions/"+secondSession+"/stop", api.EmptyAction{}); res.status != 200 {
		t.Fatalf("stop = %d %s", res.status, res.body)
	}
	third := s.issue(s.p, "Third")
	s.tick(1)
	s.end(third, api.AgentStepError)
	if got := s.settings().AutoPickup; got.PausedAt == nil || got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("stopped session reset failure streak: %+v", got)
	}
}

func TestDoneIssueAndEpicHideAutoPickupCard(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	epic := s.issue(s.p, "Epic")
	s.exec(`UPDATE issues SET type='epic' WHERE id=$1`, epic.Id)
	if got := s.view(epic); got != nil {
		t.Fatalf("epic card = %+v", got)
	}
	doneIssue := s.issue(s.p, "Done")
	s.exec(`UPDATE issues SET column_id=$2,done_at=now() WHERE id=$1`, doneIssue.Id, s.column["Done"])
	if got := s.view(doneIssue); got != nil {
		t.Fatalf("done card = %+v", got)
	}
}
