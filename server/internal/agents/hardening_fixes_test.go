package agents_test

import (
	"context"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/change"
	"still/internal/issues"
)

func TestDirectReviewHandoffUsesEnabledByPerson(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	issue := s.issue(s.p, "Direct handoff")
	s.tick(1)
	s.end(issue, api.AgentStepResult)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1 AND role='review'`, issue.Id)
	s.check(`SELECT delegated_by=$2 FROM agent_sessions WHERE issue_id=$1 AND role='review'`, issue.Id, s.owner)
	s.check(`SELECT delegated_by<>$2 FROM agent_sessions WHERE issue_id=$1 AND role='review'`, issue.Id, s.calvin.Id)
}

func TestManualPauseAfterFailurePauseStopsPaidWork(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	limit := 1
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) { in.FailureLimit = &limit })
	failing := s.issue(s.p, "Fails")
	s.tick(1)
	s.end(failing, api.AgentStepError)
	if got := s.settings().AutoPickup; got.PausedReason == nil || *got.PausedReason != api.AutoPickupPausedReasonFailures {
		t.Fatalf("breaker did not trip: %+v", got)
	}

	review := s.issue(s.p, "Review waiting")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	rework := s.issue(s.p, "Rework waiting")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, rework.Id, inProgress)
	r := s.delegate(s.owner, rework, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='review',origin='auto',state='done',review_verdict='changes_requested',review_round=1,cycle=1,started_at=now(),finished_at=now() WHERE id=$1`, r.Id)

	stop := api.StopSessionsAutomatic
	s.pauseProject(true, &stop)
	s.check(`SELECT paused_reason='manual' AND paused_by=$2 FROM project_agent_auto_pickup WHERE project_id=$1`, s.p.Id, s.owner)
	if n, err := s.service.TickAutoPickup(t.Context()); err != nil || n != 0 {
		t.Fatalf("tick after manual pause = %d, %v; want 0", n, err)
	}
	if job, err := s.service.Claim(t.Context()); err != nil || job != nil {
		t.Fatalf("claim after manual pause = %+v, %v; want nil", job, err)
	}
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1`, review.Id)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1`, rework.Id)
}

func TestOutOfScopeReviewIgnoresActiveSprintOnly(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	active := true
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) { in.ActiveSprintOnly = &active })
	sprint1 := s.value(`INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,started_at,baseline_at)
		VALUES ($1,$2,'Sprint 1','active','2025-01-01','2025-01-10','UTC',now(),now()) RETURNING id`, s.ws, s.p.Id)
	review := s.issue(s.p, "Sprint 1 review")
	s.exec(`UPDATE issues SET sprint_id=$2,column_id=$3 WHERE id=$1`, review.Id, sprint1, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	s.exec(`UPDATE sprints SET state='completed',completed_at=now() WHERE id=$1`, sprint1)
	sprint2 := s.value(`INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,started_at,baseline_at)
		VALUES ($1,$2,'Sprint 2','active','2025-02-01','2025-02-10','UTC',now(),now()) RETURNING id`, s.ws, s.p.Id)
	fresh := s.issue(s.p, "Sprint 2 fresh")
	s.exec(`UPDATE issues SET sprint_id=$2 WHERE id=$1`, fresh.Id, sprint2)

	s.state(review, api.AutoPickupReady)
	s.state(fresh, api.AutoPickupReady)
	s.tick(2)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued')`, review.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='worker' AND review_round=0 AND state='queued')`, fresh.Id)
}

func TestReArmedFreshRunStartsNewCycle(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	rounds := 1
	saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) { in.MaxReviewRounds = &rounds })
	issue := s.issue(s.p, "Exhausted cycle")
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='worker' AND cycle=1 AND state='queued')`, issue.Id)
	s.end(issue, api.AgentStepResult)
	review := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, issue.Id)
	s.advance(review, step(api.AgentStepStart))
	if err := s.service.CompleteReview(t.Context(), review, 1, agents.Report{Step: agents.StepResult, Text: "Fix it."},
		api.AgentReviewChangesRequested, "Fix it."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)
	current := s.reload(issue)
	res := s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
		ColumnId: s.column["To do"], ExpectedPositionVersion: current.PositionVersion,
	})
	if res.status != 200 {
		t.Fatalf("move back = %d %s", res.status, res.body)
	}
	s.check(`SELECT agent_rearmed_at IS NOT NULL FROM issues WHERE id=$1`, issue.Id)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='worker' AND review_round=0 AND cycle=2 AND state='queued')`, issue.Id)
	s.end(issue, api.AgentStepResult)
	review2 := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND cycle=2 AND state='queued'`, issue.Id)
	s.advance(review2, step(api.AgentStepStart))
	if err := s.service.CompleteReview(t.Context(), review2, 1, agents.Report{Step: agents.StepResult, Text: "Looks good."},
		api.AgentReviewApproved, "Looks good."); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, done)
}

func TestRearmedReviewCardStartsNewCycleAndOffersStartReview(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Review again")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inProgress)
	worker := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',review_round=0,cycle=1,created_at=now()-interval '1 minute',started_at=now()-interval '1 minute',finished_at=now()-interval '50 seconds' WHERE id=$1`, worker.Id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,'acme/widget','widget','main',$4,'','feature',$3)`,
		s.p.Id, worker.Id, "https://github.com/acme/widget/pull/1", strings.Repeat("ab", 20))
	review := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='review',origin='auto',state='done',review_verdict='changes_requested',review_round=1,cycle=1,created_at=now()-interval '30 seconds',started_at=now()-interval '30 seconds',finished_at=now()-interval '10 seconds' WHERE id=$1`, review.Id)
	current := s.reload(issue)
	res := s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
		ColumnId: inReview, ExpectedPositionVersion: current.PositionVersion,
	})
	if res.status != 200 {
		t.Fatalf("move to review = %d %s", res.status, res.body)
	}
	del := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if del.NextAction == nil || del.NextAction.Kind != api.AgentActionStartReview || del.NextAction.Label != "Start review" {
		t.Fatalf("next action = %+v, want Start review", del.NextAction)
	}
	s.state(issue, api.AutoPickupReady)
	s.tick(1)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE issue_id=$1 AND role='review' AND cycle=2 AND review_round=1 AND state='queued')`, issue.Id)
}

func TestStartReviewOnManualWorkerUsesAutoOrigin(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Manual start review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inReview)
	worker := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='manual',state='done',started_at=now(),finished_at=now() WHERE id=$1`, worker.Id)
	out := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": worker.Id,
	}), 201)
	if out.Session == nil || out.Session.Role != api.AgentSessionRoleReview || out.Session.Origin != api.AgentSessionOriginAuto {
		t.Fatalf("started review = %+v, want auto review", out.Session)
	}
}

func TestUnavailableReviewerDoesNotJamFreshAndNeedsAttention(t *testing.T) {
	cases := []struct {
		name string
		brk  func(s *pickupSite, reviewer string)
	}{
		{"project_access", func(s *pickupSite, reviewer string) {
			s.exec(`DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, s.p.Id, reviewer)
		}},
		{"provider", func(s *pickupSite, reviewer string) {
			s.exec(`UPDATE agent_profiles SET provider='gone' WHERE id=$1`, reviewer)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, inProgress, inReview, done := setupWorkflow(t)
			reviewer := s.agent("Reviewer", s.p)
			saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
				in.ReviewerAgentId = &reviewer.Id
			})
			review := s.issue(s.p, "Waiting review")
			s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
			w := s.delegate(s.owner, review, s.calvin)
			s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
			fresh := s.issue(s.p, "Fresh work")
			tc.brk(s, reviewer.Id)
			s.state(fresh, api.AutoPickupReady)
			s.tick(1)
			freshSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, fresh.Id)
			job, err := s.service.Claim(t.Context())
			if err != nil || job == nil || job.SessionID != freshSession {
				t.Fatalf("fresh claim = %+v, %v; want %s", job, err, freshSession)
			}
			act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
			found := false
			for _, item := range act.NeedsAttention {
				if item.Id == w.Id {
					found = true
				}
			}
			if !found {
				t.Fatalf("NeedsAttention missing waiting review worker %s: %+v", w.Id, act.NeedsAttention)
			}
		})
	}
}

func TestGitHubMoveDoesNotRearmTicket(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	issue := s.issue(s.p, "GitHub move")
	err := change.RunSystem(change.WithOrigin(t.Context(), change.GitHub), s.db, s.ws, s.owner, s.p.Id,
		func(ctx context.Context, tx *change.Tx) (bool, error) {
			if err := issues.MoveByAutomation(ctx, tx, issue.Id, s.column["In progress"]); err != nil {
				return false, err
			}
			return true, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT agent_rearmed_at IS NULL FROM issues WHERE id=$1`, issue.Id)
	current := s.reload(issue)
	res := s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
		ColumnId: s.column["To do"], ExpectedPositionVersion: current.PositionVersion,
	})
	if res.status != 200 {
		t.Fatalf("human move = %d %s", res.status, res.body)
	}
	s.check(`SELECT agent_rearmed_at IS NOT NULL FROM issues WHERE id=$1`, issue.Id)
}

func TestQueuedSessionSlotRecoveryR1(t *testing.T) {
	t.Run("R1a github move to Done cancels queued review and frees slot", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		saveWorkflow(s, inProgress, inReview, done, 1, nil)
		reviewed := s.issue(s.p, "Merged on GitHub")
		fresh := s.issue(s.p, "Next fresh")
		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, reviewed.Id, inReview)
		w := s.delegate(s.owner, reviewed, s.calvin)
		s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
		s.tick(1)
		queuedRev := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, reviewed.Id)

		// GitHub pull_merged rule moves reviewed card to Done.
		err := change.RunSystem(change.WithOrigin(t.Context(), change.GitHub), s.db, s.ws, s.owner, s.p.Id,
			func(ctx context.Context, tx *change.Tx) (bool, error) {
				return true, issues.MoveByAutomation(ctx, tx, reviewed.Id, done)
			})
		if err != nil {
			t.Fatal(err)
		}
		s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE id=$1`, queuedRev)
		s.check(`SELECT agent_rearmed_at IS NULL FROM issues WHERE id=$1`, reviewed.Id)
		// Slot is immediately free for fresh work.
		s.state(fresh, api.AutoPickupReady)
		s.tick(1)
		s.check(`SELECT state='queued' FROM agent_sessions WHERE issue_id=$1`, fresh.Id)
	})

	t.Run("R1b queued review with newly unavailable reviewer is still claimed to fail visibly", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		reviewer := s.agent("Reviewer", s.p)
		saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
			in.ReviewerAgentId = &reviewer.Id
		})
		reviewed := s.issue(s.p, "Queued review")
		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, reviewed.Id, inReview)
		w := s.delegate(s.owner, reviewed, s.calvin)
		s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
		s.tick(1)
		queuedRev := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='queued'`, reviewed.Id)

		// Reviewer loses project access after session was already queued.
		s.exec(`DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, s.p.Id, reviewer.Id)
		job, err := s.service.Claim(t.Context())
		if err != nil || job == nil || job.SessionID != queuedRev {
			t.Fatalf("Claim queued unavailable review = (%+v, %v), want %s so it fails visibly", job, err, queuedRev)
		}
	})

	t.Run("R1c queued out-of-scope fresh session is still claimable and does not jam", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		scope := api.AutoPickupScopeType
		bug := api.ProjectAgentAutoPickupInputScopeType("bug")
		saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
			in.ScopeKind = &scope
			in.ScopeType = &bug
		})
		// Story is out of scope, retried by a person with auto origin.
		story := s.issue(s.p, "Out of scope story")
		sess := s.delegate(s.owner, story, s.calvin)
		s.exec(`UPDATE agent_sessions SET origin='auto' WHERE id=$1`, sess.Id)
		job, err := s.service.Claim(t.Context())
		if err != nil || job == nil || job.SessionID != sess.Id {
			t.Fatalf("Claim out-of-scope queued fresh = (%+v, %v), want %s", job, err, sess.Id)
		}
	})

	t.Run("R1d done-column queued session holds no slot in counters", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		saveWorkflow(s, inProgress, inReview, done, 1, nil)
		doneIssue := s.issue(s.p, "Already Done")
		fresh := s.issue(s.p, "Fresh ready")
		sess := s.delegate(s.owner, doneIssue, s.calvin)
		s.exec(`UPDATE agent_sessions SET origin='auto' WHERE id=$1`, sess.Id)
		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, doneIssue.Id, done)
		s.state(fresh, api.AutoPickupReady)
		s.tick(1)
		s.check(`SELECT state='queued' FROM agent_sessions WHERE issue_id=$1`, fresh.Id)
	})
}

func TestBlockedRearmAndCycle2RecoveryR3(t *testing.T) {
	t.Run("re-armed blocked ticket starts new cycle after cap", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		saveWorkflow(s, inProgress, inReview, done, 2, nil)
		blocker := s.issue(s.p, "Blocker")
		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, blocker.Id, done)
		issue := s.issue(s.p, "Blocked 3 times")
		for range 3 {
			sess := s.delegate(s.owner, issue, s.calvin)
			s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='failed',outcome='blocked',cycle=1,
				blocked_on=ARRAY[$2::uuid],started_at=now()-interval '2 minutes',finished_at=now()-interval '1 minute' WHERE id=$1`,
				sess.Id, blocker.Id)
		}
		// Over cap in cycle 1 -> already_attempted.
		s.state(issue, api.AutoPickupAlreadyAttempted)
		// Human drags out and back to To do to re-arm.
		cur := s.reload(issue)
		s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
			ColumnId: inProgress, ExpectedPositionVersion: cur.PositionVersion,
		})
		cur = s.reload(issue)
		s.send(s.owner, "POST", "/issues/"+issue.Id+"/move", api.MoveIssueInput{
			ColumnId: s.column["To do"], ExpectedPositionVersion: cur.PositionVersion,
		})
		s.tick(1)
		s.check(`SELECT cycle=2 AND state='queued' FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, issue.Id)
	})

	t.Run("blocked recovery from cycle 2 stays in cycle 2", func(t *testing.T) {
		s, inProgress, inReview, done := setupWorkflow(t)
		saveWorkflow(s, inProgress, inReview, done, 2, nil)
		blocker := s.issue(s.p, "Blocker 2")
		issue := s.issue(s.p, "Cycle 2 recovery")
		// Cycle 1 exhausted review rounds; cycle 2 blocked on blocker.
		oldRev := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET role='review',origin='auto',state='done',review_verdict='changes_requested',cycle=1,review_round=3,
			started_at=now()-interval '10 minutes',finished_at=now()-interval '9 minutes',created_at=now()-interval '10 minutes' WHERE id=$1`, oldRev.Id)
		blk := s.delegate(s.owner, issue, s.calvin)
		s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='failed',outcome='blocked',cycle=2,
			blocked_on=ARRAY[$2::uuid],started_at=now()-interval '2 minutes',finished_at=now()-interval '1 minute' WHERE id=$1`,
			blk.Id, blocker.Id)

		s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, blocker.Id, done)
		s.tick(1)
		s.check(`SELECT cycle=2 AND state='queued' FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, issue.Id)
	})
}

func TestBlockedOverflowAndUnknownKeyNeedAttention(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Overflow")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inProgress)
	sess := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='working',origin='auto',started_at=now(),attempt=1,leases=0 WHERE id=$1`, sess.Id)
	if err := s.service.ReportBlocked(t.Context(), sess.Id, 1, agents.Report{
		Text: "Blocked: AP-99999999999999999999 must be finished first",
	}, "**Blocked on prerequisite**"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' AND outcome='blocked' AND cardinality(blocked_on)=0 FROM agent_sessions WHERE id=$1`, sess.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM agent_activities WHERE session_id=$1 AND kind='note' AND body LIKE '%AP-99999999999999999999%')`, sess.Id)
	s.state(issue, api.AutoPickupAlreadyAttempted)
	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	found := false
	for _, item := range act.NeedsAttention {
		if item.Id == sess.Id {
			found = true
		}
	}
	if !found {
		t.Fatalf("NeedsAttention missing unknown-key blocked session %s: %+v", sess.Id, act.NeedsAttention)
	}
}

func TestMixedIssueLinksAndBlockedOnCycleStaysSurfaced(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	a := s.issue(s.p, "Mixed A")
	b := s.issue(s.p, "Mixed B")
	s.blocks(a, b)
	sessA := s.delegate(s.owner, a, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='failed',origin='auto',outcome='blocked',blocked_on=ARRAY[$2::uuid],started_at=now(),finished_at=now() WHERE id=$1`, sessA.Id, b.Id)
	s.state(a, api.AutoPickupAlreadyAttempted)
}

func TestBlockedAutoRecoveryExcludedFromNeedsAttentionAndReasonOrdering(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	prereq := s.issue(s.p, "Live prereq")
	blocked := s.issue(s.p, "Auto recovering")
	sess := s.delegate(s.owner, blocked, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='failed',origin='auto',outcome='blocked',blocked_on=ARRAY[$2::uuid],cycle=1,started_at=now(),finished_at=now() WHERE id=$1`, sess.Id, prereq.Id)

	ordered := s.issue(s.p, "Reason order")
	orderedSess := s.delegate(s.owner, ordered, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',state='failed',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, orderedSess.Id)
	s.exec(`INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		VALUES ($1,$2,$3,100,'error','older error',$4),($1,$2,$3,101,'note','newer retry note',$4)`,
		s.ws, s.p.Id, orderedSess.Id, s.calvin.Id)

	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	for _, item := range act.NeedsAttention {
		if item.Id == sess.Id {
			t.Fatalf("auto-recovering blocked session in NeedsAttention: %+v", item)
		}
		if item.Id == orderedSess.Id {
			if item.AttentionReason == nil || *item.AttentionReason != "newer retry note" {
				t.Fatalf("attention reason = %v, want newer retry note", item.AttentionReason)
			}
		}
	}
}

func TestSessionHistoryNextActionOnlyOnLatest(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "History")
	first := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='worker',origin='manual',created_at=now()-interval '2 minutes',started_at=now()-interval '2 minutes',finished_at=now()-interval '1 minute' WHERE id=$1`, first.Id)
	second := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='failed',role='worker',origin='auto',created_at=now(),started_at=now(),finished_at=now() WHERE id=$1`, second.Id)
	page := decode[api.AgentSessionPage](s.site, s.get(s.viewer, "/projects/AP/agents/sessions?state=all"), 200)
	var latestItem, olderItem *api.AgentSession
	for i := range page.Items {
		if page.Items[i].Id == second.Id {
			latestItem = &page.Items[i]
		}
		if page.Items[i].Id == first.Id {
			olderItem = &page.Items[i]
		}
	}
	if latestItem == nil || latestItem.NextAction == nil || latestItem.NextAction.Kind != api.AgentActionRetryWorker {
		t.Fatalf("latest next action = %+v, want retry_worker", latestItem)
	}
	if olderItem == nil || olderItem.NextAction != nil {
		t.Fatalf("older next action = %+v, want nil", olderItem)
	}
}

func TestInFlightWaitingReviewReportedInActiveSessions(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	review := s.issue(s.p, "Waiting review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, review.Id, inReview)
	w := s.delegate(s.owner, review, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	fresh := s.issue(s.p, "Fresh waiting slot")
	got := s.state(fresh, api.AutoPickupWaitingForSlot)
	if got.ActiveSessions != 1 {
		t.Fatalf("issue ActiveSessions = %d, want 1", got.ActiveSessions)
	}
	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	if act.ActiveSessions != 1 {
		t.Fatalf("activity ActiveSessions = %d, want 1", act.ActiveSessions)
	}
}

func TestDoneCardDoesNotBlockFreshClaim(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	fresh := s.issue(s.p, "Fresh queued")
	s.tick(1)
	freshSession := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 AND state='queued'`, fresh.Id)
	doneCard := s.issue(s.p, "Done card")
	w := s.delegate(s.owner, doneCard, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now(),finished_at=now() WHERE id=$1`, w.Id)
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, doneCard.Id, inReview)
	s.exec(`UPDATE columns SET category='done' WHERE id=$1`, inReview)
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil || job.SessionID != freshSession {
		t.Fatalf("claim = %+v, %v; want fresh session %s", job, err, freshSession)
	}
}

func TestMachineDeletedDoesNotWakeSessionClaimRefuses(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.save(s.owner, nil)
	issue := s.issue(s.p, "Waiting")
	sess := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET origin='auto',role='worker',review_round=0,state='queued',waiting_since=now(),leased_until=NULL,due_at=now()+interval '1 hour' WHERE id=$1`, sess.Id)
	leftoverIssue := s.issue(s.p, "Finished machine")
	leftover := s.delegate(s.owner, leftoverIssue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',machine_id='m-1',finished_at=now() WHERE id=$1`, leftover.Id)
	s.exec(`UPDATE project_agent_auto_pickup SET paused_at=now(),paused_reason='manual' WHERE project_id=$1`, s.p.Id)
	if err := s.service.MachineDeleted(t.Context(), agents.Machine{SessionID: leftover.Id, MachineID: "m-1"}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT due_at>now() FROM agent_sessions WHERE id=$1`, sess.Id)
}

func TestBlockedSelfKeyDoesNotBreakAutoRecovery(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	prereq := s.issue(s.p, "Prereq ticket")
	blocked := s.issue(s.p, "Blocked ticket")
	sess := s.delegate(s.owner, blocked, s.calvin)
	s.exec(`UPDATE agent_sessions SET origin='auto',state='working',started_at=now() WHERE id=$1`, sess.Id)
	if err := s.service.ReportBlocked(t.Context(), sess.Id, 1, agents.Report{
		Text: "Blocked: " + blocked.Key + " depends on " + prereq.Key + " being finished first",
	}, "**Blocked on prerequisite**"); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT outcome='blocked' AND blocked_on=ARRAY[$2::uuid] FROM agent_sessions WHERE id=$1`, sess.Id, prereq.Id)
	s.check(`SELECT NOT EXISTS(SELECT 1 FROM agent_activities WHERE session_id=$1 AND body LIKE 'Blocked on unknown prerequisite%')`, sess.Id)
}

func TestBlockedOnStackingLoadsPriorBlockedSession(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) {
		in.BlockerMode = api.AutoPickupBlockerSessionDone
	})
	prereq := s.issue(s.p, "Prereq")
	prereqSess := s.delegate(s.owner, prereq, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',started_at=now()-interval '2 minutes',finished_at=now()-interval '1 minute' WHERE id=$1`, prereqSess.Id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,'acme/widget','.','main','0123456789012345678901234567890123456789','','still/prereq','https://github.com/acme/widget/pull/10')`,
		s.p.Id, prereqSess.Id)

	blocked := s.issue(s.p, "Blocked child")
	s1 := s.delegate(s.owner, blocked, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='failed',outcome='blocked',blocked_on=ARRAY[$2::uuid],
		created_at=now()-interval '1 minute',started_at=now()-interval '1 minute',finished_at=now()-interval '30 seconds' WHERE id=$1`,
		s1.Id, prereq.Id)

	s.tick(1)
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatalf("Claim = %+v, %v; want recovered job", job, err)
	}
	if job.IssueID != blocked.Id {
		t.Fatalf("claimed issue = %s, want %s", job.IssueID, blocked.Id)
	}
	if len(job.Blockers) != 1 || job.Blockers[0].Key != prereq.Key || len(job.Blockers[0].Branches) != 1 || job.Blockers[0].Branches[0].Branch != "still/prereq" {
		t.Fatalf("job.Blockers = %+v, want %s branch still/prereq", job.Blockers, prereq.Key)
	}
}

func TestCancelledBeforeStartBlockerSessionDoesNotStallDownstream(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, func(in *api.ProjectAgentAutoPickupInput) {
		in.BlockerMode = api.AutoPickupBlockerSessionDone
	})
	blocker := s.issue(s.p, "Blocker")
	downstream := s.issue(s.p, "Downstream")
	s.exec(`INSERT INTO issue_links(workspace_id,project_id,source_id,target_id,kind,created_by) VALUES ($1,$2,$3,$4,'blocks',$5)`,
		s.ws, s.p.Id, blocker.Id, downstream.Id, s.owner)
	w := s.delegate(s.owner, blocker, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='worker',origin='auto',state='done',created_at=now()-interval '2 minutes',started_at=now()-interval '2 minutes',finished_at=now()-interval '1 minute' WHERE id=$1`, w.Id)
	cancelled := s.delegate(s.owner, blocker, s.calvin)
	s.exec(`UPDATE agent_sessions SET role='review',origin='auto',state='stopped',cancelled_before_start=true,created_at=now(),finished_at=now() WHERE id=$1`, cancelled.Id)
	s.state(downstream, api.AutoPickupReady)
}

func TestSweepQueuedAutoMovesFreshIssueBackToPickupColumn(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 1, nil)
	issue := s.issue(s.p, "Orphaned queued fresh")
	s.tick(1)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inProgress)
	// Simulate auto-pickup turned off directly without cancelQueuedAuto having run.
	s.exec(`UPDATE project_agent_auto_pickup SET enabled=false WHERE project_id=$1`, s.p.Id)
	if _, err := s.service.TickAutoPickup(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='stopped' AND cancelled_before_start FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, s.column["To do"])
}
