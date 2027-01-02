package agents_test

import (
	"slices"
	"strings"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

func TestDirNames(t *testing.T) {
	for in, want := range map[string]string{
		"":                                   "",
		"acme/web":                           ".",
		"acme/api acme/web":                  "api web",
		"Acme/API acme/web beta/api":         "Acme--API web beta--api",
		"acme/.github acme/web":              ".github web",
		"acme/-flag acme/web":                "flag web",
		"acme/.. acme/web":                   "repository web",
		"acme/.git acme/web":                 "repository web",
		"acme/a$b acme/web":                  "a-b web",
		"acme/api acme/acme--api beta/api":   "acme--api-2 acme--api beta--api",
		"acme/x-y acme/x$y":                  "acme--x-y acme--x-y-2",
		"acme/repository acme/... acme/.git": "acme--repository acme--... acme--.git",
	} {
		var names []string
		if in != "" {
			names = strings.Split(in, " ")
		}
		if got := strings.Join(agents.DirNames(names), " "); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func (s *site) repository(id int64, name, base string, p api.Project) string {
	s.t.Helper()
	s.exec(`INSERT INTO github_connections(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING`, s.ws)
	repo := s.value(`INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		VALUES ($1,$2,7,$3,'https://github.example/r','main') RETURNING id`, s.ws, id, name)
	s.exec(`INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch) VALUES ($1,$2,$3,$4)`, s.ws, p.Id, repo, base)
	return repo
}

func TestProjectAgents(t *testing.T) {
	s := setup(t)
	member, viewer := s.member, s.viewer
	p := s.project("PA", api.Workspace)
	const path = "/projects/PA/agents"
	get := func(actor string) api.ProjectAgentSettings {
		t.Helper()
		return decode[api.ProjectAgentSettings](s, s.get(actor, path), 200)
	}
	if got := get(viewer); got.Instructions != "" || got.Version != 1 || got.GithubConnected || got.Repositories == nil || len(got.Repositories) != 0 {
		t.Fatalf("%+v", got)
	}
	web := s.repository(1, "acme/web", "main", p)
	if got := get(viewer).Repositories; len(got) != 1 || got[0].DirName != "." || got[0].BaseBranch != "main" {
		t.Fatalf("%+v", got)
	}
	first := s.repository(2, "Acme/api", "develop", p)
	s.repository(3, "beta/api", "main", p)
	gone := s.repository(4, "acme/aaa", "main", p)
	s.exec(`UPDATE github_repositories SET available=false WHERE external_id=4`)
	var dirs []string
	for _, r := range get(viewer).Repositories {
		dirs = append(dirs, r.FullName+"="+r.DirName)
	}
	if want := []string{"acme/aaa=", "Acme/api=Acme--api", "acme/web=web", "beta/api=beta--api"}; !slices.Equal(dirs, want) {
		t.Fatal(dirs)
	}

	in := api.UpdateProjectAgentsInput{ExpectedVersion: 1, Instructions: "  Run make test.\n\n- api serves web\n ",
		Repositories: []api.ProjectAgentNotesInput{{Id: strings.ToUpper(web), Notes: " The\n# app "}, {Id: gone, Notes: "Old code."}}}
	s.refuse(s.send(viewer, "PUT", path, in), 403, "forbidden")
	revision := s.value(`SELECT revision::text FROM projects`)
	saved := s.sendKey(member, "PUT", path, "once", in)
	got := decode[api.ProjectAgentSettings](s, saved, 200)
	if got.Instructions != "Run make test.\n\n- api serves web" || got.Version != 2 || got.Repositories[2].Notes != "The # app" || got.Repositories[0].Notes != "Old code." {
		t.Fatalf("%+v", got)
	}
	// The same request again is the same change.
	if again := s.sendKey(member, "PUT", path, "once", in); again.status != 200 || get(member).Version != 2 {
		t.Fatal(again)
	}
	s.refuse(s.send(member, "PUT", path, in), 409, "version_conflict")
	s.check(`SELECT revision>$1::bigint FROM projects`, revision)
	// What people wrote stays out of the audit log.
	s.check(`SELECT count(*)=1 AND bool_and(category='project' AND actor_id=$1 AND project_id=$2 AND detail='Project instructions: 32 characters. Repository descriptions changed: 2'
		AND position('make' IN audit_log::text)=0 AND position('Old code' IN audit_log::text)=0) FROM audit_log WHERE action='project.agents.updated'`, member, p.Id)

	// A repository that is left out keeps its notes.
	in = api.UpdateProjectAgentsInput{ExpectedVersion: 2, Instructions: strings.Repeat("🪶", 10000), Repositories: []api.ProjectAgentNotesInput{{Id: first, Notes: strings.Repeat("🪶", 500)}}}
	if got := decode[api.ProjectAgentSettings](s, s.send(s.owner, "PUT", path, in), 200); got.Repositories[2].Notes != "The # app" || got.Version != 3 {
		t.Fatalf("%+v", got)
	}
	other := s.repository(5, "acme/other", "main", s.project("OT", api.Workspace))
	notes := func(items ...api.ProjectAgentNotesInput) []api.ProjectAgentNotesInput {
		return append([]api.ProjectAgentNotesInput{}, items...)
	}
	for name, c := range map[string]struct {
		instructions string
		repositories []api.ProjectAgentNotesInput
		version      int64
		status       int
		code, says   string
	}{
		"long":     {strings.Repeat("a", 10001), notes(), 3, 400, "invalid_request", "project instructions within"},
		"nul":      {"a\x00b", notes(), 3, 400, "invalid_request", "project instructions within"},
		"no list":  {"", nil, 3, 400, "invalid_request", ""},
		"version":  {"", notes(), 0, 400, "invalid_request", "Provide the version"},
		"note":     {"", notes(api.ProjectAgentNotesInput{Id: web, Notes: strings.Repeat("a", 501)}), 3, 400, "invalid_request", "repository description within"},
		"note nul": {"", notes(api.ProjectAgentNotesInput{Id: web, Notes: "a\x00b"}), 3, 400, "invalid_request", "repository description within"},
		"twice":    {"", notes(api.ProjectAgentNotesInput{Id: web}, api.ProjectAgentNotesInput{Id: strings.ToUpper(web)}), 3, 400, "invalid_request", "at most once"},
		"no ID":    {"", notes(api.ProjectAgentNotesInput{Id: "web"}), 3, 400, "invalid_request", "at most once"},
		"unlinked": {"x", notes(api.ProjectAgentNotesInput{Id: web, Notes: "y"}, api.ProjectAgentNotesInput{Id: other, Notes: "Mine."}), 3, 409, "repositories_changed", "have changed"},
	} {
		t.Run(name, func(t *testing.T) {
			got := s.send(member, "PUT", path, api.UpdateProjectAgentsInput{Instructions: c.instructions, Repositories: c.repositories, ExpectedVersion: c.version})
			s.refuse(got, c.status, c.code)
			if !strings.Contains(got.body, c.says) {
				t.Fatal(got.body)
			}
		})
	}
	if got := get(member); got.Version != 3 || got.Repositories[2].Notes != "The # app" {
		t.Fatal("a refused change was saved")
	}
	s.check(`SELECT bool_and(agent_notes='') FROM github_project_repositories WHERE project_id<>$1`, p.Id)

	s.project("HID", api.Private)
	for _, actor := range []string{member, viewer} {
		s.refuse(s.get(actor, "/projects/HID/agents"), 404, "not_found")
		s.refuse(s.send(actor, "PUT", "/projects/HID/agents", api.UpdateProjectAgentsInput{ExpectedVersion: 1, Repositories: notes()}), 404, "not_found")
	}
}

func TestProjectAutoPickupSettings(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	const path = "/projects/AP/agents"
	got := s.settings()
	if a := got.AutoPickup; a.Enabled || a.AgentId != nil || a.ColumnId != nil || a.MaxConcurrent != 1 || a.BlockerMode != api.AutoPickupBlockerDoneColumn || a.EnabledBy != nil {
		t.Fatalf("wrong defaults: %+v", a)
	}
	if !got.Available || len(got.Agents) != 1 || got.Agents[0].Id != s.calvin.Id || len(got.Columns) != 4 {
		t.Fatalf("%+v", got)
	}
	s.refuse(s.send(s.viewer, "PUT", path, s.input(nil)), 403, "forbidden")

	// Only auto-pickup changes here. The version still moves, so that another open
	// form cannot save over it.
	stale := s.input(nil)
	saved := s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 5 })
	if a := saved.AutoPickup; saved.Version != 2 || !a.Enabled || *a.AgentId != s.calvin.Id || *a.ColumnId != s.column["To do"] || a.MaxConcurrent != 5 ||
		a.EnabledBy == nil || a.EnabledBy.Id != s.owner || a.UpdatedAt == nil {
		t.Fatalf("%+v", saved)
	}
	s.refuse(s.send(s.owner, "PUT", path, stale), 409, "version_conflict")
	s.check(`SELECT detail='Auto-pickup: Calvin from To do, at most 5 at a time, blockers resolved by done_column' FROM audit_log WHERE action='project.agents.updated'`)

	// Leaving it out changes nothing, not even who stands behind it.
	in := s.input(nil)
	in.AutoPickup, in.Instructions = nil, "Run make test."
	if kept := decode[api.ProjectAgentSettings](s.site, s.send(s.owner, "PUT", path, in), 200); kept.Version != 3 || !kept.AutoPickup.Enabled || kept.AutoPickup.EnabledBy.Id != s.owner {
		t.Fatalf("%+v", kept)
	}
	if taken := s.save(s.owner, nil); taken.Version != 4 || taken.AutoPickup.EnabledBy.Id != s.owner || taken.Instructions != "Run make test." {
		t.Fatalf("%+v", taken)
	}

	stranger := s.agent("Huang")
	other := s.value(`SELECT id FROM columns WHERE project_id=$1 AND position=0`, s.project("OT", api.Workspace).Id)
	done, nobody := s.column["Done"], "nobody"
	for name, c := range map[string]struct {
		edit func(*api.ProjectAgentAutoPickupInput)
		says string
	}{
		"no sessions":   {func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 0 }, "Choose 1–5"},
		"many sessions": {func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 6 }, "Choose 1–5"},
		"mode":          {func(in *api.ProjectAgentAutoPickupInput) { in.BlockerMode = "merged" }, "counts as resolved"},
		"no agent":      {func(in *api.ProjectAgentAutoPickupInput) { in.AgentId = nil }, "Choose an agent"},
		"no column":     {func(in *api.ProjectAgentAutoPickupInput) { in.ColumnId = nil }, "Choose a column"},
		"stranger":      {func(in *api.ProjectAgentAutoPickupInput) { in.AgentId = &stranger.Id }, "allowed in this project"},
		"person":        {func(in *api.ProjectAgentAutoPickupInput) { in.AgentId = &s.member }, "allowed in this project"},
		"no ID":         {func(in *api.ProjectAgentAutoPickupInput) { in.AgentId = &nobody }, "allowed in this project"},
		"done column":   {func(in *api.ProjectAgentAutoPickupInput) { in.ColumnId = &done }, "does not mean done"},
		"other project": {func(in *api.ProjectAgentAutoPickupInput) { in.ColumnId = &other }, "does not mean done"},
		"off, done":     {func(in *api.ProjectAgentAutoPickupInput) { in.Enabled, in.ColumnId = false, &done }, "does not mean done"},
	} {
		t.Run(name, func(t *testing.T) {
			got := s.send(s.owner, "PUT", path, s.input(c.edit))
			s.refuse(got, 400, "invalid_request")
			if !strings.Contains(got.body, c.says) {
				t.Fatal(got.body)
			}
		})
	}
	if got := s.settings(); got.Version != 4 || !got.AutoPickup.Enabled {
		t.Fatal("a refused change was saved")
	}
	// Members can edit instructions, but changing auto-pickup needs project.manage.
	in = s.input(nil)
	in.AutoPickup, in.Instructions = nil, "Member instructions."
	if got := decode[api.ProjectAgentSettings](s.site, s.send(s.member, "PUT", path, in), 200); got.Instructions != "Member instructions." {
		t.Fatalf("%+v", got)
	}
	changeInput := s.input(func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 5 })
	s.refuse(s.send(s.member, "PUT", path, changeInput), 403, "forbidden")
	if got := s.settings().AutoPickup; got.MaxConcurrent != 1 || got.EnabledBy == nil || got.EnabledBy.Id != s.owner {
		t.Fatalf("member changed auto-pickup: %+v", got)
	}
	off := s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) {
		in.Enabled, in.AgentId, in.ColumnId, in.BlockerMode = false, nil, nil, api.AutoPickupBlockerSessionDone
	})
	if a := off.AutoPickup; a.Enabled || a.AgentId != nil || a.ColumnId != nil || a.BlockerMode != api.AutoPickupBlockerSessionDone || off.Version != 6 {
		t.Fatalf("%+v", off)
	}
}

// A session keeps the project's instructions as they were, and only its runner
// gets to see them there.
func TestProjectInstructionsAreFrozen(t *testing.T) {
	s := setup(t)
	p := s.project("PF", api.Workspace)
	save := func(text string, version int64) {
		t.Helper()
		decode[api.ProjectAgentSettings](s, s.send(s.owner, "PUT", "/projects/PF/agents",
			api.UpdateProjectAgentsInput{Instructions: text, Repositories: []api.ProjectAgentNotesInput{}, ExpectedVersion: version}), 200)
	}
	save("Run make test.", 1)
	session := s.delegate(s.owner, s.issue(p, "One"), s.agent("Calvin", p))
	save("Something else.", 2)
	s.check(`SELECT settings->>'projectInstructions'='Run make test.' FROM agent_sessions WHERE id=$1`, session.Id)
	if body := s.get(s.owner, "/agent-sessions/"+session.Id).body; strings.Contains(body, "make test") || !strings.Contains(body, `"pulls":[]`) {
		t.Fatal(body)
	}
}
