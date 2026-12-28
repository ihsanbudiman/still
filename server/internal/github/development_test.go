package github

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"still/internal/api"
	"still/internal/github/githubtest"
)

func TestRouteSuggestedBranch(t *testing.T) {
	for _, tc := range []struct {
		key, title string
		number     int64
		want       string
	}{
		{"APP", "Fix login timeout bug now please", 12, "APP-12-fix-login-timeout-bug"},
		{"APP", "修复登录", 12, "APP-12"},
		{"APP", "", 12, "APP-12"},
		{"APP", "Add 2FA login", 12, "APP-12-add-2fa-login"},
		{"APP", "Hello, world!! Again", 12, "APP-12-hello-world-again"},
	} {
		if got := routeSuggestedBranch(tc.key, tc.number, tc.title); got != tc.want {
			t.Errorf("%q -> %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestRouteIssueDevelopmentView(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	project := s.project("DEV", "workspace", s.viewer)
	repo := s.repoID(9001)
	base := "main"
	routeTestExpect(t, s.send("admin", "PUT", "/admin/github/repositories/"+repo, "link",
		routeTestLinks(1, project.id, base)), 200)
	issueID := s.issue(project, 1, "Fix login timeout bug now please", "task", project.columns[0], s.member)
	s.exec(`INSERT INTO github_branches(project_id,repository_id,name,url)
		VALUES($1,$2,'DEV-1-fix','https://github.example/acme/app/tree/DEV-1-fix')`, project.id, repo)
	s.exec(`INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id)
		VALUES($1,$2,'DEV-1-fix',$3)`, project.id, repo, issueID)
	now := time.Now().UTC()
	for _, pull := range []struct {
		number    int64
		title     string
		state     string
		draft     bool
		updatedAt time.Time
	}{
		{1, "DEV-1 old open", "open", false, now.Add(-time.Hour)},
		{2, "DEV-1 draft", "open", true, now.Add(-30 * time.Minute)},
		{3, "DEV-1 closed", "closed", false, now},
	} {
		s.exec(`INSERT INTO github_pulls(project_id,repository_id,number,title,url,head_branch,base_branch,head_sha,state,draft,fork,updated_at)
			VALUES($1,$2,$3,$4,$8,'DEV-1-head','main',$9,$5,$6,false,$7)`,
			project.id, repo, pull.number, pull.title, pull.state, pull.draft, pull.updatedAt,
			"https://github.example/acme/app/pull/"+strconv.FormatInt(pull.number, 10),
			"sha-"+strconv.FormatInt(pull.number, 10))
		s.exec(`INSERT INTO github_pull_issues(project_id,repository_id,number,issue_id,state)
			VALUES($1,$2,$3,$4,$5)`, project.id, repo, pull.number, issueID, pull.state)
	}

	for _, actor := range []string{"viewer", "member"} {
		view := routeTestDecode[api.IssueDevelopment](t, s.get(actor, "/issues/"+issueID+"/development"), 200)
		if !view.Connected || view.SuggestedBranch != "DEV-1-fix-login-timeout-bug" ||
			len(view.Repositories) != 1 || view.Repositories[0].FullName != "acme/app" ||
			len(view.Branches) != 1 || view.Branches[0].Name != "DEV-1-fix" ||
			view.Branches[0].Repository != "acme/app" || len(view.Pulls) != 3 {
			t.Fatalf("%s: wrong development view: %+v", actor, view)
		}
		if view.Pulls[0].Number != 2 || view.Pulls[0].State != api.GithubPullDraft ||
			view.Pulls[1].Number != 1 || view.Pulls[1].State != api.GithubPullOpen ||
			view.Pulls[2].Number != 3 || view.Pulls[2].State != api.GithubPullStateClosed ||
			view.Pulls[0].Checks != api.GithubChecksNone || view.Pulls[0].Repository != "acme/app" {
			t.Fatalf("%s: wrong pull ordering or state: %+v", actor, view.Pulls)
		}
	}

	// Another visible project with no linked repository is not connected.
	other := s.project("OTH", "workspace", s.viewer)
	otherIssue := s.issue(other, 1, "修复登录", "task", other.columns[0], s.member)
	otherView := routeTestDecode[api.IssueDevelopment](t, s.get("viewer", "/issues/"+otherIssue+"/development"), 200)
	if otherView.Connected || otherView.SuggestedBranch != "OTH-1" || len(otherView.Repositories) != 0 ||
		len(otherView.Branches) != 0 || len(otherView.Pulls) != 0 {
		t.Fatalf("wrong other project view: %+v", otherView)
	}

	// A hidden private project is not found, for members and other admins.
	private := s.project("PRIV", "private", s.viewer)
	privateIssue := s.issue(private, 1, "Private work", "task", private.columns[0], s.viewer)
	routeTestExpect(t, s.get("member", "/issues/"+privateIssue+"/development"), 404)
	routeTestExpect(t, s.get("admin2", "/issues/"+privateIssue+"/development"), 404)
	routeTestExpect(t, s.get("viewer", "/issues/11111111-1111-4111-8111-111111111111/development"), 404)

	// Deleted issues are not found.
	s.exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`, issueID)
	routeTestExpect(t, s.get("viewer", "/issues/"+issueID+"/development"), 404)
}

func TestRouteIssueDevelopmentNotConnected(t *testing.T) {
	s := routeTestSetup(t)
	project := s.project("NC", "workspace", s.viewer)
	issueID := s.issue(project, 1, "No GitHub yet", "task", project.columns[0], s.member)
	view := routeTestDecode[api.IssueDevelopment](t, s.get("viewer", "/issues/"+issueID+"/development"), 200)
	if view.Connected || view.SuggestedBranch != "NC-1-no-github-yet" ||
		len(view.Repositories) != 0 || len(view.Branches) != 0 || len(view.Pulls) != 0 {
		t.Fatalf("wrong not connected development view: %+v", view)
	}
}

func TestRouteIssueBranchCreation(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	project := s.project("BR", "workspace", s.viewer)
	repo := s.repoID(9001)
	base := "main"
	routeTestExpect(t, s.send("admin", "PUT", "/admin/github/repositories/"+repo, "link",
		routeTestLinks(1, project.id, base)), 200)
	issueID := s.issue(project, 1, "Create branch", "task", project.columns[0], s.member)
	epicID := s.issue(project, 2, "Epic work", "epic", project.columns[0], s.member)
	ruleTarget := project.columns[1]
	routeTestExpect(t, s.send("admin", "PUT", "/projects/BR/github/rules", "rules", api.SaveGithubRulesInput{
		ExpectedVersion: 1,
		Rules: []api.GithubRule{
			{Event: api.GithubBranchCreated, ColumnId: &ruleTarget, Enabled: true},
			{Event: api.GithubPullOpened, ColumnId: nil, Enabled: false},
			{Event: api.GithubPullMerged, ColumnId: nil, Enabled: false},
			{Event: api.GithubPullClosed, ColumnId: nil, Enabled: false},
		},
	}), 200)

	routeTestExpect(t, s.send("viewer", "POST", "/issues/"+issueID+"/branches", "viewer-denied",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-viewer"}), 403)
	if s.fake.Calls(githubtest.RouteCreateRef) != 0 {
		t.Fatal("denied request called GitHub")
	}

	badNames := []string{
		"", "bad name", "BR-1..x", "BR-1~x", "BR-1^x", "BR-1:x", "BR-1?x", "BR-1*x",
		"BR-1[x", "BR-1\\x", "/BR-1", "BR-1/", "BR-1//x", ".BR-1", "BR-1/.lock", "BR-1.lock",
		"BR-1.", "BR-1@{x", "@", "BR-2-wrong", "XBR-1", "BR-1a", "BR-10", strings.Repeat("BR-1", 60),
	}
	for i, name := range badNames {
		resp := s.send("member", "POST", "/issues/"+issueID+"/branches", "bad-"+string(rune('a'+i)),
			api.CreateIssueBranchInput{RepositoryId: repo, Name: name})
		if err := routeTestDecode[api.APIError](t, resp, 400); err.Code != "invalid_request" {
			t.Fatalf("name %q: wrong error %+v", name, err)
		}
	}
	if s.fake.Calls(githubtest.RouteCreateRef) != 0 {
		t.Fatal("invalid names called GitHub")
	}
	s.check(`SELECT count(*)=0 FROM github_branches WHERE repository_id=$1`, repo)

	epicResp := s.send("member", "POST", "/issues/"+epicID+"/branches", "epic",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-2-epic"})
	if err := routeTestDecode[api.APIError](t, epicResp, 400); !strings.Contains(err.Message, "Epic") {
		t.Fatalf("wrong epic response: %+v", err)
	}
	if s.fake.Calls(githubtest.RouteCreateRef) != 0 {
		t.Fatal("epic called GitHub")
	}

	s.fake.FailNext(githubtest.RouteCreateRef, 500, "")
	failResp := s.send("member", "POST", "/issues/"+issueID+"/branches", "fail",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-fail"})
	failed := routeTestDecode[api.APIError](t, failResp, 502)
	if failed.Code != "github_error" || failed.Message != Message("unavailable") {
		t.Fatalf("wrong GitHub failure response: %+v", failed)
	}
	s.check(`SELECT count(*)=0 FROM github_branches WHERE repository_id=$1`, repo)
	s.check(`SELECT count(*)=0 FROM idempotency_keys WHERE workspace_id=$1 AND key='fail'`, s.ws)

	create := s.send("member", "POST", "/issues/"+issueID+"/branches", "create",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-first-branch"})
	created := routeTestDecode[api.IssueDevelopment](t, create, 201)
	if len(created.Branches) != 1 || created.Branches[0].Name != "BR-1-first-branch" ||
		created.Branches[0].Repository != "acme/app" || len(created.Pulls) != 0 {
		t.Fatalf("wrong create branch response: %+v", created)
	}
	s.check(`SELECT count(*)=1 FROM github_branches WHERE repository_id=$1 AND name='BR-1-first-branch'`, repo)
	s.check(`SELECT count(*)=1 FROM github_branch_issues WHERE repository_id=$1 AND name='BR-1-first-branch' AND issue_id=$2`, repo, issueID)
	if !strings.Contains(strings.Join(s.fake.BranchNames("acme/app"), ","), "BR-1-first-branch") {
		t.Fatal("GitHub fake did not receive the branch")
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issueID, ruleTarget)
	s.check(`SELECT count(*)=1 FROM issue_history WHERE issue_id=$1 AND source='github' AND action='move' AND actor_id=$2`, issueID, s.admin)

	calls := s.fake.Calls(githubtest.RouteCreateRef)
	replay := routeTestDecode[api.IssueDevelopment](t, s.send("member", "POST", "/issues/"+issueID+"/branches", "create",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-first-branch"}), 201)
	if !reflect.DeepEqual(replay, created) {
		t.Fatalf("replay differs: %+v vs %+v", replay, created)
	}
	if s.fake.Calls(githubtest.RouteCreateRef) != calls {
		t.Fatal("replay called GitHub again")
	}
	s.check(`SELECT count(*)=1 FROM github_branches WHERE repository_id=$1 AND name='BR-1-first-branch'`, repo)
	s.check(`SELECT count(*)=1 FROM github_branch_issues WHERE repository_id=$1 AND name='BR-1-first-branch' AND issue_id=$2`, repo, issueID)
	s.check(`SELECT count(*)=1 FROM issue_history WHERE issue_id=$1 AND source='github' AND action='move'`, issueID)
	reuse := s.send("member", "POST", "/issues/"+issueID+"/branches", "create",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-different"})
	if err := routeTestDecode[api.APIError](t, reuse, 409); err.Code != "idempotency_conflict" {
		t.Fatalf("wrong idempotency reuse: %+v", err)
	}

	s.fake.AddBranch("acme/app", "BR-1-exists", "sha-exists")
	existsResp := s.send("member", "POST", "/issues/"+issueID+"/branches", "exists",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-exists"})
	if err := routeTestDecode[api.APIError](t, existsResp, 409); err.Code != "branch_exists" {
		t.Fatalf("wrong exists response: %+v", err)
	}
	s.check(`SELECT count(*)=0 FROM github_branches WHERE repository_id=$1 AND name='BR-1-exists'`, repo)
	s.check(`SELECT count(*)=0 FROM idempotency_keys WHERE workspace_id=$1 AND key='exists'`, s.ws)

	// An existing branch already linked to this issue is success, and does not
	// run branch_created again even when the issue is back in todo.
	s.fake.AddBranch("acme/app", "BR-1-linked", "sha-linked")
	s.exec(`INSERT INTO github_branches(project_id,repository_id,name,url)
		VALUES($1,$2,'BR-1-linked','https://github.example/acme/app/tree/BR-1-linked')`, project.id, repo)
	s.exec(`INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id)
		VALUES($1,$2,'BR-1-linked',$3)`, project.id, repo, issueID)
	s.exec(`UPDATE issues SET column_id=$2 WHERE id=$1`, issueID, project.columns[0])
	linkedResp := s.send("member", "POST", "/issues/"+issueID+"/branches", "exists-linked",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "BR-1-linked"})
	linked := routeTestDecode[api.IssueDevelopment](t, linkedResp, 201)
	if len(linked.Branches) != 2 {
		t.Fatalf("existing linked branch missing from response: %+v", linked.Branches)
	}
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issueID, project.columns[0])
	s.check(`SELECT count(*)=1 FROM github_branch_issues WHERE repository_id=$1 AND name='BR-1-linked' AND issue_id=$2`, repo, issueID)

	// Case-insensitive matching and a path prefix are accepted.
	lower := s.send("member", "POST", "/issues/"+issueID+"/branches", "lower",
		api.CreateIssueBranchInput{RepositoryId: repo, Name: "feature/br-1-lower"})
	routeTestExpect(t, lower, 201)
}
