package runner

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github"
	"still/internal/github/githubtest"
	"still/internal/instabox/instaboxtest"
)

// link adds a repository with one file to the project.
func (s *site) link(id int64, name, base, notes string) {
	s.t.Helper()
	s.hub.AddRepository(77, id, name, base)
	s.hub.SetTarballFor(name, archive(s.t, map[string]string{"name.txt": name + "\n"}))
	s.exec(`WITH r AS (INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		VALUES ($1,$2,77,$3,'https://github.com/'||$3,$4) RETURNING id)
		INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch,agent_notes) SELECT $1,$5,id,$4,$6 FROM r`,
		s.ws, id, name, base, s.project, notes)
}

func (s *site) sources(id string) string {
	s.t.Helper()
	return s.value(`SELECT coalesce(string_agg(position||' '||repository_id||' '||full_name||' '||dir_name||' '||base_branch||' '||left(base_commit,4),'; ' ORDER BY position),'')
		FROM agent_session_repositories WHERE session_id=$1`, id)
}

func pulls(session api.AgentSession) string {
	var out []string
	for _, p := range session.Pulls {
		out = append(out, p.Repository+" "+p.Url)
	}
	return strings.Join(out, "; ")
}

func TestOneRepositoryKeepsTheWorkspaceToItself(t *testing.T) {
	s := setup(t, `cat > "$STILL_DIR/received"
`+fix+hold+success)
	s.exec(`UPDATE projects SET agent_instructions='Run npm test.'`)
	s.exec(`UPDATE github_project_repositories SET agent_notes='The widget itself.'`)
	id := s.delegate()
	// A session keeps the instructions it was started with.
	s.exec(`UPDATE projects SET agent_instructions='Changed later.'`)
	s.start()
	machine := s.running(id)
	dir := instaboxtest.Home + "/" + id
	s.until("the prompt is read", func() bool { return len(s.box.Read(machine, dir+"/received")) > 0 })
	received := string(s.box.Read(machine, dir+"/received"))
	for _, want := range []string{"# Instructions from the administrator\n\nAlways add a test.\n\n# Project instructions\n\nRun npm test.\n\n# Repositories\n\n" +
		"The current directory is acme/widget, branch main. What it is for: The widget itself.\n\n# Ticket WR-1: Fix add\n\n"} {
		if !strings.Contains(received, want) {
			t.Fatalf("the prompt lacks %q: %s", want, received)
		}
	}
	if strings.Contains(received, "Changed later") || strings.Contains(received, "./") {
		t.Fatal(received)
	}
	if s.box.Read(machine, dir+"/repo/src/calc.mjs") == nil || s.box.Read(machine, dir+"/base") == nil {
		t.Fatal("the repository is not in the workspace itself")
	}
	if got := s.sources(id); !strings.HasPrefix(got, "0 9001 acme/widget . main ") {
		t.Fatal(got)
	}
	if text := s.session(id).Activities[1].Text; !strings.HasPrefix(text, "Started a clean machine for acme/widget at main (") {
		t.Fatal(text)
	}
	s.release(machine, id)
	if done := s.reaches(id, api.AgentSessionDone); pulls(done) != "acme/widget https://github.com/acme/widget/pull/1" || *done.PullUrl != done.Pulls[0].Url {
		t.Fatalf("%+v", done)
	}
}

func TestSeveralRepositoriesShareOneMachine(t *testing.T) {
	s := setup(t, thinking+`cat > "$STILL_DIR/received"
ls -A > "$STILL_DIR/layout"
echo more >> beta--api/name.txt
echo new > 'widget/read me.md' && rm widget/old.txt
(cd widget && git add -A && git commit -qm "agent commit")
echo lost > notes.txt
`+hold+success)
	seen := strings.Repeat("a1", 20)
	s.link(9002, "beta/api", "develop", "Billing.")
	s.link(9003, "Acme/API", "main", "")
	s.hub.SetBranches("beta/api", githubtest.Branch{Name: "develop", SHA: seen})
	s.exec(`UPDATE projects SET agent_instructions='The widget calls both APIs.'`)
	id := s.delegate()
	s.start()
	machine := s.running(id)
	dir := instaboxtest.Home + "/" + id
	s.until("the agent looked around", func() bool { return len(s.box.Read(machine, dir+"/layout")) > 0 })
	if got := string(s.box.Read(machine, dir+"/layout")); got != "Acme--API\nbeta--api\nwidget\n" {
		t.Fatalf("%q", got)
	}
	received := string(s.box.Read(machine, dir+"/received"))
	for _, want := range []string{"# Project instructions\n\nThe widget calls both APIs.\n\n# Repositories\n", "- ./Acme--API is Acme/API, branch main.\n",
		"- ./widget is acme/widget, branch main.\n", "- ./beta--api is beta/api, branch develop. What it is for: Billing.\n",
		"one draft pull request for each repository", ".github/actions in any repository", "which repositories you changed"} {
		if !strings.Contains(received, want) {
			t.Fatalf("the prompt lacks %q: %s", want, received)
		}
	}
	if text := s.session(id).Activities[1].Text; !strings.HasPrefix(text, "Started a clean machine with 3 repositories: Acme/API at main (") || !strings.HasSuffix(text, "beta/api at develop (a1a1a1a).") {
		t.Fatal(text)
	}
	if got := s.sources(id); !strings.Contains(got, "0 9003 Acme/API Acme--API main ") || !strings.Contains(got, "1 9001 acme/widget widget main ") || !strings.HasSuffix(got, "2 9002 beta/api beta--api develop a1a1") {
		t.Fatal(got)
	}
	s.hub.SetBranches("beta/api", githubtest.Branch{Name: "develop", SHA: strings.Repeat("b2", 20)}, githubtest.Branch{Name: "tag", SHA: seen})
	s.release(machine, id)
	done := s.reaches(id, api.AgentSessionDone)
	if got := pulls(done); got != "acme/widget https://github.com/acme/widget/pull/1; beta/api https://github.com/beta/api/pull/1" || *done.PullUrl != "https://github.com/acme/widget/pull/1" {
		t.Fatal(got, *done.PullUrl)
	}
	branch := "WR-1-agent-" + id[:8]
	if files, _ := s.hub.Commit(repoName, branch); len(files) != 2 || files["old.txt"].SHA != nil || string(files["read me.md"].Content) != "new\n" {
		t.Fatalf("%+v", files)
	}
	files, parents := s.hub.Commit("beta/api", branch)
	if len(files) != 1 || string(files["name.txt"].Content) != "beta/api\nmore\n" || !slices.Equal(parents, []string{seen}) {
		t.Fatalf("%+v %v", files, parents)
	}
	if p := s.hub.PullsFor("beta/api"); len(p) != 1 || !p[0].Draft || p[0].BaseBranch != "develop" || len(s.hub.PullsFor("Acme/API")) != 0 {
		t.Fatalf("%+v", p)
	}
	s.cleaned()
	if s.box.Calls("create") != 1 {
		t.Fatal("more than one machine")
	}
}

func TestOnlyChangedRepositoriesGetAPull(t *testing.T) {
	s := setup(t, "echo more >> api/name.txt\n"+success)
	s.link(9002, "acme/api", "main", "")
	id := s.delegate()
	s.start()
	done := s.reaches(id, api.AgentSessionDone)
	if got := pulls(done); got != "acme/api https://github.com/acme/api/pull/1" || len(s.hub.PullsFor(repoName)) != 0 {
		t.Fatal(got)
	}
}

func TestSeveralRepositoriesWithoutAPull(t *testing.T) {
	many := func(dir string, n int) string {
		return fmt.Sprintf("for i in $(seq %d); do echo $i > %s/f$i; done\n", n, dir)
	}
	for name, c := range map[string]struct{ claude, want string }{
		"no changes": {"echo lost > notes.txt\n" + success, "without changing any files"},
		// The first repository's changes are fine, which does not help.
		"symlink":    {"echo x > api/a; ln -s ../api/name.txt widget/link\n" + success, "symbolic link"},
		"too many":   {many("api", 200) + many("widget", 101) + success, "changed 301 files"},
		"too large":  {"head -c 7900000 /dev/zero > api/a; head -c 7900000 /dev/zero > widget/b\n" + success, "larger than 15 MB"},
		"broken git": {"echo x > api/a; rm -rf widget/.git; git init -q\n" + success, "could not read the agent's changes"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, c.claude)
			s.link(9002, "acme/api", "main", "")
			id := s.delegate()
			s.start()
			failed := s.reaches(id, api.AgentSessionFailed)
			if text := s.last(id).Text; !strings.Contains(text, c.want) || failed.PullUrl != nil || len(failed.Pulls) != 0 {
				t.Fatal(text, failed.Pulls)
			}
			if len(s.hub.PullsFor(repoName))+len(s.hub.PullsFor("acme/api")) != 0 {
				t.Fatal("opened a pull request")
			}
		})
	}
}

func TestWorkflowFilesAreSkippedNotFatal(t *testing.T) {
	t.Run("multi repo keeps non-workflow PR", func(t *testing.T) {
		s := setup(t, "echo x > api/a; mkdir -p widget/.github/workflows widget/.GitHub/actions; echo x > widget/.github/workflows/x.yml; echo y > widget/.GitHub/actions/y.yml\n"+success)
		s.link(9002, "acme/api", "main", "")
		id := s.delegate()
		s.start()
		done := s.reaches(id, api.AgentSessionDone)
		if got := pulls(done); got != "acme/api https://github.com/acme/api/pull/1" || len(s.hub.PullsFor(repoName)) != 0 {
			t.Fatalf("pulls=%q widgetPulls=%d", got, len(s.hub.PullsFor(repoName)))
		}
		text := s.last(id).Text
		lower := strings.ToLower(text)
		if !strings.Contains(text, "Skipped GitHub Actions files") || !strings.Contains(lower, ".github/workflows/x.yml") || !strings.Contains(lower, ".github/actions/y.yml") {
			t.Fatalf("missing skipped workflow note: %s", text)
		}
	})
	t.Run("single repo drops workflow file and opens PR for real changes", func(t *testing.T) {
		s := setup(t, "echo app > app.go; mkdir -p .github/workflows; echo ci > .github/workflows/ci.yml\n"+success)
		id := s.delegate()
		s.start()
		done := s.reaches(id, api.AgentSessionDone)
		if done.PullUrl == nil || len(s.hub.PullsFor(repoName)) != 1 {
			t.Fatalf("expected PR, got %+v", done)
		}
		text := s.last(id).Text
		if !strings.Contains(text, "Skipped GitHub Actions files") || !strings.Contains(text, ".github/workflows/ci.yml") {
			t.Fatalf("missing skipped workflow note: %s", text)
		}
		if entries, _ := s.hub.Commit(repoName, s.hub.PullsFor(repoName)[0].HeadBranch); entries[".github/workflows/ci.yml"].Path != "" || entries["app.go"].Path == "" {
			t.Fatalf("unexpected PR files: %+v", entries)
		}
	})
}

// The first pull request is there. The second one is refused, or needs another try.
func TestPullsThatAreOpenStayKnown(t *testing.T) {
	both := "echo x > api/a; echo x > widget/b\n" + success
	// While the first one is opened, the hook arranges what the second one meets.
	first := func(s *site, do func()) {
		var once sync.Once
		s.hub.SetHook(githubtest.RouteCreatePull, func() { once.Do(do) })
	}
	const api1, widget1 = "acme/api https://github.com/acme/api/pull/1", "acme/widget https://github.com/acme/widget/pull/1"

	t.Run("refused", func(t *testing.T) {
		s := setup(t, both)
		s.link(9002, "acme/api", "main", "")
		first(s, func() { s.hub.SetRouteStatus(githubtest.RouteCreatePull, 422, "") })
		id := s.delegate()
		s.start()
		failed := s.reaches(id, api.AgentSessionFailed)
		if got := pulls(failed); got != api1 || failed.PullUrl == nil || *failed.PullUrl != "https://github.com/acme/api/pull/1" {
			t.Fatal(got, failed.PullUrl)
		}
		if text := s.last(id).Text; !strings.HasPrefix(text, "Still could not open the pull request for acme/widget. ") ||
			!strings.HasSuffix(text, "already open:\nacme/api: https://github.com/acme/api/pull/1") {
			t.Fatal(text)
		}
	})
	t.Run("another try", func(t *testing.T) {
		s := setup(t, both)
		s.link(9002, "acme/api", "main", "")
		first(s, func() { s.hub.FailNext(githubtest.RouteCreatePull, 502, "") })
		id := s.delegate()
		s.start()
		if got := pulls(s.reaches(id, api.AgentSessionDone)); got != api1+"; "+widget1 {
			t.Fatal(got)
		}
		if len(s.hub.PullsFor("acme/api")) != 1 || len(s.hub.PullsFor(repoName)) != 1 || s.value(`SELECT attempt::text FROM agent_sessions`) != "1" {
			t.Fatal("opened a pull request twice")
		}
	})
	t.Run("stopped", func(t *testing.T) {
		s := setup(t, both)
		s.link(9002, "acme/api", "main", "")
		id := s.delegate()
		s.hub.SetHook(githubtest.RouteCreatePull, func() { s.send("POST", "/agent-sessions/"+id+"/stop", struct{}{}, 200, nil) })
		w := s.worker()
		w.o.beat = time.Minute // Notice only when the pull request is there.
		job, err := s.service.Claim(t.Context())
		if err != nil || job == nil {
			t.Fatal(job, err)
		}
		w.handle(t.Context(), job)
		if got := s.session(id).Session; got.State != api.AgentSessionStopped || pulls(got) != api1 || len(s.hub.PullsFor(repoName)) != 0 {
			t.Fatalf("%+v", got)
		}
		s.start()
		s.cleaned()
	})
	t.Run("lost machine", func(t *testing.T) {
		s := setup(t, both)
		s.link(9002, "acme/api", "main", "")
		first(s, func() {
			s.hub.FailNext(githubtest.RouteCreatePull, 502, "")
			s.box.Lose(s.box.Machines()[0].ID)
		})
		id := s.delegate()
		s.start()
		done := s.reaches(id, api.AgentSessionDone)
		if got := pulls(done); got != "acme/api https://github.com/acme/api/pull/2; "+widget1 || *done.PullUrl != "https://github.com/acme/api/pull/2" {
			t.Fatal(got)
		}
		if s.value(`SELECT count(*)::text FROM agent_activities WHERE body LIKE '%from the first attempt stay open: https://github.com/acme/api/pull/1'`) != "1" {
			t.Fatal("the first pull request is forgotten")
		}
	})
}

func TestGiveUpNamesTheOpenPulls(t *testing.T) {
	j := &agents.Job{Sources: []agents.Source{{FullName: "acme/api", PullURL: "https://github.com/acme/api/pull/1"}, {FullName: "acme/web"}}}
	err := notPublished(j, j.Sources[1], &github.Error{Code: "unavailable"})
	if errors.As(err, new(failure)) {
		t.Fatal("an outage ended the session", err)
	}
	text := giveUp(err)
	for _, want := range []string{"GitHub kept failing", "pull request for acme/web.", "acme/api: https://github.com/acme/api/pull/1"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
}

// Asking for a machine can take many tries. The code stays the same meanwhile,
// but a new attempt starts from what the project has then.
func TestAnAttemptKeepsItsCode(t *testing.T) {
	s := setup(t, "echo x > api/a\n"+hold+success)
	s.link(9002, "acme/api", "main", "")
	old, next := strings.Repeat("a1", 20), strings.Repeat("b2", 20)
	s.hub.SetBranches("acme/api", githubtest.Branch{Name: "main", SHA: old})
	s.box.Fail("create", 1000, 503, "no_capacity", true)
	id := s.delegate()
	stop := s.start()
	s.until("the code is chosen", func() bool { return s.sources(id) != "" })
	stop()
	before := s.sources(id)
	s.hub.SetBranches("acme/api", githubtest.Branch{Name: "main", SHA: next})
	s.link(9003, "acme/web", "main", "")
	s.box.Heal("create")
	s.start()
	first := s.running(id)
	if got := s.sources(id); got != before || !strings.Contains(got, "acme/api api main a1a1") {
		t.Fatal(got)
	}
	s.box.Lose(first)
	s.until("a second attempt starts", func() bool { return s.value(`SELECT attempt::text FROM agent_sessions`) == "2" })
	s.release(s.running(id), id)
	s.reaches(id, api.AgentSessionDone)
	if got := s.sources(id); !strings.Contains(got, "acme/api api main b2b2") || !strings.Contains(got, "1 9003 acme/web web main") || !strings.Contains(got, "2 9001 acme/widget widget main") {
		t.Fatal(got)
	}
	if _, parents := s.hub.Commit("acme/api", "WR-1-agent-"+id[:8]+"-2"); !slices.Equal(parents, []string{next}) {
		t.Fatal(parents)
	}
}

func TestSeveralRepositoriesThatCannotStart(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(*site)
		want  string
	}{
		"too many": {func(s *site) {
			for i := range int64(maxRepositories) {
				s.link(9100+i, fmt.Sprintf("acme/r%d", i), "main", "")
			}
		}, "has 10 linked GitHub repositories, more than the limit of 8"},
		"no branch": {func(s *site) {
			s.exec(`UPDATE github_project_repositories SET base_branch='gone' WHERE base_branch='develop'`)
		}, "could not read beta/api at gone"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t, success)
			s.link(9002, "beta/api", "develop", "")
			c.spoil(s)
			id := s.delegate()
			s.start()
			s.reaches(id, api.AgentSessionFailed)
			if text := s.last(id).Text; !strings.Contains(text, c.want) || s.box.Calls("create") != 0 || s.sources(id) != "" {
				t.Fatal(text, s.box.Calls("create"))
			}
		})
	}
	t.Run("unavailable ones do not count", func(t *testing.T) {
		s := setup(t, fix+success)
		s.link(9002, "beta/api", "develop", "")
		s.exec(`UPDATE github_repositories SET available=false WHERE external_id=9002`)
		id := s.delegate()
		s.start()
		s.reaches(id, api.AgentSessionDone)
		if got := s.sources(id); !strings.HasPrefix(got, "0 9001 acme/widget . main") {
			t.Fatal(got)
		}
	})
	t.Run("too large together", func(t *testing.T) {
		s := setup(t, success)
		s.link(9002, "beta/api", "develop", "")
		id := s.delegate()
		w := s.worker()
		// Room for either archive, but not for both.
		w.o.archives = len(archive(t, map[string]string{"name.txt": "beta/api\n"})) + 10
		job, err := s.service.Claim(t.Context())
		if err != nil || job == nil {
			t.Fatal(job, err)
		}
		w.handle(t.Context(), job)
		s.reaches(id, api.AgentSessionFailed)
		if text := s.last(id).Text; text != "The linked repositories are too large for an agent." {
			t.Fatal(text)
		}
	})
	t.Run("no download", func(t *testing.T) {
		s := setup(t, success)
		s.link(9002, "beta/api", "develop", "")
		s.hub.SetRouteStatus(githubtest.RouteTarball, http.StatusForbidden, "")
		id := s.delegate()
		s.start()
		s.reaches(id, api.AgentSessionFailed)
		if text := s.last(id).Text; !strings.Contains(text, "could not download acme/widget") {
			t.Fatal(text)
		}
	})
}

func TestChangesOfSeveralRepositories(t *testing.T) {
	listing := func(path string) []byte { return []byte(":000000 100644 0 1 A\x00" + path + "\x00") }
	files := map[string][]byte{"repos/api/changes": listing("a"), "repos/api/0": []byte("api"), "repos/web/changes": listing("b"), "repos/web/0": []byte("web"), "repos/docs/changes": nil}
	order := []string{"repos/api/changes", "repos/api/0", "repos/web/changes", "repos/web/0", "repos/docs/changes"}
	got, skipped, err := readChanges(changeArchive(t, files, order...), "api", "docs", "web")
	if err != nil || len(got) != 2 || len(skipped) != 0 || string(got["api"][0].Content) != "api" || got["web"][0].Path != "b" || string(got["web"][0].Content) != "web" {
		t.Fatalf("%+v %+v %v", got, skipped, err)
	}
	// A repository without a listing is no repository without changes.
	if _, _, err := readChanges(changeArchive(t, files, order[:4]...), "api", "docs", "web"); !errors.Is(err, errChanges) {
		t.Fatal(err)
	}
	for _, path := range []string{"../web/x", "/x", "a/../../x"} {
		files["repos/web/changes"] = listing(path)
		if _, _, err := readChanges(changeArchive(t, files, order...), "api", "docs", "web"); err == nil {
			t.Fatal("accepted", path)
		}
	}
	for _, path := range []string{".github/workflows/x.yml", ".github/Actions/x/action.yml"} {
		files["repos/web/changes"] = listing(path)
		got, skipped, err := readChanges(changeArchive(t, files, order...), "api", "docs", "web")
		if err != nil || len(got["web"]) != 0 || len(skipped["web"]) != 1 || skipped["web"][0] != path {
			t.Fatalf("path %s: got=%+v skipped=%+v err=%v", path, got, skipped, err)
		}
	}
}
