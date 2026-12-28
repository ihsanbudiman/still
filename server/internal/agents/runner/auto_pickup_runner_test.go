package runner

import (
	"slices"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github/githubtest"
	"still/internal/instabox/instaboxtest"
)

// edit adds one line, so that each session has something to publish. A session
// whose ticket says "Dependent" waits for the test.
const edit = `cat > "$STILL_DIR/received"
echo "// $(basename "$STILL_DIR")" >> src/calc.mjs
if grep -q ': Dependent' "$STILL_DIR/received"; then
` + hold + `fi
` + success

func (s *site) ticket(title string) string {
	s.t.Helper()
	s.issues++
	return s.value(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank) VALUES ($1,$2,$3,$4,$5,$6,$3) RETURNING id`,
		s.ws, s.project, s.issues, title, s.column, s.owner)
}

func (s *site) block(blocker, blocked string) {
	s.t.Helper()
	s.exec(`INSERT INTO issue_links(workspace_id,project_id,source_id,target_id,kind,created_by) VALUES ($1,$2,$3,$4,'blocks',$5)`,
		s.ws, s.project, blocker, blocked, s.owner)
}

func (s *site) autoPickup(mode api.AutoPickupBlockerMode, enabled bool) {
	s.t.Helper()
	s.exec(`INSERT INTO project_agent_auto_pickup(project_id,workspace_id,enabled,agent_id,column_id,blocker_mode,enabled_by) VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (project_id) DO UPDATE SET enabled=excluded.enabled,blocker_mode=excluded.blocker_mode`,
		s.project, s.ws, enabled, s.agentID, s.column, mode, s.owner)
}

func (s *site) picked(issue string) string {
	s.t.Helper()
	var id string
	s.until("the issue is picked up", func() bool {
		id = s.value(`SELECT coalesce((SELECT id::text FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1),'')`, issue)
		return id != ""
	})
	return id
}

func (s *site) received(machine, session string) string {
	s.t.Helper()
	var text string
	s.until("the prompt is read", func() bool {
		text = string(s.box.Read(machine, instaboxtest.Home+"/"+session+"/received"))
		return strings.Contains(text, "# How to finish")
	})
	return text
}

func (s *site) pull(branch string) githubtest.Pull {
	s.t.Helper()
	for _, p := range s.hub.PullsFor(repoName) {
		if p.HeadBranch == branch {
			return p
		}
	}
	s.t.Fatalf("no pull request from %s: %+v", branch, s.hub.PullsFor(repoName))
	return githubtest.Pull{}
}

func (s *site) settle(branch, state string) {
	s.t.Helper()
	list := s.hub.PullsFor(repoName)
	for i := range list {
		if list[i].HeadBranch == branch {
			list[i].State = state
		}
	}
	s.hub.SetPulls(repoName, list...)
}

func TestWorkerPicksUpAChainAndStacksIt(t *testing.T) {
	s := setup(t, edit)
	first, second := s.ticket("Blocker"), s.ticket("Dependent")
	s.block(first, second)
	doc := s.value(`WITH d AS (INSERT INTO docs(workspace_id,project_id,title,created_by,updated_by) VALUES ($1,$2,'Widget PRD',$3,$3) RETURNING id),
		v AS (INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id)
			SELECT $1,$2,id,1,'Widget PRD','{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Goal"}]},{"type":"paragraph","content":[{"type":"text","text":"Adding must add."}]}]}','Goal Adding must add.',$3 FROM d)
		SELECT id FROM d`, s.ws, s.project, s.owner)
	s.exec(`INSERT INTO doc_issue_refs(project_id,doc_id,issue_id,origin) VALUES ($1,$2,$3,'manual'),($1,$2,$3,'embedded')`, s.project, doc, second)
	s.autoPickup(api.AutoPickupBlockerSessionDone, true)
	s.start()

	one := s.picked(first)
	s.reaches(one, api.AgentSessionDone)
	base := "WR-1-agent-" + one[:8]
	head := s.pull(base).HeadSHA
	two := s.picked(second)
	machine := s.running(two)
	if refs := s.hub.TarballRefs(repoName); !slices.Contains(refs, head) {
		t.Fatalf("the agent did not get the blocker's code at %s: %v", head, refs)
	}
	activities := s.session(two).Activities
	if activities[0].Text != "Auto-picked by Calvin (all blockers resolved)." ||
		activities[1].Text != "Started a clean machine for acme/widget stacked on WR-1 ("+base+", "+head[:7]+")." {
		t.Fatalf("%+v", activities)
	}
	prompt := s.received(machine, two)
	for _, want := range []string{
		"# Linked documents\n\n", "## Widget PRD\n\n## Goal\n\nAdding must add.",
		"# Upstream dependencies\n\n", "- WR-1: Blocker (To do)\n  - acme/widget branch `" + base + "`, pull request https://github.com/acme/widget/pull/1\n",
		"publish your changes on branch `WR-2-agent-" + two[:8] + "` for acme/widget (targeting `" + base + "`)",
		"starts from the branch `" + base + "` of WR-1, which is not merged yet",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the prompt lacks %q: %s", want, prompt)
		}
	}
	if strings.Count(prompt, "Adding must add.") != 1 {
		t.Fatal("the page is there twice")
	}
	s.release(machine, two)
	s.reaches(two, api.AgentSessionDone)
	// It goes on top of the blocker, and never into the blocker's own branch.
	if p := s.pull("WR-2-agent-" + two[:8]); p.BaseBranch != base || !p.Draft {
		t.Fatalf("%+v", p)
	}
	if _, parents := s.hub.Commit(repoName, "WR-2-agent-"+two[:8]); !slices.Equal(parents, []string{head}) {
		t.Fatal(parents)
	}
	if s.pull(base).HeadSHA != head {
		t.Fatal("the blocker's branch has changed")
	}
	s.cleaned()
}

// dependent runs the blockers to their end, and then the ticket that they block.
func (s *site) dependent(mode api.AutoPickupBlockerMode, blockers int, before func(branches []string)) (issue, session, machine string, branches []string) {
	s.t.Helper()
	issue = s.ticket("Dependent")
	s.autoPickup(mode, false)
	s.start()
	for range blockers {
		blocker := s.ticket("Blocker")
		s.block(blocker, issue)
		id := s.delegateIssue(blocker, s.agentID)
		s.reaches(id, api.AgentSessionDone)
		branches = append(branches, s.value(`SELECT branch FROM agent_session_repositories WHERE session_id=$1`, id))
	}
	if before != nil {
		before(branches)
	}
	session = s.delegateIssue(issue, s.agentID)
	return issue, session, s.running(session), branches
}

func TestDependentStartsFromTheBaseBranch(t *testing.T) {
	for name, c := range map[string]struct {
		mode   api.AutoPickupBlockerMode
		before func(*site, []string)
	}{
		"in the default mode": {api.AutoPickupBlockerDoneColumn, nil},
		"once the blocker is merged": {api.AutoPickupBlockerSessionDone, func(s *site, branches []string) {
			s.settle(branches[0], "merged")
		}},
		"once the blocker's branch is gone": {api.AutoPickupBlockerSessionDone, func(s *site, branches []string) {
			s.hub.DeleteBranch(repoName, branches[0])
		}},
		"once the blocker is in a done column": {api.AutoPickupBlockerSessionDone, func(s *site, _ []string) {
			s.exec(`UPDATE issues SET done_at=now(),column_id=(SELECT id FROM columns WHERE category='done') WHERE title='Blocker'`)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, edit)
			s.exec(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'Done','done','#000000',1)`, s.project)
			_, id, machine, _ := s.dependent(c.mode, 1, func(branches []string) {
				if c.before != nil {
					c.before(s, branches)
				}
			})
			if text := s.session(id).Activities[1].Text; !strings.HasPrefix(text, "Started a clean machine for acme/widget at main (") || strings.Contains(text, "blockers") {
				t.Fatal(text)
			}
			s.release(machine, id)
			s.reaches(id, api.AgentSessionDone)
			if p := s.pull("WR-1-agent-" + id[:8]); p.BaseBranch != "main" {
				t.Fatalf("%+v", p)
			}
		})
	}
}

func TestSeveralUnmergedBlockersAreNamed(t *testing.T) {
	s := setup(t, edit)
	_, id, machine, branches := s.dependent(api.AutoPickupBlockerSessionDone, 2, nil)
	text, prompt := s.session(id).Activities[1].Text, s.received(machine, id)
	if !strings.HasPrefix(text, "Started a clean machine for acme/widget at main (") || !strings.Contains(prompt, "WARNING: several tickets") {
		t.Fatal(text, prompt)
	}
	for i, key := range []string{"WR-2", "WR-3"} {
		want := key + " on " + branches[i] + " (https://github.com/acme/widget/pull/"
		if !strings.Contains(text, want) || !strings.Contains(prompt, want) {
			t.Fatalf("no %q in %s\n%s", want, text, prompt)
		}
	}
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	if p := s.pull("WR-1-agent-" + id[:8]); p.BaseBranch != "main" {
		t.Fatalf("%+v", p)
	}
}

// People merge the blocker while the agent still works on top of it.
func TestBlockerIsMergedDuringTheRun(t *testing.T) {
	s := setup(t, edit)
	_, id, machine, branches := s.dependent(api.AutoPickupBlockerSessionDone, 1, nil)
	if text := s.session(id).Activities[1].Text; !strings.Contains(text, "stacked on WR-2 ("+branches[0]) {
		t.Fatal(text)
	}
	s.settle(branches[0], "merged")
	s.hub.DeleteBranch(repoName, branches[0])
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	if p := s.pull("WR-1-agent-" + id[:8]); p.BaseBranch != "main" {
		t.Fatalf("%+v", p)
	}
}

func TestOwnBranchComesBeforeTheBlockers(t *testing.T) {
	for name, merged := range map[string]bool{"stays stacked": false, "moves to the base branch": true} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, edit)
			issue, id, machine, branches := s.dependent(api.AutoPickupBlockerSessionDone, 1, nil)
			s.release(machine, id)
			s.reaches(id, api.AgentSessionDone)
			own, base := "WR-1-agent-"+id[:8], branches[0]
			if merged {
				s.settle(branches[0], "merged")
				base = "main"
			}
			again := s.delegateIssue(issue, s.agentID)
			machine = s.running(again)
			if text := s.session(again).Activities[1].Text; !strings.Contains(text, "acme/widget continuing "+own+" (") {
				t.Fatal(text)
			}
			if got := s.value(`SELECT branch||' '||base_branch FROM agent_session_repositories WHERE session_id=$1`, again); got != own+" "+base {
				t.Fatalf("got %q, want %q", got, own+" "+base)
			}
			s.release(machine, again)
			s.reaches(again, api.AgentSessionDone)
		})
	}
}

// Only the code itself is stored. A restarted worker finds out the rest again.
func TestRestartKnowsWhatTheCodeStartsFrom(t *testing.T) {
	blocker := func(key, branch string, done bool) agents.BlockerContext {
		return agents.BlockerContext{Key: key, Done: done, Branches: []agents.BlockerBranch{{Repository: 1, FullName: "acme/a", Branch: branch, PullURL: "https://example.test/" + key}}}
	}
	job := func(mode api.AutoPickupBlockerMode, base string, blockers ...agents.BlockerContext) *agents.Job {
		j := &agents.Job{SessionID: "11111111-1111-1111-1111-111111111111", IssueKey: "WR-9", Attempt: 1, BlockerMode: mode, Blockers: blockers,
			Sources: []agents.Source{{Repository: 1, FullName: "acme/a", Base: base, Branch: "WR-9-agent-11111111"}, {Repository: 2, FullName: "acme/b", Base: base}}}
		markContinued(j)
		return j
	}
	chain := api.AutoPickupBlockerSessionDone
	for name, c := range map[string]struct {
		job     *agents.Job
		stacked string
		lacks   int
	}{
		"stacked":            {job(chain, "one", blocker("WR-1", "one", false)), "WR-1", 0},
		"stacked, now done":  {job(chain, "one", blocker("WR-1", "one", true)), "WR-1", 0},
		"one merged earlier": {job(chain, "main", blocker("WR-1", "one", false)), "", 0},
		"several":            {job(chain, "main", blocker("WR-1", "one", false), blocker("WR-2", "two", false)), "", 2},
		"several, one done":  {job(chain, "main", blocker("WR-1", "one", false), blocker("WR-2", "two", true)), "", 0},
		"default mode":       {job(api.AutoPickupBlockerDoneColumn, "main", blocker("WR-1", "one", false), blocker("WR-2", "two", false)), "", 0},
	} {
		if s := c.job.Sources[0]; s.StackedOnKey != c.stacked || len(s.MultipleUnmergedBlockers) != c.lacks || s.Continued {
			t.Errorf("%s: %+v", name, s)
		}
		if s := c.job.Sources[1]; s.StackedOnKey != "" || s.MultipleUnmergedBlockers != nil {
			t.Errorf("%s: the other repository: %+v", name, s)
		}
	}
}

func TestParseReviewVerdict(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		verdict api.AgentReviewVerdict
		ok      bool
	}{
		{"approve", "Looks solid.\n\nVERDICT: APPROVE", api.AgentReviewApproved, true},
		{"bold changes requested", "Bug on line 10.\n**VERDICT: REQUEST_CHANGES**", api.AgentReviewChangesRequested, true},
		{"request changes spaces", "Fix tests.\n- VERDICT: REQUEST CHANGES", api.AgentReviewChangesRequested, true},
		{"missing", "Looks fine to me.", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, _, ok := parseReviewVerdict(tc.input)
			if ok != tc.ok || v != tc.verdict {
				t.Fatalf("got (%q, %v), want (%q, %v)", v, ok, tc.verdict, tc.ok)
			}
		})
	}
}

// workflowScript behaves as a worker when given a worker prompt, and as a
// reviewer when given "# How to review": on the first review of WR-1 it
// requests changes, and on rework + all other reviews it approves.
const workflowScript = `cat > "$STILL_DIR/received"
if grep -q '# How to review' "$STILL_DIR/received"; then
  if grep -q 'Ticket WR-1:' "$STILL_DIR/received" && ! grep -q 'rework-fix' "$STILL_DIR/pr-diff.patch"; then
    printf '{"type":"result","subtype":"success","is_error":false,"result":"Missing rework-fix marker in src/calc.mjs.\\n\\nVERDICT: REQUEST_CHANGES","total_cost_usd":0.01,"usage":{"input_tokens":10,"output_tokens":5}}\n'
  else
    printf '{"type":"result","subtype":"success","is_error":false,"result":"All requirements verified.\\n\\nVERDICT: APPROVE","total_cost_usd":0.01,"usage":{"input_tokens":10,"output_tokens":5}}\n'
  fi
  exit 0
fi
if grep -q '# Review feedback to address' "$STILL_DIR/received"; then
  echo "// rework-fix" >> src/calc.mjs
else
  echo "// worker-$(basename "$STILL_DIR")" >> src/calc.mjs
fi
` + success

func TestFullWorkflowWorkerReviewReworkAndDependentChain(t *testing.T) {
	for name, mergeOnApprove := range map[string]bool{"leave PR open and stack": false, "auto-merge on approve": true} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, workflowScript)
			inProgress := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'In progress','active','#3b82f6',1) RETURNING id`, s.project)
			inReview := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'In review','active','#a855f7',2) RETURNING id`, s.project)
			doneCol := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'Done','done','#22c55e',3) RETURNING id`, s.project)

			first, second := s.ticket("First"), s.ticket("Second")
			s.block(first, second)

			s.exec(`INSERT INTO project_agent_auto_pickup(
					project_id,workspace_id,enabled,agent_id,column_id,in_progress_column_id,review_column_id,done_column_id,
					reviewer_agent_id,max_concurrent,blocker_mode,max_review_rounds,merge_on_approve,enabled_by)
				VALUES ($1,$2,true,$3,$4,$5,$6,$7,$3,1,'done_column',3,$8,$9)`,
				s.project, s.ws, s.agentID, s.column, inProgress, inReview, doneCol, mergeOnApprove, s.owner)
			s.start()

			// Wait for WR-1 to go: worker #1 -> review #1 (changes_requested) -> worker #2 (rework) -> review #2 (approved) -> Done,
			// and then WR-2 to go: worker -> review (approved) -> Done.
			s.until("both tickets reach Done", func() bool {
				return s.value(`SELECT count(*)::text FROM issues WHERE id IN ($1,$2) AND column_id=$3`, first, second, doneCol) == "2"
			})

			// WR-1 should have 4 finished sessions: worker -> review (changes_requested) -> worker -> review (approved).
			roles := s.value(`SELECT string_agg(role||':'||coalesce(review_verdict,'')||':'||review_round, ',' ORDER BY created_at, id)
				FROM agent_sessions WHERE issue_id=$1`, first)
			wantRoles := "worker::0,review:changes_requested:1,worker::1,review:approved:2"
			if roles != wantRoles {
				t.Fatalf("WR-1 sessions = %q, want %q", roles, wantRoles)
			}

			// Still comments should contain both the requested changes and the approval.
			commentCount := s.value(`SELECT count(*)::text FROM comments WHERE issue_id=$1`, first)
			if commentCount != "2" {
				t.Fatalf("WR-1 comment count = %s, want 2", commentCount)
			}

			// WR-1 should have exactly 1 PR (rework updated the same branch/PR), with 2 review comments on GitHub.
			pulls := s.hub.PullsFor(repoName)
			if len(pulls) != 2 {
				t.Fatalf("expected 2 PRs (one per ticket), got %+v", pulls)
			}
			var pr1, pr2 githubtest.Pull
			for _, p := range pulls {
				if strings.HasPrefix(p.HeadBranch, "WR-1-") {
					pr1 = p
				} else if strings.HasPrefix(p.HeadBranch, "WR-2-") {
					pr2 = p
				}
			}
			if pr1.Number == 0 || pr2.Number == 0 {
				t.Fatalf("missing PRs: %+v", pulls)
			}
			if comments := s.hub.PullComments(repoName, pr1.Number); len(comments) != 2 {
				t.Fatalf("PR #1 GitHub comments = %d, want 2: %v", len(comments), comments)
			}
			if mergeOnApprove {
				if pr1.State != "merged" || pr2.State != "merged" {
					t.Fatalf("expected merged PRs, got pr1=%s pr2=%s", pr1.State, pr2.State)
				}
				if pr2.BaseBranch != "main" {
					t.Fatalf("pr2 base = %q, want main after merge", pr2.BaseBranch)
				}
			} else {
				if pr1.State != "open" || pr2.State != "open" {
					t.Fatalf("expected open PRs when mergeOnApprove=false, got pr1=%s pr2=%s", pr1.State, pr2.State)
				}
				if pr2.BaseBranch != pr1.HeadBranch {
					t.Fatalf("pr2 base = %q, want stacked on %q", pr2.BaseBranch, pr1.HeadBranch)
				}
			}
			s.cleaned()
		})
	}
}

const alwaysRejectReview = `cat > "$STILL_DIR/received"
if grep -q '# How to review' "$STILL_DIR/received"; then
  printf '{"type":"result","subtype":"success","is_error":false,"result":"Still broken.\\n\\nVERDICT: REQUEST_CHANGES","total_cost_usd":0.01,"usage":{"input_tokens":10,"output_tokens":5}}\n'
  exit 0
fi
echo "// edit" >> src/calc.mjs
` + success

func TestReviewMaxRoundsStopsLoop(t *testing.T) {
	s := setup(t, alwaysRejectReview)
	inProgress := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'In progress','active','#3b82f6',1) RETURNING id`, s.project)
	inReview := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'In review','active','#a855f7',2) RETURNING id`, s.project)
	doneCol := s.value(`INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'Done','done','#22c55e',3) RETURNING id`, s.project)
	issue := s.ticket("Flaky")

	s.exec(`INSERT INTO project_agent_auto_pickup(
			project_id,workspace_id,enabled,agent_id,column_id,in_progress_column_id,review_column_id,done_column_id,
			reviewer_agent_id,max_concurrent,blocker_mode,max_review_rounds,merge_on_approve,enabled_by)
		VALUES ($1,$2,true,$3,$4,$5,$6,$7,$3,1,'done_column',1,false,$8)`,
		s.project, s.ws, s.agentID, s.column, inProgress, inReview, doneCol, s.owner)
	s.start()

	s.until("review round 1 finishes and moves ticket back to In progress", func() bool {
		return s.value(`SELECT count(*)::text FROM agent_sessions WHERE issue_id=$1 AND role='review' AND state='done'`, issue) == "1"
	})
	if col := s.value(`SELECT column_id::text FROM issues WHERE id=$1`, issue); col != inProgress {
		t.Fatalf("column = %s, want In progress (%s)", col, inProgress)
	}
	if started, err := s.service.TickAutoPickup(t.Context()); err != nil || started != 0 {
		t.Fatalf("expected 0 rework sessions after hitting max_review_rounds=1, got %d (%v)", started, err)
	}
	s.cleaned()
}
