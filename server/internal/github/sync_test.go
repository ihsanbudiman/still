package github

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/change"
	"still/internal/github/githubtest"
	"still/internal/testdb"
)

type fixture struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	fake    *githubtest.Fake
	svc     *Service
	ws      string
	admin   string
	watcher string
	project string
	key     string
	todo    string
	active  string
	done    string
	repoID  string
	repoExt int64
}

func newFixture(t *testing.T) *fixture {
	return newFixtureVisibility(t, "workspace")
}

func newFixtureVisibility(t *testing.T, visibility string) *fixture {
	t.Helper()
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	pool := testdb.New(t)
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	svc := NewService(pool, Options{BaseURL: fake.URL()})
	ctx := t.Context()
	f := &fixture{t: t, ctx: ctx, pool: pool, fake: fake, svc: svc, key: "WR"}
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ('Test') RETURNING id`).Scan(&f.ws); err != nil {
		t.Fatal(err)
	}
	f.admin = f.user("admin", "admin")
	f.watcher = f.user("watcher", "viewer")
	if err := pool.QueryRow(ctx, `INSERT INTO projects(workspace_id,key,name,lead_id,visibility)
		VALUES ($1,'WR','Test',$2,$3) RETURNING id`, f.ws, f.admin, visibility).Scan(&f.project); err != nil {
		t.Fatal(err)
	}
	f.todo = f.column(f.project, "To do", "todo", 0)
	f.active = f.column(f.project, "In progress", "active", 1)
	f.done = f.column(f.project, "Done", "done", 2)
	fake.AddInstallation(101, false)
	repo := fake.AddRepository(101, 9001, "acme/app", "main")
	f.repoExt = repo.ID
	sealed, err := Seal(f.ws, "private-key", string(fake.PrivateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO github_connections
		(workspace_id,app_id,app_name,app_url,private_key_ciphertext,connected_by,connected_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())`,
		f.ws, fake.AppID, fake.AppName, fake.AppURL, sealed, f.admin); err != nil {
		t.Fatal(err)
	}
	if err := svc.RefreshConnection(ctx, f.ws); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM github_repositories WHERE workspace_id=$1 AND external_id=$2`,
		f.ws, f.repoExt).Scan(&f.repoID); err != nil {
		t.Fatal(err)
	}
	f.link(f.project, "main")
	return f
}

func (f *fixture) user(name, role string) string {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO users(name,email,password_hash)
		VALUES ($1,$2,'unused') RETURNING id`, name, name+"-"+f.ws+"@test.invalid").Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, f.ws, id, role); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) column(project, name, category string, position int) string {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO columns(project_id,name,category,color,position)
		VALUES ($1,$2,$3,'#465BC9',$4) RETURNING id`, project, name, category, position).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) projectWithKey(key string) (string, string, string, string) {
	f.t.Helper()
	var project string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO projects(workspace_id,key,name,lead_id,visibility)
		VALUES ($1,$2,'Other',$3,'workspace') RETURNING id`, f.ws, key, f.admin).Scan(&project); err != nil {
		f.t.Fatal(err)
	}
	return project, f.column(project, "To do", "todo", 0), f.column(project, "In progress", "active", 1), f.column(project, "Done", "done", 2)
}

func (f *fixture) link(project, base string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
		VALUES ($1,$2,$3,$4)`, f.ws, project, f.repoID, base); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) issue(number int64, title, column, typ string) string {
	f.t.Helper()
	if typ == "" {
		typ = "task"
	}
	var id string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,type)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		f.ws, f.project, number, title, column, f.admin, number*1000, typ).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) setRule(project, event, column string, enabled bool) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO github_rule_settings(project_id,workspace_id,updated_by,version)
		VALUES ($1,$2,$3,2)
		ON CONFLICT (project_id) DO UPDATE SET updated_by=EXCLUDED.updated_by,
			version=github_rule_settings.version+1, updated_at=statement_timestamp()`,
		project, f.ws, f.admin); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO github_rules(project_id,event,column_id,enabled)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id,event) DO UPDATE SET column_id=EXCLUDED.column_id, enabled=EXCLUDED.enabled`,
		project, event, column, enabled); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) watch(issueID string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id)
		VALUES ($1,$2,$3,$4)`, f.ws, f.project, issueID, f.watcher); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) syncDue() {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET sync_due_at=statement_timestamp(), leased_until=NULL WHERE id=$1`, f.repoID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) syncOK() {
	f.t.Helper()
	f.syncDue()
	worked, err := f.svc.syncOne(f.ctx)
	if err != nil || !worked {
		f.t.Fatalf("sync worked=%v err=%v", worked, err)
	}
}

func (f *fixture) baseline() {
	f.t.Helper()
	f.syncOK()
	var baselined *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT baselined_at FROM github_project_repositories WHERE repository_id=$1 AND project_id=$2`, f.repoID, f.project).Scan(&baselined); err != nil {
		f.t.Fatal(err)
	}
	if baselined == nil {
		f.t.Fatal("baseline not recorded")
	}
}

func (f *fixture) issueColumn(id string) string {
	f.t.Helper()
	var column string
	if err := f.pool.QueryRow(f.ctx, `SELECT column_id FROM issues WHERE id=$1`, id).Scan(&column); err != nil {
		f.t.Fatal(err)
	}
	return column
}

func (f *fixture) issueDeleted(id string) bool {
	f.t.Helper()
	var deleted bool
	if err := f.pool.QueryRow(f.ctx, `SELECT deleted_at IS NOT NULL FROM issues WHERE id=$1`, id).Scan(&deleted); err != nil {
		f.t.Fatal(err)
	}
	return deleted
}

func (f *fixture) history(issueID string) (count int, source, action, actor string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*), coalesce(min(source),''), coalesce(min(action),''), coalesce(min(actor_id::text),'')
		FROM issue_history WHERE issue_id=$1`, issueID).Scan(&count, &source, &action, &actor); err != nil {
		f.t.Fatal(err)
	}
	return
}

func (f *fixture) branchLinks(issueID string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_branch_issues WHERE issue_id=$1`, issueID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) pullLinks(issueID string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_pull_issues WHERE issue_id=$1`, issueID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) addOpenPR(number int64, title, headBranch, sha, base string) {
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: number, Title: title, State: "open", HeadBranch: headBranch, HeadSHA: sha,
		BaseBranch: base, UpdatedAt: time.Now().UTC(),
	})
}

func TestBaselineRunsNoRules(t *testing.T) {
	f := newFixture(t)
	issue := f.issue(1, "Issue", f.todo, "")
	f.setRule(f.project, "branch_created", f.active, true)
	f.setRule(f.project, "pull_opened", f.active, true)
	f.fake.AddBranch("acme/app", "WR-1-branch", "sha-b")
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.syncOK()
	var baselined *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT baselined_at FROM github_project_repositories WHERE repository_id=$1 AND project_id=$2`, f.repoID, f.project).Scan(&baselined); err != nil || baselined == nil {
		t.Fatalf("baseline missing: %v", err)
	}
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("baseline moved issue to %s", col)
	}
	if f.branchLinks(issue) != 1 || f.pullLinks(issue) != 1 {
		t.Fatalf("baseline did not store links: branches=%d pulls=%d", f.branchLinks(issue), f.pullLinks(issue))
	}
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM github_pull_issues WHERE issue_id=$1`, issue).Scan(&state); err != nil || state != "open" {
		t.Fatalf("baseline state=%q err=%v", state, err)
	}
	if n, _, _, _ := f.history(issue); n != 0 {
		t.Fatalf("baseline recorded %d history rows", n)
	}
}

func TestRuleMovesHistorySprintWatcherDoneAt(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Ship it", f.active, "")
	f.watch(issue)
	var sprintID string
	if err := f.pool.QueryRow(f.ctx, `INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,started_at,baseline_at)
		VALUES ($1,$2,'Sprint 1','active',current_date,current_date+7,'UTC',now(),now()) RETURNING id`, f.ws, f.project).Scan(&sprintID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE issues SET sprint_id=$1 WHERE id=$2`, sprintID, issue); err != nil {
		t.Fatal(err)
	}
	f.setRule(f.project, "pull_merged", f.done, true)
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 7, Title: "WR-1: merge", State: "merged", HeadBranch: "feature/WR-1", HeadSHA: "sha-7",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	if col := f.issueColumn(issue); col != f.done {
		t.Fatalf("issue column = %s, want done", col)
	}
	var doneAt, updatedAt *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT done_at, updated_at FROM issues WHERE id=$1`, issue).Scan(&doneAt, &updatedAt); err != nil {
		t.Fatal(err)
	}
	if doneAt == nil || !doneAt.Equal(*updatedAt) {
		t.Fatalf("done_at=%v updated_at=%v", doneAt, updatedAt)
	}
	n, source, action, actor := f.history(issue)
	if n != 1 || source != "github" || action != "move" || actor != f.admin {
		t.Fatalf("history count=%d source=%q action=%q actor=%q", n, source, action, actor)
	}
	var eventCount int
	var eventSource, eventAction, eventActor string
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*), min(source), min(action), min(actor_id::text)
		FROM sprint_events WHERE issue_id=$1`, issue).Scan(&eventCount, &eventSource, &eventAction, &eventActor); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 || eventSource != "github.move" || eventAction != "complete" || eventActor != f.admin {
		t.Fatalf("sprint event count=%d source=%q action=%q actor=%q", eventCount, eventSource, eventAction, eventActor)
	}
	var notes int
	var kind, recipient, noteActor string
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*), min(kind), min(recipient_id::text), min(actor_id::text)
		FROM notifications WHERE issue_id=$1`, issue).Scan(&notes, &kind, &recipient, &noteActor); err != nil {
		t.Fatal(err)
	}
	if notes != 1 || kind != "moved" || recipient != f.watcher || noteActor != f.admin {
		t.Fatalf("notification count=%d kind=%q recipient=%q actor=%q", notes, kind, recipient, noteActor)
	}
}

func TestEachRuleEventMoves(t *testing.T) {
	t.Run("branch_created", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Branch", f.todo, "")
		f.setRule(f.project, "branch_created", f.active, true)
		f.fake.AddBranch("acme/app", "feature/wr-1-fix", "sha-b")
		f.syncOK()
		if col := f.issueColumn(issue); col != f.active {
			t.Fatalf("column = %s", col)
		}
		n, source, action, actor := f.history(issue)
		if n != 1 || source != "github" || action != "move" || actor != f.admin {
			t.Fatalf("history %d %q %q %q", n, source, action, actor)
		}
		// A repeated sync does not replay the branch event.
		f.syncOK()
		if n, _, _, _ := f.history(issue); n != 1 {
			t.Fatalf("branch replayed: %d", n)
		}
	})
	t.Run("pull_opened", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Open", f.todo, "")
		f.setRule(f.project, "pull_opened", f.active, true)
		f.addOpenPR(1, "WR-1: draft", "feature/WR-1", "sha-1", "main")
		f.syncOK()
		if col := f.issueColumn(issue); col != f.active {
			t.Fatalf("column = %s", col)
		}
		n, source, _, actor := f.history(issue)
		if n != 1 || source != "github" || actor != f.admin {
			t.Fatalf("history %d %q %q", n, source, actor)
		}
	})
	t.Run("pull_closed", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Closed", f.active, "")
		f.addOpenPR(1, "WR-1: close", "feature/WR-1", "sha-1", "main")
		f.syncOK()
		f.setRule(f.project, "pull_closed", f.todo, true)
		f.fake.UpsertPull("acme/app", githubtest.Pull{
			Number: 1, Title: "WR-1: close", State: "closed", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
			BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
		})
		f.syncOK()
		if col := f.issueColumn(issue); col != f.todo {
			t.Fatalf("column = %s", col)
		}
		n, source, action, actor := f.history(issue)
		if n != 1 || source != "github" || action != "move" || actor != f.admin {
			t.Fatalf("history %d %q %q %q", n, source, action, actor)
		}
	})
}

func TestDisabledRuleDoesNotReplay(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Disabled", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, false)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.syncOK()
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("disabled rule moved issue to %s", col)
	}
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM github_pull_issues WHERE issue_id=$1`, issue).Scan(&state); err != nil || state != "open" {
		t.Fatalf("state = %q err=%v", state, err)
	}
	f.setRule(f.project, "pull_opened", f.active, true)
	f.syncOK()
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("enabled rule replayed history: %s", col)
	}
	if n, _, _, _ := f.history(issue); n != 0 {
		t.Fatalf("history rows = %d", n)
	}
}

func TestBranchEventGuards(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	activeIssue := f.issue(1, "Active", f.active, "")
	doneIssue := f.issue(2, "Done", f.done, "")
	epic := f.issue(3, "Epic", f.todo, "epic")
	f.setRule(f.project, "branch_created", f.todo, true)
	f.fake.AddBranch("acme/app", "WR-1-a", "a")
	f.fake.AddBranch("acme/app", "WR-2-d", "d")
	f.fake.AddBranch("acme/app", "WR-3-e", "e")
	f.syncOK()
	if col := f.issueColumn(activeIssue); col != f.active {
		t.Fatalf("active issue moved to %s", col)
	}
	if col := f.issueColumn(doneIssue); col != f.done {
		t.Fatalf("done issue moved to %s", col)
	}
	if col := f.issueColumn(epic); col != f.todo {
		t.Fatalf("epic moved to %s", col)
	}
	if f.branchLinks(activeIssue) != 1 || f.branchLinks(doneIssue) != 1 {
		t.Fatal("branch links not stored for guarded issues")
	}
}

func TestOpenedAndMergedNeverGoBackwards(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	activeIssue := f.issue(1, "Active", f.active, "")
	doneIssue := f.issue(2, "Done", f.done, "")
	f.setRule(f.project, "pull_opened", f.todo, true)
	f.setRule(f.project, "pull_merged", f.todo, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 2, Title: "WR-2: merged", State: "merged", HeadBranch: "feature/WR-2", HeadSHA: "sha-2",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	if col := f.issueColumn(activeIssue); col != f.active {
		t.Fatalf("active issue moved backwards to %s", col)
	}
	if col := f.issueColumn(doneIssue); col != f.done {
		t.Fatalf("done issue moved to %s", col)
	}
	if n, _, _, _ := f.history(activeIssue); n != 0 {
		t.Fatalf("backward move recorded %d", n)
	}
	if n, _, _, _ := f.history(doneIssue); n != 0 {
		t.Fatalf("done move recorded %d", n)
	}
	// pull_opened must not move a done issue even to a higher-position column.
	f.setRule(f.project, "pull_opened", f.done, true)
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 3, Title: "WR-2: opened", State: "open", HeadBranch: "feature/WR-2b", HeadSHA: "sha-3",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	if col := f.issueColumn(doneIssue); col != f.done {
		t.Fatalf("done issue moved by opened rule to %s", col)
	}
}

func TestMergedIntoNonBaseDoesNothing(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Merged elsewhere", f.active, "")
	f.setRule(f.project, "pull_merged", f.done, true)
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: merged", State: "merged", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
		BaseBranch: "develop", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("non-base merge moved issue to %s", col)
	}
	var state string
	if err := f.pool.QueryRow(f.ctx, `SELECT state FROM github_pull_issues WHERE issue_id=$1`, issue).Scan(&state); err != nil || state != "merged" {
		t.Fatalf("state did not advance: %q %v", state, err)
	}
	// Fixing the base later does not replay the stored merged state.
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_project_repositories SET base_branch='develop' WHERE repository_id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("merged state replayed after base change: %s", col)
	}
}

func TestForkNeverMoves(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Fork", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.setRule(f.project, "pull_merged", f.done, true)
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: from fork", State: "open", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
		BaseBranch: "main", Fork: true, UpdatedAt: time.Now().UTC(),
	})
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 2, Title: "WR-1: merged from fork", State: "merged", HeadBranch: "feature/WR-1m", HeadSHA: "sha-2",
		BaseBranch: "main", Fork: true, UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("fork PR moved issue to %s", col)
	}
	if f.pullLinks(issue) != 2 {
		t.Fatalf("fork links not stored: %d", f.pullLinks(issue))
	}
}

func TestClosedRuleGuards(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Closed guards", f.active, "")
	f.setRule(f.project, "pull_closed", f.todo, true)
	// Another open PR linked to the issue blocks the backward move.
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: close", State: "open", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 2, Title: "WR-1: keep open", State: "open", HeadBranch: "feature/WR-1b", HeadSHA: "sha-2",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: close", State: "closed", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
		BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
	})
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("closed rule ignored other open PR: moved to %s", col)
	}
	// Close the second PR too; an open fork PR from a stranger must not block the move.
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 9, Title: "WR-1: stranger", State: "open", HeadBranch: "WR-1-fork", HeadSHA: "sha-9",
		BaseBranch: "main", Fork: true, UpdatedAt: time.Now().UTC().Add(time.Second),
	})
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 2, Title: "WR-1: keep open", State: "closed", HeadBranch: "feature/WR-1b", HeadSHA: "sha-2",
		BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(2 * time.Second),
	})
	f.syncOK()
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("closed rule did not move active issue: %s", col)
	}
	// Current category must be active.
	todoIssue := f.issue(2, "Todo", f.todo, "")
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 3, Title: "WR-2: closed", State: "open", HeadBranch: "feature/WR-2", HeadSHA: "sha-3",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 3, Title: "WR-2: closed", State: "closed", HeadBranch: "feature/WR-2", HeadSHA: "sha-3",
		BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
	})
	f.syncOK()
	if col := f.issueColumn(todoIssue); col != f.todo {
		t.Fatalf("closed rule moved todo issue: %s", col)
	}
	// Done work is never moved.
	doneIssue := f.issue(3, "Done", f.done, "")
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 4, Title: "WR-3: closed", State: "open", HeadBranch: "feature/WR-3", HeadSHA: "sha-4",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 4, Title: "WR-3: closed", State: "closed", HeadBranch: "feature/WR-3", HeadSHA: "sha-4",
		BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
	})
	f.syncOK()
	if col := f.issueColumn(doneIssue); col != f.done {
		t.Fatalf("closed rule moved done issue: %s", col)
	}
}

func TestRepeatedAndConcurrentSyncMovesOnce(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Concurrent", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.syncOK()
	f.syncOK()
	if n, _, _, _ := f.history(issue); n != 1 {
		t.Fatalf("repeated sync moved %d times", n)
	}
	issue2 := f.issue(2, "Concurrent 2", f.todo, "")
	f.addOpenPR(2, "WR-2: open", "feature/WR-2", "sha-2", "main")
	f.syncDue()
	// Slow the fetch so both workers overlap.
	f.fake.SetHook(githubtest.RouteBranches, func() { time.Sleep(100 * time.Millisecond) })
	defer f.fake.SetHook(githubtest.RouteBranches, nil)
	var wg sync.WaitGroup
	results := make([]bool, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.svc.syncOne(f.ctx)
		}(i)
	}
	wg.Wait()
	for i := range 2 {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
	}
	if !results[0] && !results[1] {
		t.Fatal("no worker claimed the sync")
	}
	if col := f.issueColumn(issue2); col != f.active {
		t.Fatalf("issue2 column = %s", col)
	}
	if n, _, _, _ := f.history(issue2); n != 1 {
		t.Fatalf("concurrent sync moved %d times", n)
	}
}

func TestReopenedPRAndTitleEdits(t *testing.T) {
	t.Run("reopened", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Reopen", f.todo, "")
		f.fake.UpsertPull("acme/app", githubtest.Pull{
			Number: 1, Title: "WR-1: pr", State: "closed", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
			BaseBranch: "main", UpdatedAt: time.Now().UTC(),
		})
		f.syncOK()
		f.setRule(f.project, "pull_opened", f.active, true)
		f.fake.UpsertPull("acme/app", githubtest.Pull{
			Number: 1, Title: "WR-1: pr", State: "open", HeadBranch: "feature/WR-1", HeadSHA: "sha-1",
			BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
		})
		f.syncOK()
		if col := f.issueColumn(issue); col != f.active {
			t.Fatalf("reopened PR did not move issue: %s", col)
		}
	})
	t.Run("title edits", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Title", f.todo, "")
		f.setRule(f.project, "pull_opened", f.active, true)
		f.addOpenPR(1, "no key here", "feature/no-key", "sha-1", "main")
		f.syncOK()
		if f.pullLinks(issue) != 0 {
			t.Fatal("unmatched PR linked")
		}
		f.fake.UpsertPull("acme/app", githubtest.Pull{
			Number: 1, Title: "WR-1: added key", State: "open", HeadBranch: "feature/no-key", HeadSHA: "sha-1",
			BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(time.Second),
		})
		f.syncOK()
		if f.pullLinks(issue) != 1 {
			t.Fatal("title edit did not add link")
		}
		if col := f.issueColumn(issue); col != f.active {
			t.Fatalf("added key did not run opened rule: %s", col)
		}
		f.fake.UpsertPull("acme/app", githubtest.Pull{
			Number: 1, Title: "key removed", State: "open", HeadBranch: "feature/no-key", HeadSHA: "sha-1",
			BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(2 * time.Second),
		})
		f.syncOK()
		if f.pullLinks(issue) != 0 {
			t.Fatal("title edit did not remove link")
		}
	})
}

func TestBranchDeletionIssueDeletedColumnDeletedPrivateProject(t *testing.T) {
	t.Run("branch deletion", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Branch delete", f.todo, "")
		f.fake.AddBranch("acme/app", "WR-1-branch", "sha-b")
		f.syncOK()
		if f.branchLinks(issue) != 1 {
			t.Fatal("branch link missing")
		}
		f.fake.DeleteBranch("acme/app", "WR-1-branch")
		f.syncOK()
		var branches int
		if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_branches WHERE repository_id=$1 AND name='WR-1-branch'`, f.repoID).Scan(&branches); err != nil || branches != 0 {
			t.Fatalf("branch not deleted: %d %v", branches, err)
		}
		if f.branchLinks(issue) != 0 {
			t.Fatal("branch link not cascaded")
		}
	})
	t.Run("issue deleted", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Deleted issue", f.todo, "")
		if _, err := f.pool.Exec(f.ctx, `UPDATE issues SET deleted_at=now() WHERE id=$1`, issue); err != nil {
			t.Fatal(err)
		}
		f.setRule(f.project, "branch_created", f.active, true)
		f.setRule(f.project, "pull_opened", f.active, true)
		f.fake.AddBranch("acme/app", "WR-1-branch", "sha-b")
		f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
		f.syncOK()
		if !f.issueDeleted(issue) {
			t.Fatal("issue unexpectedly restored")
		}
		if col := f.issueColumn(issue); col != f.todo {
			t.Fatalf("deleted issue moved to %s", col)
		}
		// The links are kept so that restoring the issue does not replay these events.
		if f.branchLinks(issue) != 1 || f.pullLinks(issue) != 1 {
			t.Fatalf("links for deleted issue: %d %d", f.branchLinks(issue), f.pullLinks(issue))
		}
	})
	t.Run("column deleted", func(t *testing.T) {
		f := newFixture(t)
		f.baseline()
		issue := f.issue(1, "Column gone", f.todo, "")
		extra := f.column(f.project, "Temp", "active", 3)
		f.setRule(f.project, "branch_created", extra, true)
		if _, err := f.pool.Exec(f.ctx, `DELETE FROM columns WHERE id=$1`, extra); err != nil {
			t.Fatal(err)
		}
		f.fake.AddBranch("acme/app", "WR-1-branch", "sha-b")
		f.syncOK()
		if col := f.issueColumn(issue); col != f.todo {
			t.Fatalf("deleted rule column moved issue to %s", col)
		}
		var rules int
		if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_rules WHERE project_id=$1 AND event='branch_created'`, f.project).Scan(&rules); err != nil || rules != 0 {
			t.Fatalf("rule not cascaded: %d %v", rules, err)
		}
	})
	t.Run("private project", func(t *testing.T) {
		f := newFixtureVisibility(t, "private")
		f.baseline()
		issue := f.issue(1, "Private", f.todo, "")
		f.watch(issue)
		f.setRule(f.project, "pull_opened", f.active, true)
		f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
		f.syncOK()
		if col := f.issueColumn(issue); col != f.active {
			t.Fatalf("private project issue not moved: %s", col)
		}
		if n, source, _, _ := f.history(issue); n != 1 || source != "github" {
			t.Fatalf("private project history %d %q", n, source)
		}
	})
}

func TestRelinkedRepositoryDiscardsFetch(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Relink", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	otherProject, _, _, _ := f.projectWithKey("OT")
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.fake.SetHook(githubtest.RoutePulls, func() {
		once.Do(func() { close(entered) })
		<-release
	})
	defer f.fake.SetHook(githubtest.RoutePulls, nil)
	f.syncDue()
	done := make(chan error, 1)
	go func() {
		_, err := f.svc.syncOne(f.ctx)
		done <- err
	}()
	<-entered
	// Simulate a relink to another project while the fetch is in flight.
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM github_project_repositories WHERE repository_id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	f.link(otherProject, "main")
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET requested_at=statement_timestamp() WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("stale sync returned error: %v", err)
	}
	var project string
	var pulls, branches int
	if err := f.pool.QueryRow(f.ctx, `SELECT project_id::text,
		(SELECT count(*) FROM github_pulls WHERE repository_id=$1),
		(SELECT count(*) FROM github_branches WHERE repository_id=$1) FROM github_project_repositories
		WHERE repository_id=$1 AND baselined_at IS NULL`, f.repoID).
		Scan(&project, &pulls, &branches); err != nil {
		t.Fatal(err)
	}
	if project != otherProject || pulls != 0 || branches != 0 {
		t.Fatalf("stale results written: project=%s pulls=%d branches=%d", project, pulls, branches)
	}
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("stale fetch moved issue to %s", col)
	}
	if n, _, _, _ := f.history(issue); n != 0 {
		t.Fatalf("stale fetch wrote history %d", n)
	}
	// The stale worker released its lease so the new project can sync now.
	var leased, requested *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT leased_until, requested_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&leased, &requested); err != nil {
		t.Fatal(err)
	}
	if leased != nil || requested == nil {
		t.Fatalf("the new link does not sync next: leased=%v requested=%v", leased, requested)
	}
	f.fake.SetHook(githubtest.RoutePulls, nil)
	f.syncOK()
	f.project = otherProject
	var baselined *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT baselined_at FROM github_project_repositories WHERE repository_id=$1 AND project_id=$2`, f.repoID, f.project).Scan(&baselined); err != nil || baselined == nil {
		t.Fatal("the new link has no baseline", err)
	}
}

func TestExpiredLeaseFencing(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Lease", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.fake.SetHook(githubtest.RoutePulls, func() {
		once.Do(func() { close(entered) })
		<-release
	})
	defer f.fake.SetHook(githubtest.RoutePulls, nil)
	f.syncDue()
	done := make(chan error, 1)
	go func() {
		_, err := f.svc.syncOne(f.ctx)
		done <- err
	}()
	<-entered
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET leased_until=statement_timestamp()-interval '1 second' WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, errLeaseLost) {
		t.Fatalf("expired sync error: %v", err)
	}
	// It must wait before the next try instead of starting again at once.
	if worked, err := f.svc.syncOne(f.ctx); worked || err != nil {
		t.Fatalf("expired sync restarted at once: worked=%v err=%v", worked, err)
	}
	var pulls, links int
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM github_pulls WHERE repository_id=$1),
		(SELECT count(*) FROM github_pull_issues WHERE repository_id=$1)`, f.repoID).Scan(&pulls, &links); err != nil {
		t.Fatal(err)
	}
	if pulls != 0 || links != 0 {
		t.Fatalf("expired lease wrote pulls=%d links=%d", pulls, links)
	}
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("expired lease moved issue to %s", col)
	}
	if n, _, _, _ := f.history(issue); n != 0 {
		t.Fatalf("expired lease wrote history %d", n)
	}
}

func TestRateLimitAndErrorBackoff(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Backoff", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")

	f.fake.FailNext(githubtest.RoutePulls, 429, "120")
	f.syncDue()
	worked, err := f.svc.syncOne(f.ctx)
	if !worked || err == nil {
		t.Fatalf("rate limit sync worked=%v err=%v", worked, err)
	}
	var code string
	var leased *time.Time
	var due time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code, leased_until, sync_due_at FROM github_repositories WHERE id=$1`, f.repoID).
		Scan(&code, &leased, &due); err != nil {
		t.Fatal(err)
	}
	// A webhook during the wait must not start the sync early.
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET requested_at=statement_timestamp() WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	if worked, err := f.svc.syncOne(f.ctx); worked || err != nil {
		t.Fatalf("webhook bypassed the rate limit: worked=%v err=%v", worked, err)
	}
	if code != "rate_limited" || leased != nil || due.Before(time.Now().Add(100*time.Second)) {
		t.Fatalf("rate limit backoff code=%q leased=%v due=%v", code, leased, due)
	}
	// Data fetched before the failed request is not applied.
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("failed sync moved issue to %s", col)
	}
	// Retry after clearing the failure succeeds.
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("retry did not move issue: %s", col)
	}
	var cleared string
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code FROM github_repositories WHERE id=$1`, f.repoID).Scan(&cleared); err != nil || cleared != "" {
		t.Fatalf("error_code not cleared: %q %v", cleared, err)
	}

	// Generic 5xx backoff.
	issue2 := f.issue(2, "Error", f.todo, "")
	f.fake.AddBranch("acme/app", "WR-2-kept", "sha-kept")
	f.syncOK()
	f.fake.FailNext(githubtest.RouteBranches, 500, "")
	f.syncDue()
	worked, err = f.svc.syncOne(f.ctx)
	if !worked || err == nil {
		t.Fatalf("500 sync worked=%v err=%v", worked, err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code, leased_until, sync_due_at FROM github_repositories WHERE id=$1`, f.repoID).
		Scan(&code, &leased, &due); err != nil {
		t.Fatal(err)
	}
	if code != "unavailable" || leased != nil || !due.After(time.Now()) {
		t.Fatalf("error backoff code=%q leased=%v due=%v", code, leased, due)
	}
	if col := f.issueColumn(issue2); col != f.todo {
		t.Fatalf("error sync moved issue to %s", col)
	}
	// Existing data is kept on failure.
	var branches int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_branches WHERE repository_id=$1`, f.repoID).Scan(&branches); err != nil || branches == 0 {
		t.Fatalf("branches lost on failure: %d %v", branches, err)
	}
	f.syncOK()
	if col := f.issueColumn(issue2); col != f.todo {
		t.Fatalf("issue2 moved unexpectedly: %s", col)
	}
}

func TestETag304KeepsData(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "ETag", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.fake.AddBranch("acme/app", "WR-1-branch", "sha-b")
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("initial sync did not move issue: %s", col)
	}
	var etagBranches, etagPulls string
	if err := f.pool.QueryRow(f.ctx, `SELECT branches_etag, pulls_etag FROM github_repositories WHERE id=$1`, f.repoID).
		Scan(&etagBranches, &etagPulls); err != nil {
		t.Fatal(err)
	}
	if etagBranches == "" || etagPulls == "" {
		t.Fatalf("etags not stored: %q %q", etagBranches, etagPulls)
	}
	f.fake.ResetCalls()
	f.syncOK()
	if f.fake.Calls(githubtest.RouteChecks) != 0 || f.fake.Calls(githubtest.RouteStatuses) != 0 {
		t.Fatalf("304 sync rechecked PRs: checks=%d statuses=%d", f.fake.Calls(githubtest.RouteChecks), f.fake.Calls(githubtest.RouteStatuses))
	}
	var branches, pulls, links int
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM github_branches WHERE repository_id=$1),
		(SELECT count(*) FROM github_pulls WHERE repository_id=$1),
		(SELECT count(*) FROM github_pull_issues WHERE repository_id=$1)`, f.repoID).Scan(&branches, &pulls, &links); err != nil {
		t.Fatal(err)
	}
	if branches != 1 || pulls != 1 || links != 1 {
		t.Fatalf("304 lost data: branches=%d pulls=%d links=%d", branches, pulls, links)
	}
	var etagBranches2, etagPulls2 string
	if err := f.pool.QueryRow(f.ctx, `SELECT branches_etag, pulls_etag FROM github_repositories WHERE id=$1`, f.repoID).
		Scan(&etagBranches2, &etagPulls2); err != nil {
		t.Fatal(err)
	}
	if etagBranches2 != etagBranches || etagPulls2 != etagPulls {
		t.Fatal("304 cleared etags")
	}
}

func TestWebhookRequestedDuringSyncIsNotLost(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Webhook", f.todo, "")
	f.setRule(f.project, "branch_created", f.active, true)
	f.fake.AddBranch("acme/app", "WR-1-first", "sha-a")
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.fake.SetHook(githubtest.RoutePulls, func() {
		once.Do(func() { close(entered) })
		<-release
	})
	defer f.fake.SetHook(githubtest.RoutePulls, nil)
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET requested_at=statement_timestamp() - interval '2 seconds',
		sync_due_at=statement_timestamp(), leased_until=NULL WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	var claimedRequested time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT requested_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&claimedRequested); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.svc.syncOne(f.ctx)
		done <- err
	}()
	<-entered
	// A webhook arrives during the fetch with a newer requested_at.
	newRequested := time.Now().UTC().Add(2 * time.Second)
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET requested_at=$2 WHERE id=$1`, f.repoID, newRequested); err != nil {
		t.Fatal(err)
	}
	f.fake.AddBranch("acme/app", "WR-1-second", "sha-b")
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first sync: %v", err)
	}
	var stored *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT requested_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == nil || !stored.Equal(newRequested) {
		t.Fatalf("new requested_at was lost: got %v want %v", stored, newRequested)
	}
	// Once synced_at is older than 10s the preserved request is claimable
	// even though the regular sync_due_at is still in the future.
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET synced_at=statement_timestamp()-interval '11 seconds' WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	worked, err := f.svc.syncOne(f.ctx)
	if err != nil || !worked {
		t.Fatalf("second sync worked=%v err=%v", worked, err)
	}
	var second int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM github_branches WHERE repository_id=$1 AND name='WR-1-second'`, f.repoID).Scan(&second); err != nil || second != 1 {
		t.Fatalf("preserved request did not fetch new data: %d %v", second, err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT requested_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&stored); err != nil || stored != nil {
		t.Fatalf("requested_at not cleared after second sync: %v %v", stored, err)
	}
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("issue column = %s", col)
	}
}

func TestStoreCreatedBranchRunsOnce(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Manual branch", f.todo, "")
	f.setRule(f.project, "branch_created", f.active, true)
	branch := Branch{Name: "feature/WR-1-manual", URL: "https://github.com/acme/app/tree/feature/WR-1-manual", SHA: "sha"}
	err := changeRunSystem(f, func(ctx context.Context, tx *change.Tx) error {
		return StoreCreatedBranch(ctx, tx, f.repoID, branch, issue)
	})
	if err != nil {
		t.Fatal(err)
	}
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("column = %s", col)
	}
	n, source, _, actor := f.history(issue)
	if n != 1 || source != "github" || actor != f.admin {
		t.Fatalf("history %d %q %q", n, source, actor)
	}
	// Re-storing the same link does not replay branch_created.
	err = changeRunSystem(f, func(ctx context.Context, tx *change.Tx) error {
		return StoreCreatedBranch(ctx, tx, f.repoID, branch, issue)
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, _, _, _ := f.history(issue); n != 1 {
		t.Fatalf("duplicate link replayed branch_created: %d", n)
	}
	if f.branchLinks(issue) != 1 {
		t.Fatalf("branch links = %d", f.branchLinks(issue))
	}
}

func changeRunSystem(f *fixture, apply func(context.Context, *change.Tx) error) error {
	changed := false
	err := change.RunSystem(f.ctx, f.pool, f.ws, f.admin, f.project, func(ctx context.Context, tx *change.Tx) (bool, error) {
		if err := apply(ctx, tx); err != nil {
			return false, err
		}
		return changed, nil
	})
	return err
}

var _ = errors.Is

func TestSyncDueIntervalWithWebhookDelivery(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	checkDue := func(wantMin, wantMax time.Duration) {
		t.Helper()
		var due time.Time
		if err := f.pool.QueryRow(f.ctx, `SELECT sync_due_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&due); err != nil {
			t.Fatal(err)
		}
		delta := time.Until(due)
		if delta < wantMin || delta > wantMax {
			t.Fatalf("sync_due_at in %v, want between %v and %v", delta, wantMin, wantMax)
		}
	}
	checkDue(50*time.Second, 70*time.Second)
	secret, err := Seal(f.ws, "webhook-secret", "hook")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_connections SET webhook_secret_ciphertext=$2, last_delivery_at=now() WHERE workspace_id=$1`, f.ws, secret); err != nil {
		t.Fatal(err)
	}
	f.syncOK()
	checkDue(9*time.Minute, 11*time.Minute)
}

func TestRefreshConnectionMarksMissingAndBackoff(t *testing.T) {
	f := newFixture(t)
	f.fake.RemoveRepository("acme/app")
	if err := f.svc.RefreshConnection(f.ctx, f.ws); err != nil {
		t.Fatal(err)
	}
	var available bool
	if err := f.pool.QueryRow(f.ctx, `SELECT available FROM github_repositories WHERE id=$1`, f.repoID).Scan(&available); err != nil || available {
		t.Fatalf("missing repository still available: %v %v", available, err)
	}
	f.fake.AddRepository(101, f.repoExt, "acme/app", "main")
	f.fake.FailNext(githubtest.RouteApp, 500, "")
	err := f.svc.RefreshConnection(f.ctx, f.ws)
	if err == nil {
		t.Fatal("expected refresh error")
	}
	var code string
	var leased *time.Time
	var due time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code, leased_until, sync_due_at FROM github_connections WHERE workspace_id=$1`, f.ws).
		Scan(&code, &leased, &due); err != nil {
		t.Fatal(err)
	}
	if code != "unavailable" || leased != nil || !due.After(time.Now()) {
		t.Fatalf("refresh backoff code=%q leased=%v due=%v", code, leased, due)
	}
	if err := f.svc.RefreshConnection(f.ctx, f.ws); err != nil {
		t.Fatalf("refresh retry: %v", err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT available FROM github_repositories WHERE id=$1`, f.repoID).Scan(&available); err != nil || !available {
		t.Fatalf("repository not restored: %v %v", available, err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code FROM github_connections WHERE workspace_id=$1`, f.ws).Scan(&code); err != nil || code != "" {
		t.Fatalf("connection error_code not cleared: %q %v", code, err)
	}
}

func TestWorkerRunDrainsAndCleansDeliveries(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Worker", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO github_deliveries(workspace_id,delivery_id,received_at)
		VALUES ($1,'old',now()-interval '8 days'),($1,'new',now())`, f.ws); err != nil {
		t.Fatal(err)
	}
	f.syncDue()
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		f.svc.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f.issueColumn(issue) == f.active {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("worker did not move issue: %s", col)
	}
	var oldCount, newCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE delivery_id='old'),
		count(*) FILTER (WHERE delivery_id='new') FROM github_deliveries`).Scan(&oldCount, &newCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 0 || newCount != 1 {
		t.Fatalf("delivery cleanup old=%d new=%d", oldCount, newCount)
	}
}

func TestBackoffCountsOnlyConsecutiveFailures(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET attempts=5000 WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	wait := func(low, high time.Duration) {
		t.Helper()
		f.fake.FailNext(githubtest.RouteBranches, 500, "")
		f.syncDue()
		if _, err := f.svc.syncOne(f.ctx); err == nil {
			t.Fatal("expected a failed sync")
		}
		var due time.Time
		if err := f.pool.QueryRow(f.ctx, `SELECT sync_due_at FROM github_repositories WHERE id=$1`, f.repoID).Scan(&due); err != nil {
			t.Fatal(err)
		}
		if d := time.Until(due); d < low || d > high {
			t.Fatalf("backoff %s, want %s to %s", d, low, high)
		}
	}
	wait(50*time.Second, 61*time.Second)
	wait(110*time.Second, 121*time.Second)
	// A webhook must not bypass the back-off of a failing repository.
	if _, err := f.pool.Exec(f.ctx, `UPDATE github_repositories SET requested_at=statement_timestamp(), synced_at=NULL WHERE id=$1`, f.repoID); err != nil {
		t.Fatal(err)
	}
	if worked, err := f.svc.syncOne(f.ctx); worked || err != nil {
		t.Fatalf("requested sync ran during back-off: %v %v", worked, err)
	}
	f.syncDue()
	f.syncOK()
	wait(50*time.Second, 61*time.Second)
}

func TestMissingCommitDoesNotStopSync(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Checks", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-gone", "main")
	f.fake.FailNext(githubtest.RouteChecks, 404, "")
	f.syncOK()
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("issue stayed in %s", col)
	}
}

func TestUnlinkedBranchesAreNotStored(t *testing.T) {
	f := newFixture(t)
	f.issue(1, "Linked", f.todo, "")
	f.fake.AddBranch("acme/app", "WR-1-yes", "a")
	f.fake.AddBranch("acme/app", "chore/none", "b")
	f.baseline()
	var names []string
	if err := f.pool.QueryRow(f.ctx, `SELECT array_agg(name) FROM github_branches WHERE repository_id=$1`, f.repoID).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "WR-1-yes" {
		t.Fatalf("stored branches: %v", names)
	}
}

func TestIssueCreatedAfterItsCodeIsLinkedWithoutMoving(t *testing.T) {
	f := newFixture(t)
	f.fake.AddBranch("acme/app", "WR-1-early", "sha-1")
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: early", State: "merged", HeadBranch: "WR-1-early", HeadSHA: "sha-1",
		BaseBranch: "main", UpdatedAt: time.Now().UTC().Add(-time.Hour),
	})
	f.baseline()
	f.setRule(f.project, "branch_created", f.active, true)
	f.setRule(f.project, "pull_merged", f.done, true)
	f.syncOK()
	issue := f.issue(1, "Late issue", f.todo, "")
	f.syncOK()
	links := func() (branches, pulls int) {
		if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM github_branch_issues WHERE issue_id=$1),
			(SELECT count(*) FROM github_pull_issues WHERE issue_id=$1)`, issue).Scan(&branches, &pulls); err != nil {
			t.Fatal(err)
		}
		return
	}
	if b, p := links(); b != 1 || p != 1 {
		t.Fatalf("late issue links: branches=%d pulls=%d", b, p)
	}
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("old code moved a new issue to %s", col)
	}

	// Links survive delete and restore, and restoring replays nothing.
	exec := func(query string) {
		if _, err := f.pool.Exec(f.ctx, query, issue); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`)
	f.fake.UpsertPull("acme/app", githubtest.Pull{
		Number: 1, Title: "WR-1: early!", State: "merged", HeadBranch: "WR-1-early", HeadSHA: "sha-1",
		BaseBranch: "main", UpdatedAt: time.Now().UTC(),
	})
	f.syncOK()
	exec(`UPDATE issues SET deleted_at=NULL WHERE id=$1`)
	f.syncOK()
	if b, p := links(); b != 1 || p != 1 {
		t.Fatalf("restored issue links: branches=%d pulls=%d", b, p)
	}
	if col := f.issueColumn(issue); col != f.todo {
		t.Fatalf("restoring replayed an old event: %s", col)
	}
}

func TestLongBranchAndFailedChecksKeepOtherData(t *testing.T) {
	f := newFixture(t)
	f.baseline()
	issue := f.issue(1, "Data", f.todo, "")
	f.setRule(f.project, "pull_opened", f.active, true)
	f.fake.AddBranch("acme/app", "WR-1-"+strings.Repeat("a", 252), "sha-1")
	f.addOpenPR(1, "WR-1: open", "feature/WR-1", "sha-1", "main")
	f.fake.FailNext(githubtest.RouteChecks, 500, "")
	f.syncDue()
	if worked, err := f.svc.syncOne(f.ctx); !worked || err == nil {
		t.Fatalf("failed checks were not reported: worked=%v err=%v", worked, err)
	}
	if col := f.issueColumn(issue); col != f.active {
		t.Fatalf("failed checks held back the pull request: %s", col)
	}
	var code string
	if err := f.pool.QueryRow(f.ctx, `SELECT error_code FROM github_repositories WHERE id=$1`, f.repoID).Scan(&code); err != nil || code != "unavailable" {
		t.Fatalf("error code %q %v", code, err)
	}
	f.syncOK()
}

func TestRepositoriesReadsEveryInstallationPage(t *testing.T) {
	f := newFixture(t)
	for i := range int64(120) {
		f.fake.AddInstallation(5000+i, true)
	}
	f.fake.AddInstallation(6000, false)
	f.fake.AddRepository(6000, 9999, "acme/last", "main")
	client, err := f.svc.Client(f.ctx, f.pool, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	repos, err := client.Repositories(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range repos {
		if repo.FullName == "acme/last" {
			return
		}
	}
	t.Fatalf("second installation page missing: %+v", repos)
}

// sharedProject is one project's side of a repository shared by several.
type sharedProject struct {
	id, todo, active, done, issue string
}

func (f *fixture) share(key, base string) sharedProject {
	f.t.Helper()
	var p sharedProject
	p.id, p.todo, p.active, p.done = f.projectWithKey(key)
	f.link(p.id, base)
	first := f.project
	f.project = p.id
	p.issue = f.issue(1, "Shared", p.todo, "")
	f.project = first
	return p
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestSharedRepositoryReadsOnceAndAppliesPerProject(t *testing.T) {
	f := newFixture(t)
	issue := f.issue(1, "First", f.todo, "")
	other := f.share("OT", "develop")
	f.baseline()
	for _, p := range []sharedProject{{id: f.project, done: f.done, active: f.active}, other} {
		f.setRule(p.id, "pull_opened", p.active, true)
		f.setRule(p.id, "pull_merged", p.done, true)
	}
	f.fake.AddBranch("acme/app", "WR-1-OT-1-both", "sha-b")
	f.addOpenPR(1, "WR-1 and OT-1", "WR-1-OT-1-both", "sha-1", "develop")
	f.addOpenPR(2, "OT-1: only", "OT-1-only", "sha-2", "main")
	f.fake.ResetCalls()
	f.syncOK()
	for route, want := range map[string]int{githubtest.RouteBranches: 1, githubtest.RoutePulls: 1, githubtest.RouteChecks: 2} {
		if got := f.fake.Calls(route); got != want {
			t.Fatalf("%s was read %d times, want %d", route, got, want)
		}
	}
	if f.issueColumn(issue) != f.active || f.issueColumn(other.issue) != other.active {
		t.Fatal("a rule did not run in both projects")
	}
	if f.branchLinks(issue) != 1 || f.branchLinks(other.issue) != 1 || f.pullLinks(issue) != 1 || f.pullLinks(other.issue) != 2 {
		t.Fatal("wrong links")
	}
	if n := f.count(`SELECT count(*) FROM github_pulls WHERE repository_id=$1 AND number=1 AND checked_sha='sha-1' AND checked_at IS NOT NULL`, f.repoID); n != 2 {
		t.Fatalf("checks were stored for %d projects", n)
	}
	// Merged into develop: only the project with that base branch is done.
	f.fake.UpsertPull("acme/app", githubtest.Pull{Number: 1, Title: "WR-1 and OT-1", State: "merged", HeadBranch: "WR-1-OT-1-both",
		HeadSHA: "sha-1", BaseBranch: "develop", UpdatedAt: time.Now().UTC().Add(time.Second)})
	f.syncOK()
	if f.issueColumn(issue) != f.active || f.issueColumn(other.issue) != other.done {
		t.Fatalf("base branches were mixed up: %s %s", f.issueColumn(issue), f.issueColumn(other.issue))
	}
}

func TestLinkingAnotherProjectKeepsTheFirst(t *testing.T) {
	f := newFixture(t)
	issue := f.issue(1, "First", f.todo, "")
	f.baseline()
	f.setRule(f.project, "branch_created", f.active, true)
	f.setRule(f.project, "pull_opened", f.active, true)
	f.fake.AddBranch("acme/app", "WR-1-OT-1-both", "sha-b")
	f.addOpenPR(1, "WR-1 and OT-1", "WR-1-OT-1-both", "sha-1", "main")
	f.syncOK()
	history, _, _, _ := f.history(issue)
	if _, err := f.pool.Exec(f.ctx, `UPDATE issues SET column_id=$2 WHERE id=$1`, issue, f.todo); err != nil {
		t.Fatal(err)
	}
	other := f.share("OT", "main")
	f.setRule(other.id, "branch_created", other.active, true)
	f.setRule(other.id, "pull_opened", other.active, true)
	// Nothing changed on GitHub, but the new project still has to see it all.
	f.syncOK()
	if n, _, _, _ := f.history(issue); n != history || f.issueColumn(issue) != f.todo {
		t.Fatal("linking another project ran the first one's rules again")
	}
	if n, _, _, _ := f.history(other.issue); n != 0 || f.issueColumn(other.issue) != other.todo {
		t.Fatal("the baseline of the new project ran its rules")
	}
	if f.branchLinks(other.issue) != 1 || f.pullLinks(other.issue) != 1 {
		t.Fatal("the new project did not find the existing code")
	}
	f.fake.ResetCalls()
	f.syncOK()
	if n := f.fake.Calls(githubtest.RouteBranches); n != 1 {
		t.Fatalf("a settled repository read its branches %d times", n)
	}
}

func TestOneProjectCannotHoldBackTheOthers(t *testing.T) {
	f := newFixture(t)
	issue := f.issue(1, "First", f.todo, "")
	other := f.share("OT", "main")
	f.baseline()
	broken, healthy := issue, other.issue
	if f.project > other.id {
		broken, healthy = healthy, broken
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// The project whose turn comes first fails.
	exec(`ALTER TABLE github_branch_issues ADD CONSTRAINT broken CHECK (issue_id<>'` + broken + `')`)
	f.fake.AddBranch("acme/app", "WR-1-OT-1-both", "sha-b")
	f.syncDue()
	if _, err := f.svc.syncOne(f.ctx); err == nil {
		t.Fatal("the failure was not reported")
	}
	if f.branchLinks(broken) != 0 || f.branchLinks(healthy) != 1 {
		t.Fatal("the healthy project was held back")
	}
	exec(`ALTER TABLE github_branch_issues DROP CONSTRAINT broken`)
	f.syncOK()
	if f.branchLinks(broken) != 1 || f.branchLinks(healthy) != 1 {
		t.Fatal("the retry did not catch up")
	}
}

func TestUnlinkDuringSyncLeavesTheOtherProject(t *testing.T) {
	f := newFixture(t)
	issue := f.issue(1, "First", f.todo, "")
	other := f.share("OT", "main")
	f.baseline()
	f.fake.AddBranch("acme/app", "WR-1-OT-1-both", "sha-b")
	var once sync.Once
	f.fake.SetHook(githubtest.RoutePulls, func() {
		once.Do(func() {
			// Unlinked and linked again: the running sync read too little for it.
			_, err := f.pool.Exec(f.ctx, `DELETE FROM github_project_repositories WHERE project_id=$1`, other.id)
			if err == nil {
				_, err = f.pool.Exec(f.ctx, `INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
					VALUES ($1,$2,$3,'main')`, f.ws, other.id, f.repoID)
			}
			if err != nil {
				t.Error(err)
			}
		})
	})
	f.syncOK()
	if f.branchLinks(issue) != 1 || f.branchLinks(other.issue) != 0 ||
		f.count(`SELECT count(*) FROM github_project_repositories WHERE project_id=$1 AND baselined_at IS NULL`, other.id) != 1 {
		t.Fatal("the running sync wrote into the new link")
	}
	f.syncOK()
	if f.branchLinks(other.issue) != 1 {
		t.Fatal("the new link did not catch up")
	}
}
