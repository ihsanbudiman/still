package runner

import (
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github"
	"still/internal/github/githubtest"
)

func boolPtrTest(v bool) *bool { return &v }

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

func TestMergeConflictKeepsApprovalAndRoutesToPerson(t *testing.T) {
	s := setup(t, edit)
	_, inReview, _ := s.reviewWorkflow(true)
	job, issue, branch := s.reviewJob(1)
	s.setIssueColumn(issue, inReview)
	pullURL := "https://github.com/acme/widget/pull/1"
	s.hub.UpsertPull(repoName, githubtest.Pull{
		Number: 1, Title: "Fix add", URL: pullURL, State: "open", Draft: false,
		HeadBranch: branch, HeadSHA: strings.Repeat("ab", 20), BaseBranch: "main",
		Mergeable: boolPtrTest(false), MergeableState: "dirty",
	})
	s.hub.SetMergeStatus(repoName, 1, 405)
	w := s.worker()
	if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' AND outcome='merge_failed' AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, inReview)
	s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%merge conflicts with the base branch%')`, issue)
	s.check(`SELECT count(*)=1 FROM agent_sessions WHERE issue_id=$1`, issue)
}

func TestMergePendingChecksKeepsApprovalAsMergeFailed(t *testing.T) {
	s := setup(t, edit)
	_, inReview, _ := s.reviewWorkflow(true)
	job, issue, branch := s.reviewJob(1)
	s.setIssueColumn(issue, inReview)
	pullURL := "https://github.com/acme/widget/pull/1"
	s.hub.UpsertPull(repoName, githubtest.Pull{
		Number: 1, Title: "Fix add", URL: pullURL, State: "open", Draft: false,
		HeadBranch: branch, HeadSHA: strings.Repeat("ab", 20), BaseBranch: "main",
		MergeableState: "blocked",
	})
	s.hub.SetMergeStatus(repoName, 1, 405)
	w := s.worker()
	if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='failed' AND outcome='merge_failed' AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, inReview)
	s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%Required checks are still pending%')`, issue)
}

func TestMergePendingChecksRetriesThenSucceeds(t *testing.T) {
	s := setup(t, edit)
	_, inReview, done := s.reviewWorkflow(true)
	job, issue, branch := s.reviewJob(1)
	s.setIssueColumn(issue, inReview)
	pullURL := "https://github.com/acme/widget/pull/1"
	s.hub.UpsertPull(repoName, githubtest.Pull{
		Number: 1, Title: "Fix add", URL: pullURL, State: "open", Draft: false,
		HeadBranch: branch, HeadSHA: strings.Repeat("ab", 20), BaseBranch: "main",
		MergeableState: "blocked",
	})
	for range 4 {
		s.hub.FailNext(githubtest.RouteMergePull, 405, "")
	}
	w := s.worker()
	if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='done' AND outcome IS NULL AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, done)
}

func TestChooseBaseCarriesPullURLForward(t *testing.T) {
	s := setup(t, edit)
	hub := s.reviewHub()
	repo := github.Repo{ExternalID: 9001, InstallationID: 77, FullName: repoName, DefaultBranch: "main"}
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main"}, githubtest.Branch{Name: "feature"})
	pullURL := "https://github.com/acme/widget/pull/9"
	s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "open", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	source := agents.Source{Repository: 9001, FullName: repoName, Base: "main"}
	if err := chooseBase(t.Context(), &agents.Job{}, hub, repo, &source, agents.PriorBranch{Branch: "feature", PullURL: pullURL}); err != nil {
		t.Fatal(err)
	}
	if !source.Continued || source.Branch != "feature" || source.PullURL != pullURL {
		t.Fatalf("source = %+v, want continued feature with carried pull URL", source)
	}
}

func TestZeroChangeContinuationFinishesCleanly(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	issue := s.value(`SELECT issue_id::text FROM agent_sessions WHERE id=$1`, id)
	pullURL := "https://github.com/acme/widget/pull/9"
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main"}, githubtest.Branch{Name: "feature"})
	s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "open", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	prior := s.value(`INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,role,origin,state,cycle,review_round,started_at,finished_at,created_at)
		SELECT workspace_id,project_id,issue_id,agent_id,delegated_by,settings,'worker','auto','done',1,0,
			now()-interval '1 minute',now()-interval '30 seconds',now()-interval '1 minute'
		FROM agent_sessions WHERE id=$1 RETURNING id`, id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,$3,'widget','main',$6,'',$4,$5)`,
		s.project, prior, repoName, "feature", pullURL, strings.Repeat("ab", 20))
	_ = issue
	s.start()
	s.reaches(id, api.AgentSessionDone)
	if text := s.last(id).Text; strings.Contains(text, "without changing any files") {
		t.Fatalf("zero-change continuation failed: %q", text)
	}
	if pulls := s.hub.PullsFor(repoName); len(pulls) != 1 {
		t.Fatalf("pulls = %d, want only the existing pull request", len(pulls))
	}
	s.cleaned()
}

func TestAlreadyMergedBranchInReviewCompletesWithoutMachine(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	pullURL := "https://github.com/acme/widget/pull/9"
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main"})
	s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "merged", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	s.exec(`UPDATE agent_sessions SET role='review',origin='manual',state='queued',review_round=1 WHERE id=$1`, id)
	issue := s.value(`SELECT issue_id::text FROM agent_sessions WHERE id=$1`, id)
	prior := s.value(`INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,role,origin,state,cycle,review_round,started_at,finished_at,created_at)
		SELECT workspace_id,project_id,issue_id,agent_id,delegated_by,settings,'worker','auto','done',1,0,
			now()-interval '1 minute',now()-interval '30 seconds',now()-interval '1 minute'
		FROM agent_sessions WHERE id=$1 RETURNING id`, id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,$3,'widget','main',$6,'',$4,$5)`,
		s.project, prior, repoName, "feature", pullURL, strings.Repeat("ab", 20))
	_ = issue
	s.start()
	session := s.reaches(id, api.AgentSessionDone)
	if session.ReviewVerdict == nil || *session.ReviewVerdict != api.AgentReviewApproved {
		t.Fatalf("review verdict = %v, want approved", session.ReviewVerdict)
	}
	if got := s.box.Calls("create"); got != 0 {
		t.Fatalf("machine creates = %d, want 0", got)
	}
	s.cleaned()
}

func TestReviewDeferredMergeStaysInReviewWithRetry(t *testing.T) {
	for name, deferFn := range map[string]func(*site, string){
		"pause": func(s *site, _ string) {
			s.exec(`UPDATE project_agent_auto_pickup SET paused_at=now(),paused_reason='manual' WHERE project_id=$1`, s.project)
		},
		"hold": func(s *site, issue string) {
			s.exec(`INSERT INTO agent_issue_holds(workspace_id,project_id,issue_id,held_by) VALUES ($1,$2,$3,$4)`, s.ws, s.project, issue, s.owner)
		},
		"flag": func(s *site, issue string) {
			s.exec(`UPDATE issues SET flagged=true WHERE id=$1`, issue)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, edit)
			_, inReview, _ := s.reviewWorkflow(true)
			job, issue, branch := s.reviewJob(1)
			s.setIssueColumn(issue, inReview)
			deferFn(s, issue)
			w := s.worker()
			if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
				t.Fatal(err)
			}
			s.check(`SELECT state='failed' AND outcome='merge_failed' AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, job.SessionID)
			s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, inReview)
			s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%Auto-merge was deferred%')`, issue)
			if got := s.pull(branch).State; got != "open" {
				t.Fatalf("pull state = %s, want open", got)
			}
		})
	}
}

func TestAlreadyMergedPullWithExistingBranchSkipsMachine(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	pullURL := "https://github.com/acme/widget/pull/9"
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main"}, githubtest.Branch{Name: "feature"})
	s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "merged", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	s.exec(`UPDATE agent_sessions SET role='review',origin='manual',state='queued',review_round=1 WHERE id=$1`, id)
	prior := s.value(`INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,role,origin,state,cycle,review_round,started_at,finished_at,created_at)
		SELECT workspace_id,project_id,issue_id,agent_id,delegated_by,settings,'worker','auto','done',1,0,
			now()-interval '1 minute',now()-interval '30 seconds',now()-interval '1 minute'
		FROM agent_sessions WHERE id=$1 RETURNING id`, id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,$3,'widget','main',$6,'',$4,$5)`,
		s.project, prior, repoName, "feature", pullURL, strings.Repeat("ab", 20))
	s.start()
	session := s.reaches(id, api.AgentSessionDone)
	if session.ReviewVerdict == nil || *session.ReviewVerdict != api.AgentReviewApproved {
		t.Fatalf("review verdict = %v, want approved", session.ReviewVerdict)
	}
	if got := s.box.Calls("create"); got != 0 {
		t.Fatalf("machine creates = %d, want 0", got)
	}
	s.cleaned()
}

func TestFinishReviewDropsApprovalOnHeadChanged(t *testing.T) {
	s := setup(t, edit)
	_, inReview, _ := s.reviewWorkflow(true)
	job, issue, branch := s.reviewJob(1)
	s.setIssueColumn(issue, inReview)
	pullURL := "https://github.com/acme/widget/pull/1"
	s.hub.UpsertPull(repoName, githubtest.Pull{
		Number: 1, Title: "Fix add", URL: pullURL, State: "open", Draft: false,
		HeadBranch: branch, HeadSHA: strings.Repeat("cd", 20), BaseBranch: "main",
	})
	w := s.worker()
	if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='stopped' AND outcome IS NULL AND review_verdict IS NULL FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, inReview)
	s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%New commits were pushed%')`, issue)
}

func TestMergeRetryNonTemporarySkipFinishesCleanly(t *testing.T) {
	s := setup(t, edit)
	_, inReview, done := s.reviewWorkflow(true)
	job, issue, branch := s.reviewJob(1)
	s.setIssueColumn(issue, inReview)
	pullURL := "https://github.com/acme/widget/pull/1"
	s.hub.UpsertPull(repoName, githubtest.Pull{
		Number: 1, Title: "Fix add", URL: pullURL, State: "open", Draft: false,
		HeadBranch: branch, HeadSHA: strings.Repeat("ab", 20), BaseBranch: "main",
		MergeableState: "blocked",
	})
	s.hub.SetMergeStatus(repoName, 1, 405)
	s.hub.SetHook(githubtest.RouteMergePull, func() {
		// Disable auto-merge during the check-wait retry loop.
		s.exec(`UPDATE project_agent_auto_pickup SET merge_on_approve=false WHERE project_id=$1`, s.project)
	})
	w := s.worker()
	if err := w.finishReview(t.Context(), job, s.reviewHub(), approvedReviewExit(), &agents.Usage{}); err != nil {
		t.Fatal(err)
	}
	s.check(`SELECT state='done' AND outcome IS NULL AND review_verdict='approved' FROM agent_sessions WHERE id=$1`, job.SessionID)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issue, done)
	s.check(`SELECT EXISTS(SELECT 1 FROM comments WHERE issue_id=$1 AND body::text LIKE '%Auto-merge was skipped: auto-merge on approve is off%')`, issue)
}

func TestStartReviewMergedDuringRaceCompletesAsAlreadyMerged(t *testing.T) {
	s := setup(t, success)
	id := s.delegate()
	pullURL := "https://github.com/acme/widget/pull/9"
	s.hub.SetBranches(repoName, githubtest.Branch{Name: "main"})
	// Start open so the first PullMerged pass sees open, then flip to merged
	// when PublishBase fails with 404 on the missing branch.
	s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "open", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	s.hub.SetHook(githubtest.RouteRef, func() {
		s.hub.UpsertPull(repoName, githubtest.Pull{Number: 9, State: "merged", HeadBranch: "feature", BaseBranch: "main", URL: pullURL})
	})
	s.exec(`UPDATE agent_sessions SET role='review',origin='manual',state='queued',review_round=1 WHERE id=$1`, id)
	prior := s.value(`INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,role,origin,state,cycle,review_round,started_at,finished_at,created_at)
		SELECT workspace_id,project_id,issue_id,agent_id,delegated_by,settings,'worker','auto','done',1,0,
			now()-interval '1 minute',now()-interval '30 seconds',now()-interval '1 minute'
		FROM agent_sessions WHERE id=$1 RETURNING id`, id)
	s.exec(`INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
		VALUES ($1,$2,0,9001,$3,'widget','main',$6,'',$4,$5)`,
		s.project, prior, repoName, "feature", pullURL, strings.Repeat("ab", 20))
	s.start()
	session := s.reaches(id, api.AgentSessionDone)
	if session.ReviewVerdict == nil || *session.ReviewVerdict != api.AgentReviewApproved {
		t.Fatalf("review verdict = %v, want approved", session.ReviewVerdict)
	}
	if got := s.box.Calls("create"); got != 0 {
		t.Fatalf("machine creates = %d, want 0", got)
	}
	s.cleaned()
}
