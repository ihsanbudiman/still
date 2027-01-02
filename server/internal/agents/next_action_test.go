package agents_test

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github"
	"still/internal/github/githubtest"
)

func (s *pickupSite) fakeGithub(t *testing.T, pulls ...githubtest.Pull) *githubtest.Fake {
	t.Helper()
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(77, false)
	fake.AddRepository(77, 9001, "acme/widget", "main")
	for _, p := range pulls {
		fake.UpsertPull("acme/widget", p)
	}
	sealed, err := github.Seal(s.ws, "private-key", string(fake.PrivateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`INSERT INTO github_connections(workspace_id,app_id,private_key_ciphertext,connected_by,connected_at)
		VALUES ($1,$2,$3,$4,now())`, s.ws, fake.AppID, sealed, s.owner)
	s.exec(`WITH r AS (INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		VALUES ($1,9001,77,'acme/widget','https://github.com/acme/widget','main') RETURNING id)
		INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
		SELECT $1,$2,id,'main' FROM r`, s.ws, s.p.Id)
	s.service.SetMerger(github.NewService(s.db, github.Options{BaseURL: fake.URL()}))
	return fake
}

func TestRetryOfStaleSessionAndDoneIssue(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Stale")
	first := s.delegate(s.owner, issue, s.calvin)
	s.advance(first.Id, step(api.AgentStepStart))
	s.advance(first.Id, step(api.AgentStepResult))
	second := s.delegate(s.owner, issue, s.calvin)
	_ = second
	r := s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": first.Id,
	})
	s.refuse(r, 409, "stale_session")

	// Retrying on a Done issue is refused with a clear instruction.
	s.exec(`UPDATE agent_sessions SET state='done',finished_at=now(),role='worker' WHERE id=$1`, second.Id)
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, s.column["Done"])
	r = s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": second.Id,
	})
	s.refuse(r, 400, "invalid_request")
	if !strings.Contains(r.body, "Done issues cannot be retried") {
		t.Fatalf("body = %s", r.body)
	}
}

func TestRetryOfResumeAtomicallyClearsProjectPause(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	issue := s.issue(s.p, "Resume retry")
	s.save(s.owner, nil)
	s.tick(1)
	s.end(issue, api.AgentStepResult)
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, issue.Id)
	s.pauseProject(true, nil)

	r := s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session,
	})
	s.refuse(r, 409, "auto_pickup_paused")

	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session, "resume": true,
	}), 201)
	if retried.Session == nil || retried.Session.State != api.AgentSessionQueued {
		t.Fatalf("retried = %+v", retried.Session)
	}
	s.check(`SELECT paused_at IS NULL AND paused_reason IS NULL AND last_error='' FROM project_agent_auto_pickup WHERE project_id=$1`, s.p.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM audit_log WHERE project_id=$1 AND action='project.agents.resumed')`, s.p.Id)
}

func TestRetryOfSendToReviewMovesCardAndDoesNotRerunWorker(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	reviewer := s.agent("Reviewer", s.p)
	saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
		in.ReviewerAgentId = &reviewer.Id
	})
	issue := s.issue(s.p, "Send to review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inProgress)
	worker := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='worker',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, worker.Id)

	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": worker.Id,
	}), 201)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
	if retried.Session == nil || retried.Session.Role != api.AgentSessionRoleReview || retried.Session.Agent.Id != reviewer.Id {
		t.Fatalf("retried = %+v", retried.Session)
	}
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1 AND role='worker'`, issue.Id)
}

func TestRetryOfStartReviewOnDoneWorkerInReview(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	reviewer := s.agent("Reviewer", s.p)
	saveWorkflow(s, inProgress, inReview, done, 1, func(in *api.ProjectAgentAutoPickupInput) {
		in.ReviewerAgentId = &reviewer.Id
	})
	issue := s.issue(s.p, "Start review")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inReview)
	worker := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='done',role='worker',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, worker.Id)

	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": worker.Id,
	}), 201)
	if retried.Session == nil || retried.Session.Role != api.AgentSessionRoleReview ||
		retried.Session.Agent.Id != reviewer.Id || retried.Session.ReviewRound != 1 {
		t.Fatalf("retried = %+v", retried.Session)
	}
}

func TestRetryOfRetryMergeMergesOnGitHubWithoutNewSession(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	_, inReview, done := s.reviewSetup()
	issue := s.issue(s.p, "Merge retry")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inReview)
	session := s.delegate(s.owner, issue, s.calvin)
	pullURL := "https://github.com/acme/widget/pull/7"
	s.exec(`UPDATE agent_sessions SET state='failed',role='review',origin='auto',review_verdict='approved',
		outcome='merge_failed',review_round=1,started_at=now(),finished_at=now() WHERE id=$1`, session.Id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,'acme/widget','widget','main',$4,'', 'feature', $3)`, s.p.Id, session.Id, pullURL, strings.Repeat("ab", 20))
	fake := s.fakeGithub(t, githubtest.Pull{Number: 7, State: "open", HeadBranch: "feature", HeadSHA: strings.Repeat("ab", 20), BaseBranch: "main", URL: pullURL})

	// The delegation GET offers the server-owned action and reason.
	del := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if del.NextAction == nil || del.NextAction.Kind != api.AgentActionRetryMerge || del.NextAction.Label != "Retry merge" {
		t.Fatalf("next action = %+v", del.NextAction)
	}
	out := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session.Id,
	}), 201)
	if out.Session == nil || out.Session.State != api.AgentSessionDone || out.Session.Outcome != nil {
		t.Fatalf("session = %+v", out.Session)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, done)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1`, issue.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%Pull request merged on GitHub.%')`, issue.Id)
	s.check(`SELECT EXISTS(SELECT 1 FROM audit_log WHERE project_id=$1 AND action='agent.merge_retried')`, s.p.Id)
	if got := fake.Calls(githubtest.RouteMergePull); got != 1 {
		t.Fatalf("merge calls = %d, want 1", got)
	}
	if pulls := fake.PullsFor("acme/widget"); len(pulls) != 1 || pulls[0].State != "merged" {
		t.Fatalf("pulls = %+v", pulls)
	}
}

func TestNeedsAttentionStoppedWorkerAndMergeFailedHaveActionAndReason(t *testing.T) {
	s, inProgress, inReview, done := setupWorkflow(t)
	saveWorkflow(s, inProgress, inReview, done, 2, nil)
	stoppedIssue := s.issue(s.p, "Stopped worker")
	stopped := s.delegate(s.owner, stoppedIssue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='stopped',role='worker',origin='auto',started_at=now(),finished_at=now() WHERE id=$1`, stopped.Id)

	mergeIssue := s.issue(s.p, "Merge failed")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, mergeIssue.Id, inReview)
	merged := s.delegate(s.owner, mergeIssue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='failed',role='review',origin='auto',review_verdict='approved',outcome='merge_failed',
		started_at=now(),finished_at=now() WHERE id=$1`, merged.Id)

	act := decode[api.ProjectAgentActivity](s.site, s.get(s.viewer, "/projects/AP/agents/activity"), 200)
	found := map[string]api.AgentSession{}
	for _, item := range act.NeedsAttention {
		found[item.Id] = item
	}
	for id, kind := range map[string]api.AgentNextActionKind{stopped.Id: api.AgentActionRetryWorker, merged.Id: api.AgentActionRetryMerge} {
		item, ok := found[id]
		if !ok {
			t.Fatalf("needs attention missing %s: %+v", id, act.NeedsAttention)
		}
		if item.NextAction == nil || item.NextAction.Kind != kind {
			t.Fatalf("next action for %s = %+v, want %s", id, item.NextAction, kind)
		}
		if item.AttentionReason == nil || strings.TrimSpace(*item.AttentionReason) == "" {
			t.Fatalf("attention reason missing for %s", id)
		}
	}
}

func TestCommentDoesNotRestartGraceDelay(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	delay := 3600
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.PickupDelaySeconds = &delay })
	issue := s.issue(s.p, "Grace comment")
	s.state(issue, api.AutoPickupGraceDelay)
	s.exec(`UPDATE issues SET created_at=now()-interval '2 hours',updated_at=now()-interval '2 hours' WHERE id=$1`, issue.Id)
	s.exec(`UPDATE issue_history SET created_at=now()-interval '2 hours' WHERE issue_id=$1`, issue.Id)
	s.state(issue, api.AutoPickupReady)
	s.comment(s.owner, issue, "a comment should not restart grace")
	s.check(`SELECT updated_at > created_at + interval '1 hour' FROM issues WHERE id=$1`, issue.Id)
	s.state(issue, api.AutoPickupReady)
}

func TestSiblingQueryKeepsMostRelevantSixty(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	current := s.issue(s.p, "Current")
	s.exec(`UPDATE issues SET number=100 WHERE id=$1`, current.Id)
	s.exec(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT $1,$2,n,'Sibling '||n,$3,$4,n FROM generate_series(101,160) n`, s.ws, s.p.Id, s.column["To do"], s.owner)
	s.exec(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		VALUES ($1,$2,1,'Least relevant',$3,$4,1)`, s.ws, s.p.Id, s.column["Done"], s.owner)
	s.delegate(s.owner, current, s.calvin)
	job, err := s.service.Claim(t.Context())
	if err != nil || job == nil {
		t.Fatalf("claim = %+v, %v", job, err)
	}
	if len(job.ProjectIssues) != 60 || !job.MoreProjectIssues {
		t.Fatalf("siblings = %d, more=%v", len(job.ProjectIssues), job.MoreProjectIssues)
	}
	if job.ProjectIssues[0].Key != "AP-101" || job.ProjectIssues[59].Key != "AP-160" {
		t.Fatalf("sibling order = %q .. %q", job.ProjectIssues[0].Key, job.ProjectIssues[59].Key)
	}
	for _, sibling := range job.ProjectIssues {
		if sibling.Key == "AP-1" {
			t.Fatalf("least relevant sibling was kept: %+v", job.ProjectIssues)
		}
	}
}

func TestRetryMergeFailsExplicitlyWithoutPullRequests(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	_, inReview, _ := s.reviewSetup()
	issue := s.issue(s.p, "No pull request")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inReview)
	session := s.delegate(s.owner, issue, s.calvin)
	s.exec(`UPDATE agent_sessions SET state='failed',role='review',origin='auto',review_verdict='approved',
		outcome='merge_failed',review_round=1,started_at=now(),finished_at=now() WHERE id=$1`, session.Id)
	s.fakeGithub(t)
	r := s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session.Id,
	})
	s.refuse(r, 409, "merge_failed")
	s.check(`SELECT state='failed' AND outcome='merge_failed' AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, session.Id)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)
	s.check(`SELECT count(*)=0 FROM comments WHERE issue_id=$1 AND body::text LIKE '%Pull request merged on GitHub.%'`, issue.Id)
}

func TestRetryMergeRejectsChangedHead(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	_, inReview, done := s.reviewSetup()
	issue := s.issue(s.p, "Head changed")
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issue.Id, inReview)
	session := s.delegate(s.owner, issue, s.calvin)
	pullURL := "https://github.com/acme/widget/pull/7"
	oldSHA := strings.Repeat("ab", 20)
	newSHA := strings.Repeat("cd", 20)
	s.exec(`UPDATE agent_sessions SET state='failed',role='review',origin='auto',review_verdict='approved',
		outcome='merge_failed',review_round=1,started_at=now(),finished_at=now() WHERE id=$1`, session.Id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,'acme/widget','widget','main',$4,'', 'feature', $3)`, s.p.Id, session.Id, pullURL, oldSHA)
	s.fakeGithub(t, githubtest.Pull{Number: 7, State: "open", HeadBranch: "feature", HeadSHA: newSHA, BaseBranch: "main", URL: pullURL})
	// Conflict resolved on GitHub -> new head pushed -> Retry merge drops stale approval.
	r := s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session.Id,
	})
	s.refuse(r, 409, "head_changed")
	if !strings.Contains(r.body, "New commits were pushed after the review") {
		t.Fatalf("body = %s", r.body)
	}
	s.check(`SELECT state='stopped' AND outcome IS NULL AND review_verdict IS NULL FROM agent_sessions WHERE id=$1`, session.Id)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, inReview)

	// Next action must now be Retry review (not Retry merge!).
	del := decode[api.IssueDelegation](s.site, s.get(s.owner, "/issues/"+issue.Id+"/delegation"), 200)
	if del.NextAction == nil || del.NextAction.Kind != api.AgentActionRetryReview {
		t.Fatalf("nextAction after head_changed = %+v, want retry_review", del.NextAction)
	}
	// Clicking Retry review starts a new review session on the new head.
	retried := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": session.Id,
	}), 201)
	if retried.Session == nil || retried.Session.Role != api.AgentSessionRoleReview || retried.Session.State != api.AgentSessionQueued {
		t.Fatalf("retry review session = %+v", retried.Session)
	}
	// Simulate that new review approving on the new head SHA and retrying merge to completion.
	s.exec(`UPDATE agent_sessions SET state='failed',review_verdict='approved',outcome='merge_failed',started_at=now(),finished_at=now() WHERE id=$1`, retried.Session.Id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,'acme/widget','widget','main',$4,'', 'feature', $3)`, s.p.Id, retried.Session.Id, pullURL, newSHA)
	merged := decode[api.IssueDelegation](s.site, s.send(s.owner, "POST", "/issues/"+issue.Id+"/delegation", map[string]any{
		"agentId": s.calvin.Id, "retryOf": retried.Session.Id,
	}), 201)
	if merged.Session == nil || merged.Session.State != api.AgentSessionDone {
		t.Fatalf("final merged session = %+v", merged.Session)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue.Id, done)
}
