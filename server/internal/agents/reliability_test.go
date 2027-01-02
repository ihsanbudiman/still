package agents_test

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

func TestBlockedOutcomesDoNotTripNormalBreakerAndReviewRuns(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	limit := 5
	saveWorkflow(s, inProgress, inReview, done, 4, func(in *api.ProjectAgentAutoPickupInput) {
		in.FailureLimit = &limit
	})
	prereq := s.issue(s.p, "Prereq")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, prereq.Id, inReview)
	worker := s.delegate(s.owner, prereq, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='done',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, worker.Id)
	var blocked []api.Issue
	for _, title := range []string{"Blocked 1", "Blocked 2", "Blocked 3"} {
		i := s.issue(s.p, title)
		s.move(i, "In progress")
		sess := s.delegate(s.owner, i, s.calvin)
		s.exec(`UPDATE agent_sessions SET state='working',origin='auto',started_at=now(),attempt=1,leases=0 WHERE id=$1`, sess.Id)
		if err := s.service.ReportBlocked(t.Context(), sess.Id, 1, agents.Report{
			Lease: 0, Text: "Blocked: " + prereq.Key + " must be finished first",
		}, "**Blocked on prerequisite**\n\n"+prereq.Key+" must be finished first"); err != nil {
			t.Fatal(err)
		}
		blocked = append(blocked, i)
	}
	if got := s.settings().AutoPickup; got.PausedAt != nil {
		t.Fatalf("three blocked workers paused project under limit 5: %+v", got)
	}
	for _, i := range blocked {
		if got := s.reload(i); got.ColumnId != s.column["To do"] {
			t.Fatalf("blocked issue card = %s, want To do", got.ColumnId)
		}
		s.check(`SELECT outcome='blocked' AND cardinality(blocked_on)=1 FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, i.Id)
	}
	s.state(prereq, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued')`, prereq.Id)
}

func TestBlockedBacklogPauseGatesFreshOnly(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	limit := 2
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) {
		in.FailureLimit = &limit
	})
	prereq := s.issue(s.p, "Prereq")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, prereq.Id, inReview)
	worker := s.delegate(s.owner, prereq, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='done',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, worker.Id)
	for _, title := range []string{"Blocked 1", "Blocked 2"} {
		i := s.issue(s.p, title)
		s.move(i, "In progress")
		sess := s.delegate(s.owner, i, s.calvin)
		s.exec(`UPDATE agent_sessions SET state='working',origin='auto',started_at=now(),attempt=1,leases=0 WHERE id=$1`, sess.Id)
		if err := s.service.ReportBlocked(t.Context(), sess.Id, 1, agents.Report{
			Text: "Blocked: " + prereq.Key + " must be finished first",
		}, "**Blocked on prerequisite**"); err != nil {
			t.Fatal(err)
		}
	}
	got := s.settings().AutoPickup
	if got.PausedAt == nil || got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("blocked backlog did not pause: %+v", got)
	}
	fresh := s.issue(s.p, "Fresh after pause")
	s.state(fresh, api.AutoPickupProjectPaused)
	s.state(prereq, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued')`, prereq.Id)

	// Rework is also allowed under a failure pause.
	rework := s.issue(s.p, "Needs rework")
	s.move(rework, "In progress")
	rs := s.delegate(s.owner, rework, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='review',state='done',origin='auto',review_round=1,cycle=1,review_verdict='changes_requested',started_at=now(),finished_at=now() WHERE id=$1`, rs.Id)
	s.state(rework, api.AutoPickupReady)
}

func TestFailureBreakerPauseAllowsReview(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	limit := 1
	saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
		in.FailureLimit = &limit
	})
	fresh := s.issue(s.p, "Fails")
	s.tick(1)
	s.end(fresh, api.AgentStepError)
	got := s.settings().AutoPickup
	if got.PausedAt == nil || got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("breaker did not pause: %+v", got)
	}
	review := s.issue(s.p, "Review under pause")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='done',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	s.state(review, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued')`, review.Id)
}

func TestPausedReviewerDoesNotHoldSlot(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	reviewer := s.agent("Reviewer", s.p)
	saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
		in.ReviewerAgentId = &reviewer.Id
	})
	review := s.issue(s.p, "Waiting review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	sess := s.delegate(s.owner, review, reviewer)
	s.exec(`UPDATE agent_sessions SET role='review',state='queued',origin='auto',review_round=1,started_at=NULL,finished_at=NULL WHERE id=$1`, sess.Id)
	s.exec(`UPDATE agent_profiles SET paused=true WHERE id=$1`, reviewer.Id)
	fresh := s.issue(s.p, "Fresh can run")
	s.state(fresh, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND state='queued')`, fresh.Id)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1`, review.Id)
}

func TestQueuedFreshWorkersDoNotStarveReviewBudget(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	budget := 600
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) {
		in.DailyBudgetCents = &budget
	})
	review := s.issue(s.p, "Review with budget")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='done',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	for i := range 5 {
		issue := s.issue(s.p, "Retried "+string(rune('A'+i)))
		sess := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET origin='auto',state='queued',role='worker',review_round=0,started_at=NULL,finished_at=NULL,created_at=now()-interval '10 minutes' WHERE id=$1`, sess.Id)
	}
	s.state(review, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued')`, review.Id)
}

func TestMaxConcurrentOneRetriedTicketsCompleteThroughMerge(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	var issues []api.Issue
	for i := range 5 {
		issue := s.issue(s.p, "Retried "+string(rune('A'+i)))
		sess := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET origin='auto',state='queued',role='worker',review_round=0,started_at=NULL,finished_at=NULL,created_at=now()-interval '10 minutes' WHERE id=$1`, sess.Id)
		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inProgress)
		issues = append(issues, issue)
	}
	for _, issue := range issues {
		job, err := s.service.Claim(t.Context())
		if err != nil || job == nil || job.IssueID != issue.Id || job.Role != api.AgentSessionRoleWorker {
			t.Fatalf("worker claim = (%+v, %v), want worker for %s", job, err, issue.Id)
		}
		s.advance(job.SessionID, step(api.AgentStepStart))
		if active, err := s.service.Claim(t.Context()); err != nil || active != nil {
			t.Fatalf("claimed while worker active: %+v %v", active, err)
		}
		s.advance(job.SessionID, step(api.AgentStepResult))
		s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
		reviewJob, err := s.service.Claim(t.Context())
		if err != nil || reviewJob == nil || reviewJob.IssueID != issue.Id || reviewJob.Role != api.AgentSessionRoleReview {
			t.Fatalf("review claim = (%+v, %v), want review for %s", reviewJob, err, issue.Id)
		}
		s.advance(reviewJob.SessionID, step(api.AgentStepStart))
		if err := s.service.CompleteReview(t.Context(), reviewJob.SessionID, reviewJob.Attempt, agents.Report{
			Step: agents.StepResult, Lease: reviewJob.Lease, Text: "Looks good.",
		}, api.AgentReviewApproved, "Looks good."); err != nil {
			t.Fatal(err)
		}
		s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, done)
	}
}

func TestBlockedTicketAutoRestartsWhenPrerequisitesDone(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	prereq := s.issue(s.p, "Prereq")
	s.move(prereq, "In progress")
	blocked := s.issue(s.p, "Blocked")
	s.tick(1)
	sess := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, blocked.Id)
	if err := s.service.ReportBlocked(t.Context(), sess, 1, agents.Report{
		Text: "Blocked: " + prereq.Key + " must be finished first",
	}, "**Blocked on prerequisite**\n\n"+prereq.Key+" must be finished first"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, blocked.Id, s.column["To do"])
	s.check(`SELECT outcome='blocked' AND blocked_on=ARRAY[$2::uuid] FROM agent_sessions WHERE id=$1`, sess, prereq.Id)
	got := s.state(blocked, api.AutoPickupWaitingOnBlockers)
	if len(got.Blockers) != 1 || got.Blockers[0].Key != prereq.Key {
		t.Fatalf("blockers = %+v", got.Blockers)
	}
	s.move(prereq, "Done")
	s.state(blocked, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT count(*)=2 FROM agent_sessions WHERE issue_id=$1 AND NOT cancelled_before_start`, blocked.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_activities a JOIN agent_sessions s ON s.id=a.session_id
		WHERE s.issue_id=$1 AND a.body LIKE '%all blockers resolved%')`, blocked.Id)
}

func TestBlockedUnknownKeyCycleAndCapStaySurfaced(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	seedBlocked := func(issue api.Issue, blockedOn ...string) {
		sess := s.delegate(s.owner, issue, s.calvin)
		arr := "ARRAY[]::uuid[]"
		if len(blockedOn) > 0 {
			arr = "ARRAY[" + strings.Join(blockedOn, ",") + "]::uuid[]"
		}
		s.exec(`UPDATE agent_sessions SET role='worker',state='failed',origin='auto',outcome='blocked',blocked_on=`+arr+`,started_at=now(),finished_at=now() WHERE id=$1`, sess.Id)
	}
	// Unknown key: no blocked_on recorded.
	unknown := s.issue(s.p, "Unknown")
	seedBlocked(unknown)
	s.state(unknown, api.AutoPickupAlreadyAttempted)

	// Mutual cycle: A blocked on B and B blocked on A.
	a := s.issue(s.p, "Cycle A")
	b := s.issue(s.p, "Cycle B")
	seedBlocked(a, "'"+b.Id+"'")
	seedBlocked(b, "'"+a.Id+"'")
	s.state(a, api.AutoPickupAlreadyAttempted)
	s.state(b, api.AutoPickupAlreadyAttempted)

	// Three blocked attempts in one cycle stop automatic restarts even if done.
	prereq := s.issue(s.p, "Done prereq")
	s.move(prereq, "Done")
	capped := s.issue(s.p, "Capped")
	for range 3 {
		seedBlocked(capped, "'"+prereq.Id+"'")
	}
	s.state(capped, api.AutoPickupAlreadyAttempted)
}

func TestUnrelatedMCPCommentDoesNotSuppressBlockedExplanation(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Blocked comment")
	sess := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='working',origin='auto',started_at=now() WHERE id=$1`, sess.Id)
	s.exec(`INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state,created_at)
		VALUES ($1,$2,$3,$4,'mcp','comment.create',$5,$6,'{}'::jsonb,'{}'::jsonb,now()+interval '1 second')`,
		s.ws, s.p.Id, issue.Id, s.member, issue.Key, issue.Title)
	if err := s.service.ReportBlocked(t.Context(), sess.Id, 1, agents.Report{
		Text: "Blocked: missing prerequisite",
	}, "**Blocked on prerequisite**\n\nmissing prerequisite"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT count(*)=1 FROM comments WHERE issue_id=$1`, issue.Id)
}

func TestCompleteReviewMergeFailedPreservesApproval(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	_, inReview, _ := s.reviewSetup()
	limit := 1
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit })
	issue := s.issue(s.p, "Merge fails")
	session := s.reviewSession(issue, inReview)
	if err := s.service.CompleteReviewMergeFailed(t.Context(), session, 1, agents.Report{
		Step: agents.StepResult, Text: "Looks good.",
	}, api.AgentReviewApproved, "Looks good.", "GitHub rejected the merge."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' AND review_verdict='approved' AND outcome='merge_failed' FROM agent_sessions WHERE id=$1`, session)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
	s.check(`SELECT count(*)=1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%could not merge%'`, issue.Id)
	if got := s.settings().AutoPickup; got.PausedAt != nil {
		t.Fatalf("merge_failed fed breaker: %+v", got)
	}
}

func TestMachineDeletedWakesWaitersInLaneOrder(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	mk := func(title string, role string, round int, age string) string {
		issue := s.issue(s.p, title)
		sess := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET state='queued',role=$2,review_round=$3,waiting_since=now(),leased_until=NULL,
			due_at=now()+interval '1 hour',created_at=now()-interval '`+age+`' WHERE id=$1`, sess.Id, role, round)
		return sess.Id
	}
	fresh := mk("Fresh", "worker", 0, "30 minutes")
	rework := mk("Rework", "worker", 1, "20 minutes")
	review := mk("Review", "review", 1, "10 minutes")
	leftoverIssue := s.issue(s.p, "Finished machine")
	leftover := s.delegate(s.owner, leftoverIssue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',machine_id='m-1',finished_at=now() WHERE id=$1`, leftover.Id)
	due := func(id string) bool {
		return s.value(`SELECT (due_at<=now())::text FROM agent_sessions WHERE id=$1`, id) == "true"
	}
	for _, want := range []string{review, rework, fresh} {
		s.exec(`UPDATE agent_sessions SET machine_deleted_at=NULL WHERE id=$1`, leftover.Id)
		if err := s.service.MachineDeleted(t.Context(), agents.Machine{SessionID: leftover.Id, MachineID: "m-1"}); err != nil {
			t.Fatal(err)
		}
		if !due(want) {
			t.Fatalf("waiter %s was not woken", want)
		}
		s.exec(`UPDATE agent_sessions SET waiting_since=NULL WHERE id=$1`, want)
	}
}

func TestRetryReworkPreservesReviewRound(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	issue := s.issue(s.p, "Retry rework")
	base := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',finished_at=now(),role='worker',origin='auto',cycle=2,review_round=2 WHERE id=$1`, base.Id)
	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": base.Id,
	}), 201)
	if retried.Session.Role != api.AgentSessionRoleWorker || retried.Session.ReviewRound != 2 {
		t.Fatalf("retried rework = %+v", retried.Session)
	}
}

func TestHumanMoveCancelsStaleQueuedAutoAndRearms(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Moved queued")
	s.tick(1)
	queued := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, issue.Id)
	current := s.reload(issue)
	res := s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
		ColumnId: done, ExpectedPositionVersion: current.PositionVersion,
	})
	if res.status != 200 {
		t.Fatalf("move = %d %s", res.status, res.body)
	}
	s.check(`SELECT state='stopped' AND cancelled_before_start AND started_at IS NULL FROM agent_sessions WHERE id=$1`, queued)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_activities WHERE session_id=$1 AND body='Cancelled because the issue was moved to another column.')`, queued)

	// Moving into the pickup column re-arms the ticket for a person's explicit intent.
	back := s.reload(issue)
	res = s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
		ColumnId: s.column["To do"], ExpectedPositionVersion: back.PositionVersion,
	})
	if res.status != 200 {
		t.Fatalf("move back = %d %s", res.status, res.body)
	}
	s.check(`SELECT agent_rearmed_at IS NOT NULL FROM issues WHERE id=$1`, issue.Id)
}
