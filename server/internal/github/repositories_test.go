package github

import (
	"fmt"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/github/githubtest"
)

func (s *routeTestSite) repoID(externalID int64) string {
	s.t.Helper()
	return s.value(`SELECT id FROM github_repositories WHERE workspace_id=$1 AND external_id=$2`, s.ws, externalID)
}

// routeTestLinks builds an input from pairs of project ID and base branch. An
// empty base branch is left out.
func routeTestLinks(version int64, pairs ...string) api.LinkGithubRepositoryInput {
	in := api.LinkGithubRepositoryInput{Links: []api.GithubRepositoryLinkInput{}, ExpectedVersion: version}
	for i := 0; i < len(pairs); i += 2 {
		link := api.GithubRepositoryLinkInput{ProjectId: pairs[i]}
		if pairs[i+1] != "" {
			link.BaseBranch = &pairs[i+1]
		}
		in.Links = append(in.Links, link)
	}
	return in
}

// routeTestRepo describes one repository in a connection view, such as
// "v3 ONE=main TWO=develop +1".
func routeTestRepo(t *testing.T, view api.GithubConnection, id string) string {
	t.Helper()
	for _, item := range view.Repositories {
		if item.Id != id {
			continue
		}
		out := fmt.Sprintf("v%d", item.Version)
		for _, link := range item.Links {
			out += " " + link.Project.Key + "=" + link.BaseBranch
		}
		if item.RestrictedProjects > 0 {
			out += fmt.Sprintf(" +%d", item.RestrictedProjects)
		}
		return out
	}
	t.Fatal("missing repository")
	return ""
}

func TestRouteRepositoryLinksSeveralProjects(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	repo := s.repoID(9001)
	path := "/admin/github/repositories/" + repo
	p1 := s.project("ONE", "workspace", s.viewer)
	p2 := s.project("TWO", "workspace", s.viewer)
	step := 0
	put := func(in api.LinkGithubRepositoryInput, want string) {
		t.Helper()
		step++
		view := routeTestDecode[api.GithubConnection](t, s.send("admin", "PUT", path, fmt.Sprintf("step-%d", step), in), 200)
		if got := routeTestRepo(t, view, repo); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	refuse := func(in any, status int, code string) {
		t.Helper()
		step++
		if got := routeTestDecode[api.APIError](t, s.send("admin", "PUT", path, fmt.Sprintf("step-%d", step), in), status); got.Code != code {
			t.Fatalf("wrong error: %+v", got)
		}
	}

	put(routeTestLinks(1, p1.id, ""), "v2 ONE=main")
	s.exec(`INSERT INTO github_branches(project_id,repository_id,name,url)
		VALUES($1,$2,'ONE-1-TWO-1','https://github.example/acme/app/tree/x')`, p1.id, repo)
	s.exec(`UPDATE github_repositories SET synced_at=now()-interval '2 hours', requested_at=NULL, branches_etag='b', pulls_etag='p' WHERE id=$1`, repo)
	s.exec(`UPDATE github_project_repositories SET baselined_at=now()-interval '1 hour', known_issues=5`)
	kept := func() string {
		return s.value(`SELECT l.baselined_at::text||l.known_issues||r.synced_at||r.branches_etag||r.pulls_etag||
			(SELECT count(*) FROM github_branches b WHERE b.project_id=l.project_id)
			FROM github_project_repositories l JOIN github_repositories r ON r.id=l.repository_id WHERE l.project_id=$1`, p1.id)
	}
	before := kept()

	// A second project joins with its own base branch and asks for a sync.
	put(routeTestLinks(2, p1.id, "main", p2.id, "develop"), "v3 ONE=main TWO=develop")
	s.check(`SELECT requested_at IS NOT NULL AND sync_due_at<=now() FROM github_repositories WHERE id=$1`, repo)
	s.check(`SELECT baselined_at IS NULL FROM github_project_repositories WHERE project_id=$1`, p2.id)
	s.exec(`INSERT INTO github_branches(project_id,repository_id,name,url)
		VALUES($1,$2,'ONE-1-TWO-1','https://github.example/acme/app/tree/x')`, p2.id, repo)
	s.exec(`UPDATE github_project_repositories SET baselined_at=now() WHERE project_id=$1`, p2.id)
	put(routeTestLinks(3, p1.id, "main", p2.id, "release"), "v4 ONE=main TWO=release")
	s.check(`SELECT count(*)=2 FROM github_project_repositories WHERE baselined_at IS NOT NULL`)
	s.check(`SELECT count(*)=2 FROM github_branches WHERE repository_id=$1`, repo)

	// Refused input changes nothing.
	refuse(routeTestLinks(3, p1.id, "main"), 409, "version_conflict")
	refuse(routeTestLinks(4, p1.id, "main", strings.ToUpper(p1.id), "develop"), 400, "invalid_request")
	refuse(routeTestLinks(4, p1.id, "bad branch"), 400, "invalid_request")
	refuse(map[string]any{"expectedVersion": 4}, 400, "invalid_request")
	refuse(routeTestLinks(4, "11111111-1111-4111-8111-111111111111", ""), 404, "not_found")
	routeTestExpect(t, s.send("admin", "PUT", "/admin/github/repositories/11111111-1111-4111-8111-111111111111", "missing",
		routeTestLinks(1, p1.id, "")), 404)

	// Unlinking one project leaves the other exactly as it was.
	put(routeTestLinks(4, p1.id, "main"), "v5 ONE=main")
	if got := kept(); got != before {
		t.Fatalf("the first project changed: %s, before %s", got, before)
	}
	s.check(`SELECT count(*)=0 FROM github_branches WHERE project_id=$1`, p2.id)

	attempts := s.value(`SELECT attempts::text FROM github_repositories WHERE id=$1`, repo)
	put(routeTestLinks(5), "v6")
	s.check(`SELECT synced_at IS NULL AND requested_at IS NULL AND branches_etag='' AND pulls_etag='' AND attempts=$2::text::bigint+1
		FROM github_repositories WHERE id=$1`, repo, attempts)
	s.check(`SELECT count(*)=0 FROM github_branches`)

	for action, want := range map[string]string{"linked": "ONE,TWO", "unlinked": "ONE,TWO", "base_branch": "TWO"} {
		s.check(`SELECT string_agg(p.key,',' ORDER BY p.key)=$2 FROM audit_log l JOIN projects p ON p.id=l.project_id
			WHERE l.category='project' AND l.action='github.repository.'||$1`, action, want)
	}
	s.check(`SELECT count(*)=5 FROM audit_log WHERE workspace_id=$1 AND category='workspace' AND project_id IS NULL AND action LIKE 'github.repository.%'`, s.ws)
	// No audit row may reveal a project that its readers might not see.
	s.check(`SELECT count(*)=0 FROM audit_log l, projects p WHERE l.workspace_id=$1 AND p.workspace_id=l.workspace_id
		AND l.project_id IS DISTINCT FROM p.id AND l.action LIKE 'github.repository.%'
		AND (concat(l.before_state,l.after_state) LIKE '%'||p.id||'%' OR l.detail LIKE '% '||p.key||' %')`, s.ws)
}

func TestRouteRepositoryPrivateProjectAndTwoAdmins(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	repo := s.repoID(9001)
	path := "/admin/github/repositories/" + repo
	visible := s.project("VIS", "workspace", s.viewer)
	private := s.project("SECRET", "private", s.viewer)
	put := func(actor, key string, in api.LinkGithubRepositoryInput, want string) {
		t.Helper()
		resp := s.send(actor, "PUT", path, key, in)
		if got := routeTestRepo(t, routeTestDecode[api.GithubConnection](t, resp, 200), repo); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if actor == "admin2" && (strings.Contains(resp.body, "SECRET") || strings.Contains(resp.body, private.id)) {
			t.Fatalf("hidden project leaked: %.400s", resp.body)
		}
	}
	put("admin", "private", routeTestLinks(1, private.id, "main"), "v2 SECRET=main")
	s.exec(`UPDATE github_project_repositories SET baselined_at=now()-interval '1 hour'`)
	raw := s.get("admin2", "/admin/github")
	if got := routeTestRepo(t, routeTestDecode[api.GithubConnection](t, raw, 200), repo); got != "v2 +1" || strings.Contains(raw.body, "SECRET") {
		t.Fatalf("wrong restricted view %q", got)
	}
	// The hidden link neither blocks other projects nor changes with them.
	put("admin2", "add", routeTestLinks(2, visible.id, "main"), "v3 VIS=main +1")
	put("admin2", "base", routeTestLinks(3, visible.id, "release"), "v4 VIS=release +1")
	routeTestExpect(t, s.send("admin2", "PUT", path, "guess", routeTestLinks(4, visible.id, "release", private.id, "main")), 404)
	put("admin2", "remove", routeTestLinks(4), "v5 +1")
	s.check(`SELECT count(*)=1 AND bool_and(project_id=$1 AND base_branch='main' AND baselined_at IS NOT NULL) FROM github_project_repositories`, private.id)
	put("admin", "both", routeTestLinks(5, private.id, "main", visible.id, "main"), "v6 SECRET=main VIS=main")

	routeTestExpect(t, s.get("admin2", "/projects/SECRET/github"), 404)
	routeTestExpect(t, s.get("admin2", "/projects/VIS/github"), 200)
	routeTestExpect(t, s.send("member", "PUT", path, "member-denied", routeTestLinks(6, visible.id, "main")), 403)
	routeTestExpect(t, s.send("viewer", "PUT", path, "viewer-denied", routeTestLinks(6, visible.id, "main")), 403)
	routeTestExpect(t, s.get("member", "/admin/github"), 403)
	routeTestExpect(t, s.send("outside", "PUT", path, "outside", routeTestLinks(6, visible.id, "main")), 404)
}

func TestSharedRepositoryBranchesUseEachBase(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	repo := s.repoID(9001)
	p1 := s.project("ONE", "workspace", s.viewer)
	p2 := s.project("TWO", "workspace", s.viewer)
	routeTestExpect(t, s.send("admin", "PUT", "/admin/github/repositories/"+repo, "link",
		routeTestLinks(1, p1.id, "main", p2.id, "gone")), 200)
	first := s.issue(p1, 1, "First", "task", p1.columns[0], s.member)
	second := s.issue(p2, 1, "Second", "task", p2.columns[0], s.member)
	name := "ONE-1-TWO-1-shared"
	// The base branch of the second project does not exist on GitHub.
	if resp := s.send("member", "POST", "/issues/"+second+"/branches", "gone", api.CreateIssueBranchInput{RepositoryId: repo, Name: name}); resp.status < 400 {
		t.Fatalf("used another project's base branch: %d %s", resp.status, resp.body)
	}
	routeTestExpect(t, s.send("member", "POST", "/issues/"+first+"/branches", "create", api.CreateIssueBranchInput{RepositoryId: repo, Name: name}), 201)
	if s.fake.Calls(githubtest.RouteCreateRef) != 1 {
		t.Fatal("wrong number of branches created")
	}
	s.check(`SELECT count(*)=1 AND bool_and(project_id=$1) FROM github_branches`, p1.id)
	s.exec(`INSERT INTO github_branches(project_id,repository_id,name,url) VALUES($1,$2,$3,'https://github.example/x')`, p2.id, repo, name)
	s.exec(`INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id) VALUES($1,$2,$3,$4)`, p2.id, repo, name, second)
	view := routeTestDecode[api.IssueDevelopment](t, s.get("member", "/issues/"+second+"/development"), 200)
	if len(view.Branches) != 1 || len(view.Repositories) != 1 || view.Repositories[0].BaseBranch != "gone" {
		t.Fatalf("wrong development view: %+v", view)
	}
}
