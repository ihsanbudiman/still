package agents_test

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

func (s *pickupSite) pauseProject(paused bool, stop *api.AgentStopSessions) api.ProjectAgentSettings {
	s.t.Helper()
	in := api.SetProjectAgentsPausedInput{Paused: paused, StopSessions: stop}
	return decode[api.ProjectAgentSettings](s.site, s.send(s.owner, "PUT", "/projects/AP/agents/paused", in), 200)
}

func TestProjectPauseResumeAndStopSessions(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	first := s.issue(s.p, "First")
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 2 })
	s.tick(1)
	autoSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, first.Id)
	second := s.issue(s.p, "Second")
	manual := s.delegate(s.owner, second, s.calvin)

	stopAuto := api.StopSessionsAutomatic
	got := s.pauseProject(true, &stopAuto)
	if got.AutoPickup.PausedAt == nil || got.AutoPickup.PausedReason == nil || *got.AutoPickup.PausedReason != api.AutoPickupPausedReasonManual {
		t.Fatalf("pause settings = %+v", got.AutoPickup)
	}
	s.check(`SELECT state='stopped' AND cancelled_before_start AND started_at IS NULL FROM agent_sessions WHERE id=$1`, autoSession)
	s.check(`SELECT state='queued' FROM agent_sessions WHERE id=$1`, manual.Id)
	s.check(`SELECT count(*)>=1 FROM audit_log WHERE action='project.agents.paused'`)
	s.check(`SELECT count(*)>=1 FROM audit_log WHERE action='project.agents.stopped'`)
	s.state(first, api.AutoPickupProjectPaused)
	s.tick(0)

	resumed := s.pauseProject(false, nil)
	if resumed.AutoPickup.PausedAt != nil || resumed.AutoPickup.LastError != nil {
		t.Fatalf("resume settings = %+v", resumed.AutoPickup)
	}
	s.check(`SELECT count(*)>=1 FROM audit_log WHERE action='project.agents.resumed'`)
	// The cancelled ticket was not stranded: it is picked again after resume.
	s.state(first, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, first.Id)
	_ = s.reload(second)
}

func TestTurningAutoPickupOffCancelsQueuedOnly(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "One")
	s.save(s.owner, nil)
	s.tick(1)
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	// Also pause manually; turning off should clear pause fields.
	s.exec(`UPDATE project_agent_auto_pickup SET paused_at=now(),paused_reason='manual' WHERE project_id=$1`, s.p.Id)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.Enabled = false })
	s.check(`SELECT state='stopped' AND cancelled_before_start AND finished_at IS NOT NULL AND leased_until IS NULL FROM agent_sessions WHERE id=$1`, session)
	s.check(`SELECT count(*)=1 FROM agent_activities WHERE session_id=$1 AND body='Cancelled because auto-pickup was turned off.'`, session)
	s.check(`SELECT paused_at IS NULL AND paused_reason IS NULL AND NOT enabled FROM project_agent_auto_pickup`)
	// Re-enabling picks the ticket again because the cancelled attempt is ignored.
	s.save(s.owner, nil)
	s.state(issue, api.AutoPickupReady)
	s.tick(1)
}

func TestCircuitBreakerAutoPausesAndResumeResets(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	limit := 2
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit; in.MaxConcurrent = 2 })
	first, second := s.issue(s.p, "First"), s.issue(s.p, "Second")
	s.tick(2)
	s.end(first, api.AgentStepError)
	if got := s.settings().AutoPickup; got.PausedAt != nil {
		t.Fatal("paused before reaching failure limit")
	}
	s.end(second, api.AgentStepError)
	got := s.settings().AutoPickup
	if got.PausedAt == nil || got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures ||
		got.LastError == nil || !strings.Contains(*got.LastError, "tests did not pass") || got.LastErrorAt == nil {
		t.Fatalf("breaker did not pause: %+v", got)
	}
	s.check(`SELECT count(*)>=1 FROM audit_log WHERE action='project.agents.auto_paused'`)
	third := s.issue(s.p, "Third")
	s.state(third, api.AutoPickupProjectPaused)
	s.tick(0)
	resumed := s.pauseProject(false, nil)
	if resumed.AutoPickup.PausedAt != nil || resumed.AutoPickup.LastError != nil || resumed.AutoPickup.LastErrorAt != nil {
		t.Fatalf("resume did not reset breaker: %+v", resumed.AutoPickup)
	}
	s.state(third, api.AutoPickupReady)
}

func TestDailyBudgetReservesActiveSessions(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	budget := 600
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.DailyBudgetCents = &budget
		in.MaxConcurrent = 2
	})
	first, second := s.issue(s.p, "First"), s.issue(s.p, "Second")
	s.tick(1)
	if got := s.sessions(); got != "First" {
		t.Fatalf("sessions = %q, want First (reserved max cost blocks second)", got)
	}
	s.state(second, api.AutoPickupDailyBudgetReached)
	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	if act.TodayCents != 0 || act.ProjectedTodayCents != 500 || !act.DailyBudgetReached {
		t.Fatalf("activity spend = %+v", act)
	}
	// Raising the budget lets the second issue start.
	raised := 2000
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.DailyBudgetCents = &raised
		in.MaxConcurrent = 2
	})
	s.state(second, api.AutoPickupReady)
	s.tick(1)
	if got := s.sessions(); got != "First Second" {
		t.Fatal(got)
	}
	_ = first
}

func TestSessionOriginIsolation(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	inProgress := s.column["In progress"]
	inReview := s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='In review'`, s.p.Id)
	done := s.column["Done"]
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
		in.ReviewColumnId = &inReview
		in.DoneColumnId = &done
		in.ReviewerAgentId = &s.calvin.Id
	})
	manualIssue := s.issue(s.p, "Manual work")
	session := s.delegate(s.owner, manualIssue, s.calvin)
	s.advance(session.Id, step(api.AgentStepStart))
	s.advance(session.Id, step(api.AgentStepResult))
	if got := s.reload(manualIssue); got.ColumnId != s.column["To do"] {
		t.Fatalf("manual session moved issue to %s", got.ColumnId)
	}
	// A comment-origin finished worker session in review without a pull request
	// is not auto-reviewed.
	commentIssue := s.issue(s.p, "Comment work")
	commentSession := s.delegate(s.owner, commentIssue, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='done',origin='comment',finished_at=now() WHERE id=$1`, commentSession.Id)
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, commentIssue.Id, inReview)
	s.tick(0)
	if got := s.view(commentIssue); got == nil || got.State != api.AutoPickupAlreadyAttempted {
		t.Fatalf("comment session state = %+v", got)
	}

	// A finished manual worker session explicitly moved into In review joins the
	// review pipeline once it has an open pull request.
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,branch,pull_url)
		VALUES ($1,$2,0,1,'acme/web','.','main','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','manual-branch','https://github.com/acme/web/pull/1')`,
		s.p.Id, session.Id)
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, manualIssue.Id, inReview)
	s.state(manualIssue, api.AutoPickupReady)
	s.tick(1)
	if role := s.value(`SELECT role FROM agent_sessions WHERE issue_id=$1 AND state='queued' ORDER BY created_at DESC LIMIT 1`, manualIssue.Id); role != "review" {
		t.Fatalf("manual run in review queued role = %q, want review", role)
	}
}

func TestIssueHoldAndFlaggedSkip(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Held")
	s.save(s.owner, nil)
	hold := decode[api.IssueAgentHold](s.site, s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: true}), 200)
	if !hold.Held || hold.HeldAt == nil || hold.HeldBy == nil || hold.IssueId != issue.Id {
		t.Fatalf("hold = %+v", hold)
	}
	s.state(issue, api.AutoPickupOnHold)
	s.tick(0)
	read := s.reload(issue)
	if read.AgentHeld == nil || !*read.AgentHeld {
		t.Fatalf("issue read held = %+v", read.AgentHeld)
	}
	s.check(`SELECT count(*)>=1 FROM audit_log WHERE action='issue.agent_held'`)
	// A queued automatic session is not claimed while held.
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: false})
	s.state(issue, api.AutoPickupReady)
	s.tick(1)
	queued := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	read = s.reload(issue)
	if read.AgentSessionState == nil || *read.AgentSessionState != api.AgentSessionQueued {
		t.Fatalf("issue read session state = %+v", read.AgentSessionState)
	}
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: true})
	s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, queued)
	if job, err := s.service.Claim(t.Context()); err != nil || job != nil {
		t.Fatalf("held queued auto session claimed: %+v %v", job, err)
	}
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: false})
	s.state(issue, api.AutoPickupReady)
	s.tick(1)
	requeued := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, issue.Id)
	if job, err := s.service.Claim(t.Context()); err != nil || job == nil || job.SessionID != requeued {
		t.Fatalf("released auto session not claimed: %+v %v", job, err)
	}
	// Flagged issues are skipped too.
	flagged := s.issue(s.p, "Flagged")
	s.exec(`UPDATE issues SET flagged=true WHERE id=$1`, flagged.Id)
	s.state(flagged, api.AutoPickupFlagged)
	s.tick(0)
	s.exec(`UPDATE issues SET flagged=false WHERE id=$1`, flagged.Id)
	s.state(flagged, api.AutoPickupWaitingForSlot)
}

func TestHoldAndFlaggedSkipReviewAndMayMerge(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	_, inReview, _ := s.reviewSetup()
	s.exec(`UPDATE project_agent_auto_pickup SET merge_on_approve=true WHERE project_id=$1`, s.p.Id)
	issue := s.issue(s.p, "Review held")
	session := s.reviewSession(issue, inReview)
	s.exec(`UPDATE agent_sessions SET origin='auto' WHERE id=$1`, session)
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatalf("claim: %+v %v", job, err)
	}
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: true})
	if ok, reason, err := s.service.MayMerge(t.Context(), job); err != nil || ok || !strings.Contains(reason, "on hold") {
		t.Fatalf("MayMerge held = (%v, %q, %v)", ok, reason, err)
	}
	s.exec(`UPDATE issues SET flagged=true WHERE id=$1`, issue.Id)
	if ok, reason, err := s.service.MayMerge(t.Context(), job); err != nil || ok || !strings.Contains(reason, "on hold") {
		t.Fatalf("MayMerge held+flagged = (%v, %q, %v)", ok, reason, err)
	}
	s.send(s.owner, "PUT", "/issues/"+issue.Id+"/agent-hold", api.IssueAgentHoldInput{Held: false})
	if ok, reason, err := s.service.MayMerge(t.Context(), job); err != nil || ok || !strings.Contains(reason, "deleted or flagged") {
		t.Fatalf("MayMerge flagged = (%v, %q, %v)", ok, reason, err)
	}
	s.exec(`UPDATE issues SET flagged=false WHERE id=$1`, issue.Id)
	if ok, reason, err := s.service.MayMerge(t.Context(), job); err != nil || !ok || reason != "" {
		t.Fatalf("MayMerge released = (%v, %q, %v)", ok, reason, err)
	}
}

func TestScopeFiltersGraceAndDeletedRefs(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	story := s.issue(s.p, "Story")
	s.exec(`UPDATE issues SET type='story' WHERE id=$1`, story.Id)
	task := s.issue(s.p, "Task")
	scopeType := api.AutoPickupInputScopeTypeStory
	scopeKind := api.AutoPickupScopeType
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &scopeKind
		in.ScopeType = &scopeType
	})
	s.state(story, api.AutoPickupReady)
	s.state(task, api.AutoPickupOutOfScope)
	s.tick(1)
	if got := s.sessions(); got != "Story" {
		t.Fatal(got)
	}
	// Grace delay.
	s.exec(`UPDATE agent_sessions SET state='stopped',finished_at=now(),cancelled_before_start=true`)
	s.exec(`UPDATE issues SET updated_at=now() WHERE id=$1`, story.Id)
	delay := 3600
	all := api.AutoPickupScopeAll
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &all
		in.ScopeType = nil
		in.PickupDelaySeconds = &delay
	})
	s.state(story, api.AutoPickupGraceDelay)
	s.tick(0)
	s.exec(`UPDATE issues SET updated_at=now()-interval '2 hours',created_at=now()-interval '2 hours' WHERE id=$1`, story.Id)
	s.exec(`UPDATE issue_history SET created_at=now()-interval '2 hours' WHERE issue_id=$1`, story.Id)
	s.state(story, api.AutoPickupReady)

	// Deleted scope targets never widen to all issues.
	epic := s.issue(s.p, "Epic")
	s.exec(`UPDATE issues SET type='epic' WHERE id=$1`, epic.Id)
	s.exec(`UPDATE issues SET parent_id=$2 WHERE id=$1`, story.Id, epic.Id)
	epicScope := api.AutoPickupScopeEpic
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &epicScope
		in.ScopeEpicId = &epic.Id
		in.PickupDelaySeconds = nil
	})
	s.state(story, api.AutoPickupReady)
	s.exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`, epic.Id)
	s.state(story, api.AutoPickupOutOfScope)
	s.tick(0)

	// Label and assignee scope and active sprint.
	label := s.value(`INSERT INTO labels(workspace_id,project_id,name,color,created_by) VALUES ($1,$2,'bug','#ff0000',$3) RETURNING id`, s.ws, s.p.Id, s.owner)
	s.exec(`INSERT INTO issue_labels(project_id,issue_id,label_id) VALUES ($1,$2,$3)`, s.p.Id, story.Id, label)
	labelScope := api.AutoPickupScopeLabel
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &labelScope
		in.ScopeEpicId = nil
		in.ScopeLabelId = &label
	})
	s.state(story, api.AutoPickupReady)
	s.state(task, api.AutoPickupOutOfScope)
	assigneeScope := api.AutoPickupScopeAssignee
	s.exec(`UPDATE issues SET assignee_id=$2 WHERE id=$1`, story.Id, s.member)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &assigneeScope
		in.ScopeLabelId = nil
		in.ScopeAssigneeId = &s.member
	})
	s.state(story, api.AutoPickupReady)
	s.state(task, api.AutoPickupOutOfScope)
	sprint := s.value(`INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,started_at,baseline_at)
		VALUES ($1,$2,'Active','active','2025-01-01','2025-01-10','UTC',now(),now()) RETURNING id`, s.ws, s.p.Id)
	s.exec(`UPDATE issues SET sprint_id=$2 WHERE id=$1`, story.Id, sprint)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.ScopeKind = &all
		in.ScopeAssigneeId = nil
		active := true
		in.ActiveSprintOnly = &active
	})
	s.state(story, api.AutoPickupReady)
	s.state(task, api.AutoPickupOutOfScope)
}

func TestRetryOfInheritsAndIncrementsCycle(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Retry me")
	first := s.delegate(s.owner, issue, s.calvin)
	s.advance(first.Id, step(api.AgentStepStart))
	s.advance(first.Id, step(api.AgentStepResult))
	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": first.Id,
	}), 201)
	if retried.Session.Role != api.AgentSessionRoleWorker || retried.Session.Origin != api.AgentSessionOriginManual ||
		retried.Session.Cycle != 2 || retried.Session.ReviewRound != 0 {
		t.Fatalf("retried session = %+v", retried.Session)
	}
	if got := s.detail(retried.Session.Id).Activities[0].Text; got != "Retried with Calvin." {
		t.Fatalf("activity = %q", got)
	}
	// Retrying an unfinished session is refused.
	s.refuse(s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": retried.Session.Id,
	}), 400, "invalid_request")
}

func TestRetryReviewResetsReviewRound(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	issue := s.issue(s.p, "Retry review")
	base := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',finished_at=now(),role='review',origin='auto',cycle=1,review_round=2 WHERE id=$1`, base.Id)
	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": base.Id,
	}), 201)
	if retried.Session.Role != api.AgentSessionRoleReview || retried.Session.Origin != api.AgentSessionOriginAuto ||
		retried.Session.Cycle != 1 || retried.Session.ReviewRound != 2 {
		t.Fatalf("retried review = %+v", retried.Session)
	}
	if got := s.detail(retried.Session.Id).Activities[0].Text; got != "Retried review with Calvin." {
		t.Fatalf("activity = %q", got)
	}
}

func TestFairWorkspaceSlotSharing(t *testing.T) {
	s := setupRunner(t, agents.RunnerFake)
	a := s.project("AA", api.Workspace)
	b := s.project("BB", api.Workspace)
	calvin := s.agent("Calvin", a, b)
	a1, a2, aq := s.issue(a, "A1"), s.issue(a, "A2"), s.issue(a, "AQ")
	bq := s.issue(b, "BQ")
	busy1, busy2 := s.delegate(s.owner, a1, calvin), s.delegate(s.owner, a2, calvin)
	s.delegate(s.owner, aq, calvin)
	bSession := s.delegate(s.owner, bq, calvin)
	// Two busy sessions count against project A without being claimable now.
	s.exec(`UPDATE agent_sessions SET state='working',started_at=now(),due_at=now()+interval '1 hour' WHERE id=ANY($1::uuid[])`, []string{busy1.Id, busy2.Id})
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != bSession.Id {
		t.Fatalf("Claim = %+v err=%v, want project B session %s", job, err, bSession.Id)
	}
}

func TestWorkspacePauseAndAdminSessionsHidePrivateProjects(t *testing.T) {
	s := setup(t)
	other := s.person("other", "admin")
	priv := s.project("SECRET", api.Private)
	agent := s.agent("Calvin", priv)
	issue := s.issue(priv, "Hidden")
	session := s.delegate(s.owner, issue, agent)

	res := s.get(other, "/admin/agent-sessions")
	if res.status != 200 || strings.Contains(res.body, "SECRET") || strings.Contains(res.body, "Hidden") {
		t.Fatalf("private project leaked: %d %.300s", res.status, res.body)
	}
	got := decode[api.AdminAgentSessions](s, s.get(other, "/admin/agent-sessions"), 200)
	if got.RestrictedSessions < 1 {
		t.Fatalf("restricted sessions not counted: %+v", got)
	}
	owned := decode[api.AdminAgentSessions](s, s.get(s.owner, "/admin/agent-sessions"), 200)
	if len(owned.Items) != 1 || owned.Items[0].ProjectKey != "SECRET" {
		t.Fatalf("owner sessions = %+v", owned.Items)
	}
	// Workspace emergency stop pauses starts and stops queued sessions.
	s.exec(`UPDATE agent_sessions SET state='queued',finished_at=NULL,started_at=NULL WHERE id=$1`, session.Id)
	stop := api.StopSessionsAll
	paused := decode[api.AdminAgentsPauseState](s, s.send(s.owner, "PUT", "/admin/agents-paused", api.SetAdminAgentsPausedInput{Paused: true, StopSessions: &stop}), 200)
	if !paused.Paused || paused.Stopped != 1 || paused.PausedAt == nil || paused.PausedBy == nil {
		t.Fatalf("workspace pause = %+v", paused)
	}
	s.check(`SELECT starts_paused_at IS NOT NULL FROM agent_settings WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, session.Id)
	if job, err := s.service.Claim(t.Context()); err != nil || job != nil {
		t.Fatalf("claimed while workspace paused: %+v %v", job, err)
	}
	resumed := decode[api.AdminAgentsPauseState](s, s.send(s.owner, "PUT", "/admin/agents-paused", api.SetAdminAgentsPausedInput{Paused: false}), 200)
	if resumed.Paused {
		t.Fatalf("workspace resume = %+v", resumed)
	}
	s.check(`SELECT starts_paused_at IS NULL AND starts_paused_by IS NULL FROM agent_settings WHERE workspace_id=$1`, s.ws)
}

func TestActivitySessionsPreviewAndFakeTick(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "One")
	s.save(s.owner, nil)
	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	if !act.AutoPickup.Enabled || len(act.Issues) != 1 || act.Issues[0].State != api.AutoPickupReady || act.WorkspacePaused {
		t.Fatalf("activity = %+v", act)
	}
	preview := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/preview?scopeKind=type&scopeType=bug"), 200)
	if len(preview.Issues) != 1 || preview.Issues[0].State != api.AutoPickupOutOfScope {
		t.Fatalf("preview = %+v", preview.Issues)
	}
	if got := s.settings().AutoPickup; got.ScopeKind != api.AutoPickupScopeAll {
		t.Fatal("preview changed saved settings")
	}
	tick := decode[api.AutoPickupTickResult](s.site, s.send(s.owner, "POST", "/projects/AP/agents/tick", api.EmptyAction{}), 200)
	if tick.Started != 1 {
		t.Fatalf("tick started = %d", tick.Started)
	}
	page := decode[api.AgentSessionPage](s.site, s.get(s.viewer, "/projects/AP/agents/sessions?state=all&limit=1"), 200)
	if len(page.Items) != 1 || page.Items[0].Origin != api.AgentSessionOriginAuto || page.Items[0].Cycle != 1 {
		t.Fatalf("session page = %+v", page)
	}
	session := page.Items[0].Id
	s.refuse(s.get(s.viewer, "/projects/AP/agents/sessions?before=not-a-uuid"), 400, "invalid_request")
	s.refuse(s.get(s.viewer, "/projects/AP/agents/sessions?state=bogus"), 400, "invalid_request")
	older := decode[api.AgentSessionPage](s.site, s.get(s.viewer, "/projects/AP/agents/sessions?before="+session), 200)
	if len(older.Items) != 0 {
		t.Fatalf("older page = %+v", older)
	}
	_ = issue
	// Fake tick exists only with the fake runner.
	for _, runner := range []agents.Runner{agents.RunnerAuto, agents.RunnerOff} {
		other := setupPickup(t, runner)
		other.issue(other.p, "Two")
		other.save(other.owner, nil)
		other.refuse(other.send(other.owner, "POST", "/projects/AP/agents/tick", api.EmptyAction{}), 404, "not_found")
	}
}

func TestProjectPauseStopIsolatedAndSingleStopDoesNotRepick(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	otherProj := s.project("OTHER", api.Workspace)
	otherAgent := s.agent("OtherBot", otherProj)
	otherIssue := s.issue(otherProj, "Other project work")
	otherSess := s.delegate(s.owner, otherIssue, otherAgent)

	issue := s.issue(s.p, "Auto ticket")
	s.save(s.owner, nil)
	if n, err := s.service.TickAutoPickup(t.Context()); err != nil || n != 1 {
		t.Fatalf("TickAutoPickup = %d, %v", n, err)
	}
	// Stopping a single queued auto-picked session must NOT cause immediate re-pickup.
	autoDel := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if autoDel.Session == nil {
		t.Fatal("expected auto-picked session")
	}
	if res := s.send(s.owner, "POST", "/agent-sessions/"+autoDel.Session.Id+"/stop", api.EmptyAction{}); res.status != 200 {
		t.Fatalf("stop single session = %d %s", res.status, res.body)
	}
	if n, err := s.service.TickAutoPickup(t.Context()); err != nil || n != 0 {
		t.Fatalf("stopped single ticket was re-picked: %d, %v", n, err)
	}

	// Project emergency stop must not stop sessions in other projects.
	s.issue(s.p, "Second ticket")
	if n, err := s.service.TickAutoPickup(t.Context()); err != nil || n != 1 {
		t.Fatalf("TickAutoPickup(2) = %d, %v", n, err)
	}
	stop := api.StopSessionsAll
	res := s.send(s.owner, "PUT", "/projects/AP/agents/paused", api.SetProjectAgentsPausedInput{Paused: true, StopSessions: &stop})
	if res.status != 200 {
		t.Fatalf("pause project = %d %s", res.status, res.body)
	}
	s.check(`SELECT state='queued' FROM agent_sessions WHERE id=$1`, otherSess.Id)
}

func TestAutoWorkerRetryReachesReviewAfterStopOrDragBack(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	inProgress := s.column["In progress"]
	inReview := s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='In review'`, s.p.Id)
	done := s.column["Done"]
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
		in.ReviewColumnId = &inReview
		in.DoneColumnId = &done
	})
	issue := s.issue(s.p, "Retryable ticket")
	s.tick(1)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)

	// Fail the initial auto worker session.
	del := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if err := s.service.Report(t.Context(), del.Session.Id, 1, agents.Report{Step: agents.StepError, Text: "boom"}); err != nil {
		t.Fatalf("Report error: %v", err)
	}

	// Retry queues a new automatic worker session; stopping automatic work before
	// it starts must leave the card in In progress (not move a retry back to To do).
	retry1 := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation",
		map[string]any{"agentId": s.calvin.Id, "retryOf": del.Session.Id}), 201)
	stopAuto := api.StopSessionsAutomatic
	if res := s.send(s.owner, "PUT", "/projects/AP/agents/paused", api.SetProjectAgentsPausedInput{Paused: true, StopSessions: &stopAuto}); res.status != 200 {
		t.Fatalf("pause+stop = %d %s", res.status, res.body)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)
	if res := s.send(s.owner, "PUT", "/projects/AP/agents/paused", api.SetProjectAgentsPausedInput{Paused: false}); res.status != 200 {
		t.Fatalf("resume = %d %s", res.status, res.body)
	}

	// Even if a person drags the failed card back to To do before retrying,
	// retrying moves it into In progress so finishing advances it to In review.
	s.move(issue, "To do")
	retry2 := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation",
		map[string]any{"agentId": s.calvin.Id, "retryOf": del.Session.Id}), 201)
	_ = retry1
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)
	if err := s.service.Report(t.Context(), retry2.Session.Id, 1, agents.Report{Step: agents.StepStart, Text: "started"}); err != nil {
		t.Fatalf("Report start: %v", err)
	}
	if err := s.service.Report(t.Context(), retry2.Session.Id, 1, agents.Report{Step: agents.StepResult, Text: "done"}); err != nil {
		t.Fatalf("Report result: %v", err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
}

func TestRemoveAgentDoesNotStrandQueuedAutoTicket(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	inProgress := s.column["In progress"]
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
	})
	issue := s.issue(s.p, "Queued before agent removal")
	s.tick(1)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)

	// Remove the agent while the automatic session is still queued.
	decode[api.BatchResult](s.site, s.send(s.owner, "DELETE", "/admin/agents/"+s.calvin.Id, api.ExpectedVersion{ExpectedVersion: s.calvin.Version}), 200)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, s.column["To do"])

	// Configure a replacement agent and confirm auto-pickup takes the ticket.
	replacement := s.agent("Hobbes", s.p)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.AgentId = &replacement.Id
		in.InProgressColumnId = &inProgress
	})
	s.tick(1)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)
	del := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if del.Session == nil || del.Session.Agent.Id != replacement.Id || del.Session.State != api.AgentSessionQueued {
		t.Fatalf("replacement pickup session = %+v", del.Session)
	}
}

func TestClaimLoadsSiblingProjectIssuesAndReportBlockedDeduplicatesMCPComment(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	doneCol := s.column["Done"]
	first := s.issue(s.p, "Set up schema")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, first.Id, doneCol)
	second := s.issue(s.p, "Create product API")
	third := s.issue(s.p, "Search products by barcode")
	// Add an epic and a deleted issue to verify both are excluded.
	s.exec(`INSERT INTO issues(workspace_id,project_id,number,type,title,column_id,reporter_id,rank) VALUES ($1,$2,99,'epic','POS Epic',$3,$4,99)`,
		s.ws, s.p.Id, s.column["To do"], s.owner)
	s.exec(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,deleted_at) VALUES ($1,$2,100,'Deleted ticket',$3,$4,100,now())`,
		s.ws, s.p.Id, s.column["To do"], s.owner)

	// Delegate third without any formal blockers.
	session := s.delegate(s.owner, third, s.calvin)
	job, err := s.service.Claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if job == nil || job.SessionID != session.Id {
		t.Fatalf("claimed job = %+v, want %s", job, session.Id)
	}
	if len(job.ProjectIssues) != 2 {
		t.Fatalf("ProjectIssues = %+v, want 2 siblings", job.ProjectIssues)
	}
	if job.ProjectIssues[0].Key != "AP-1" || job.ProjectIssues[0].Column != "Done" || job.ProjectIssues[1].Key != "AP-2" || job.ProjectIssues[1].Column != "To do" {
		t.Fatalf("unexpected ProjectIssues order/fields: %+v", job.ProjectIssues)
	}
	if err := s.service.Report(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepStart, Lease: job.Lease, MachineID: "m-1", Text: "Started.",
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate an agent MCP token and a comment already posted during the session;
	// ReportBlocked must not duplicate it.
	s.exec(`INSERT INTO agent_session_tokens(workspace_id,project_id,issue_id,session_id,user_id,hash,expires_at)
		VALUES ($1,$2,$3,$4,$5,decode(repeat('00',32),'hex'),now()+interval '1 hour')`,
		s.ws, s.p.Id, third.Id, job.SessionID, s.owner)
	s.exec(`INSERT INTO comments(workspace_id,project_id,issue_id,author_id,body)
		VALUES ($1,$2,$3,$4,'{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Blocked on AP-2"}]}]}'::jsonb)`,
		s.ws, s.p.Id, third.Id, s.owner)
	s.exec(`INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state,created_at)
		VALUES ($1,$2,$3,$4,'mcp','comment.create','AP-3','Search products by barcode','{}'::jsonb,'{}'::jsonb,now()+interval '1 second')`,
		s.ws, s.p.Id, third.Id, s.owner)
	if err := s.service.ReportBlocked(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Lease: job.Lease, Text: "Blocked: AP-2 must be finished first",
	}, "**Blocked on prerequisite**\n\nAP-2 must be finished first"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT count(*)=1 FROM comments WHERE issue_id=$1`, third.Id)

	// On a fresh run without an MCP comment, ReportBlocked posts one comment authored by the agent.
	session2 := s.delegate(s.owner, second, s.calvin)
	job2, err := s.service.Claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if job2 == nil || job2.SessionID != session2.Id {
		t.Fatalf("claimed job2 = %+v, want %s", job2, session2.Id)
	}
	if err := s.service.Report(t.Context(), job2.SessionID, job2.Attempt, agents.Report{
		Step: agents.StepStart, Lease: job2.Lease, MachineID: "m-2", Text: "Started.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.service.ReportBlocked(t.Context(), job2.SessionID, job2.Attempt, agents.Report{
		Lease: job2.Lease, Text: "Blocked: AP-1 is missing schema",
	}, "**Blocked on prerequisite**\n\nAP-1 is missing schema"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' FROM agent_sessions WHERE id=$1`, job2.SessionID)
	s.check(`SELECT count(*)=1 FROM comments WHERE issue_id=$1 AND author_id=$2`, second.Id, s.calvin.Id)
}

func TestReviewAndReworkPreemptQueuedFreshWorkers(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)

	reviewed := s.issue(s.p, "Needs review first")
	next1 := s.issue(s.p, "Queued worker 1")
	next2 := s.issue(s.p, "Queued worker 2")

	// Start and finish the first ticket's auto worker so it moves to In review,
	// while next1 and next2 are already queued automatic workers (e.g. via Retry).
	s.tick(1)
	firstWorker := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='worker'`, reviewed.Id)
	for _, issue := range []api.Issue{next1, next2} {
		sess := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET origin='auto',created_at=now()-interval '5 minutes' WHERE id=$1`, sess.Id)
	}
	s.advance(firstWorker, step(api.AgentStepStart))
	s.advance(firstWorker, step(api.AgentStepResult))
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, reviewed.Id, inReview)

	// Even though next1 and next2 are queued fresh workers, completion queues
	// reviewed's review directly; the tick has nothing left to start.
	reviewSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, reviewed.Id)
	if started, err := s.service.TickAutoPickup(t.Context()); err != nil || started != 0 {
		t.Fatalf("TickAutoPickup = (%d, %v), want (0, nil)", started, err)
	}

	// Claim must pick the review ahead of the older queued fresh workers,
	// and respect max_concurrent=1 so next1 is not claimed alongside it.
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != reviewSession {
		t.Fatalf("first Claim = (%+v, %v), want review session %s", job, err, reviewSession)
	}
	if second, err := s.service.Claim(t.Context()); err != nil || second != nil {
		t.Fatalf("second Claim while review active = (%+v, %v), want nil (max_concurrent=1)", second, err)
	}

	// Reviewer requests changes -> moves back to In progress -> rework must ALSO
	// preempt the queued fresh workers!
	if err := s.service.Report(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepStart, Lease: job.Lease, MachineID: "m-rev-1", Text: "Started review.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.service.CompleteReview(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepResult, Lease: job.Lease, Text: "Please fix edge case.",
	}, api.AgentReviewChangesRequested, "Please fix edge case."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, reviewed.Id, inProgress)

	reworkSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='worker' AND review_round=1 AND state='queued'`, reviewed.Id)
	if started, err := s.service.TickAutoPickup(t.Context()); err != nil || started != 0 {
		t.Fatalf("TickAutoPickup for rework = (%d, %v), want (0, nil)", started, err)
	}
	job, err = s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != reworkSession {
		t.Fatalf("Claim for rework = (%+v, %v), want rework session %s", job, err, reworkSession)
	}
	if err := s.service.Report(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepStart, Lease: job.Lease, MachineID: "m-rework-1", Text: "Started rework.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.service.Report(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepResult, Lease: job.Lease, Text: "Fixed edge case.",
	}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, reviewed.Id, inReview)

	// Round 2 review is also queued directly; approving -> Done -> only NOW does Claim pick next1.
	review2 := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, reviewed.Id)
	if started, err := s.service.TickAutoPickup(t.Context()); err != nil || started != 0 {
		t.Fatalf("TickAutoPickup round 2 = (%d, %v), want (0, nil)", started, err)
	}
	job, err = s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != review2 {
		t.Fatalf("Claim round 2 = (%+v, %v), want review2 %s", job, err, review2)
	}
	if err := s.service.Report(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepStart, Lease: job.Lease, MachineID: "m-rev-2", Text: "Started review 2.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.service.CompleteReview(t.Context(), job.SessionID, job.Attempt, agents.Report{
		Step: agents.StepResult, Lease: job.Lease, Text: "Approved.",
	}, api.AgentReviewApproved, "Approved."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, reviewed.Id, done)

	job, err = s.service.Claim(t.Context())
	if err != nil || job == nil || job.IssueID != next1.Id {
		t.Fatalf("Claim after review approved = (%+v, %v), want next1 %s", job, err, next1.Id)
	}
	if another, err := s.service.Claim(t.Context()); err != nil || another != nil {
		t.Fatalf("Claim while next1 active = (%+v, %v), want nil", another, err)
	}
}
