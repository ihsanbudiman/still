package agents_test

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"still/internal/agents"
	"still/internal/api"
)

// pickupSite is a project whose agent takes issues from the "To do" column.
type pickupSite struct {
	*site
	p      api.Project
	calvin api.AgentProfile
	column map[string]string
}

func setupPickup(t *testing.T, runner agents.Runner) *pickupSite {
	t.Helper()
	s := &pickupSite{site: setupRunner(t, runner), column: map[string]string{}}
	s.p = s.project("AP", api.Workspace)
	s.calvin = s.agent("Calvin", s.p)
	for _, name := range []string{"To do", "In progress", "Done"} {
		s.column[name] = s.value(`SELECT id FROM columns WHERE project_id=$1 AND name=$2`, s.p.Id, name)
	}
	return s
}

func (s *pickupSite) settings() api.ProjectAgentSettings {
	s.t.Helper()
	return decode[api.ProjectAgentSettings](s.site, s.get(s.viewer, "/projects/AP/agents"), 200)
}

func (s *pickupSite) input(edit func(*api.ProjectAgentAutoPickupInput)) api.UpdateProjectAgentsInput {
	s.t.Helper()
	column := s.column["To do"]
	in := api.ProjectAgentAutoPickupInput{Enabled: true, AgentId: &s.calvin.Id, ColumnId: &column, MaxConcurrent: 1, BlockerMode: api.AutoPickupBlockerDoneColumn}
	if edit != nil {
		edit(&in)
	}
	now := s.settings()
	return api.UpdateProjectAgentsInput{Instructions: now.Instructions, Repositories: []api.ProjectAgentNotesInput{}, ExpectedVersion: now.Version, AutoPickup: &in}
}

func (s *pickupSite) save(actor string, edit func(*api.ProjectAgentAutoPickupInput)) api.ProjectAgentSettings {
	s.t.Helper()
	return decode[api.ProjectAgentSettings](s.site, s.send(actor, "PUT", "/projects/AP/agents", s.input(edit)), 200)
}

func (s *pickupSite) blocks(from, to api.Issue) {
	s.t.Helper()
	decode[api.IssueLink](s.site, s.send(s.owner, "POST", "/issues/"+from.Id+"/links", api.LinkIssueInput{TargetId: to.Id, Kind: "blocks"}), 201)
}

func (s *pickupSite) move(i api.Issue, column string) {
	s.t.Helper()
	s.exec(`UPDATE issues SET column_id=$2,done_at=CASE WHEN $3='Done' THEN now() END WHERE id=$1`, i.Id, s.column[column], column)
}

func (s *pickupSite) tick(want int) {
	s.t.Helper()
	if got, err := s.service.TickAutoPickup(s.t.Context()); err != nil || got != want {
		s.t.Fatalf("started %d sessions, want %d: %v", got, want, err)
	}
}

func (s *pickupSite) view(i api.Issue) *api.IssueAutoPickup {
	s.t.Helper()
	return decode[api.IssueDelegation](s.site, s.get(s.viewer, "/issues/"+i.Id+"/delegation"), 200).AutoPickup
}

func (s *pickupSite) state(i api.Issue, want api.IssueAutoPickupState) api.IssueAutoPickup {
	s.t.Helper()
	got := s.view(i)
	if got == nil || got.State != want {
		s.t.Fatalf("want %s, got %+v", want, got)
	}
	return *got
}

// sessions names the issues that have an unfinished session.
func (s *pickupSite) sessions() string {
	s.t.Helper()
	return s.value(`SELECT coalesce(string_agg(i.title,' ' ORDER BY i.number),'') FROM agent_sessions s JOIN issues i ON i.id=s.issue_id
		WHERE s.state IN ('queued','working','needs_reply')`)
}

// end moves the latest session of an issue to its last step.
func (s *pickupSite) end(i api.Issue, last api.AgentStep) {
	s.t.Helper()
	session := s.value(`SELECT id FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, i.Id)
	s.advance(session, step(api.AgentStepStart))
	s.advance(session, step(last))
}

func TestAutoPickupStartsUnblockedIssues(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	first, second, epic, elsewhere := s.issue(s.p, "First"), s.issue(s.p, "Second"), s.issue(s.p, "Epic"), s.issue(s.p, "Elsewhere")
	s.blocks(first, second)
	s.exec(`UPDATE issues SET type='epic' WHERE id=$1`, epic.Id)
	s.move(elsewhere, "In progress")
	s.tick(0)
	if s.view(first) != nil {
		t.Fatal("auto-pickup is off, but the issue shows it")
	}

	s.save(s.member, nil)
	if got := s.state(first, api.AutoPickupReady); got.Agent == nil || got.Agent.Name != "Calvin" || got.MaxConcurrent != 1 || got.ActiveSessions != 0 {
		t.Fatalf("%+v", got)
	}
	if got := s.state(second, api.AutoPickupWaitingOnBlockers); len(got.Blockers) != 1 || got.Blockers[0].Key != first.Key || got.Blockers[0].ColumnName != "To do" || got.Blockers[0].SessionState != nil {
		t.Fatalf("%+v", got)
	}
	if s.view(epic) != nil || s.view(elsewhere) != nil {
		t.Fatal("an issue that is never picked up shows auto-pickup")
	}

	revision := s.value(`SELECT revision::text FROM projects`)
	s.tick(1)
	if got := s.sessions(); got != "First" {
		t.Fatal(got)
	}
	s.check(`SELECT revision=$1::bigint+1 FROM projects`, revision)
	// It is recorded under the person who saved the settings.
	s.check(`SELECT delegated_by=$1 AND agent_id=$2 AND state='queued' FROM agent_sessions`, s.member, s.calvin.Id)
	s.check(`SELECT actor_id=$1 AND source='agent' FROM issue_history WHERE action='delegate'`, s.member)
	s.check(`SELECT count(*)=1 AND bool_and(actor_id=$1 AND subject='AP-1' AND detail='Auto-picked by Calvin' AND source='agent') FROM audit_log WHERE action='agent.auto_picked'`, s.member)
	s.check(`SELECT count(*)=0 FROM audit_log WHERE action='agent.delegated'`)
	view := decode[api.IssueDelegation](s.site, s.get(s.viewer, "/issues/"+first.Id+"/delegation"), 200)
	if view.AutoPickup != nil || view.Session == nil || s.detail(view.Session.Id).Activities[0].Text != "Auto-picked by Calvin." {
		t.Fatalf("%+v", view)
	}
	// Auto-pickup never moves the issue itself.
	if got := s.reload(first); got.ColumnId != s.column["To do"] || got.Delegate == nil {
		t.Fatalf("%+v", got)
	}

	// A finished session is not enough: the blocker must be in a done column.
	s.end(first, api.AgentStepResult)
	s.tick(0)
	if got := s.state(second, api.AutoPickupWaitingOnBlockers); got.Blockers[0].SessionState == nil || *got.Blockers[0].SessionState != api.AgentSessionDone {
		t.Fatalf("%+v", got)
	}
	s.move(first, "Done")
	s.state(second, api.AutoPickupReady)
	s.tick(1)
	if got := s.sessions(); got != "Second" {
		t.Fatal(got)
	}
	s.check(`SELECT count(*)=1 FROM agent_activities WHERE body='Auto-picked by Calvin (all blockers resolved).'`)

	// A failure is never repeated by itself.
	s.end(second, api.AgentStepError)
	s.tick(0)
	if s.view(second) != nil {
		t.Fatal("an issue that had its turn still shows auto-pickup")
	}
}

func TestAutoPickupBlockerModes(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	a, b, c, last := s.issue(s.p, "A"), s.issue(s.p, "B"), s.issue(s.p, "C"), s.issue(s.p, "Last")
	for _, i := range []api.Issue{a, b, c} {
		s.move(i, "In progress")
		s.blocks(i, last)
	}
	s.save(s.member, func(in *api.ProjectAgentAutoPickupInput) { in.BlockerMode = api.AutoPickupBlockerSessionDone })
	names := func() string {
		var out []string
		for _, blocker := range s.state(last, api.AutoPickupWaitingOnBlockers).Blockers {
			out = append(out, blocker.Title)
		}
		return strings.Join(out, " ")
	}
	if got := names(); got != "A B C" {
		t.Fatal(got)
	}
	s.delegate(s.owner, a, s.calvin)
	s.end(a, api.AgentStepResult)
	s.move(b, "Done")
	if got := names(); got != "C" {
		t.Fatal(got)
	}
	// Neither a deleted link nor a deleted blocker counts.
	s.exec(`UPDATE issues SET deleted_at=now() WHERE id=$1`, c.Id)
	s.state(last, api.AutoPickupReady)
	// Only the latest session says whether the blocker is resolved.
	s.exec(`UPDATE agent_sessions SET created_at=now()-interval '1 hour'`)
	s.delegate(s.owner, a, s.calvin)
	if got := names(); got != "A" {
		t.Fatal(got)
	}
	s.end(a, api.AgentStepError)
	s.tick(0)
	s.exec(`UPDATE issue_links SET deleted_at=now() WHERE source_id=$1`, a.Id)
	s.tick(1)
	if got := s.sessions(); got != "Last" {
		t.Fatal(got)
	}
	// The other direction of a link, and other kinds, block nothing.
	d, e := s.issue(s.p, "D"), s.issue(s.p, "E")
	s.blocks(d, e)
	decode[api.IssueLink](s.site, s.send(s.owner, "POST", "/issues/"+d.Id+"/links", api.LinkIssueInput{TargetId: e.Id, Kind: "relates"}), 201)
	if got := s.state(d, api.AutoPickupAtCapacity); len(got.Blockers) != 0 || got.ActiveSessions != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestAutoPickupCapacityAndOrder(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	var issues []api.Issue
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		issues = append(issues, s.issue(s.p, title))
	}
	// The order on the board decides, not the age.
	s.exec(`UPDATE issues SET rank=(SELECT min(rank) FROM issues)-1 WHERE id=$1`, issues[4].Id)
	// What people started counts, too.
	manual := s.issue(s.p, "Manual")
	s.delegate(s.member, manual, s.calvin)
	s.save(s.owner, func(in *api.ProjectAgentAutoPickupInput) { in.MaxConcurrent = 3 })

	// Several workers together never start more than that.
	var group sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for range 4 {
		group.Go(func() {
			n, err := s.service.TickAutoPickup(t.Context())
			mu.Lock()
			defer mu.Unlock()
			if total += n; err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if got := s.sessions(); total != 2 || got != "One Five Manual" {
		t.Fatal(total, got)
	}
	if got := s.state(issues[1], api.AutoPickupAtCapacity); got.ActiveSessions != 3 || got.MaxConcurrent != 3 {
		t.Fatalf("%+v", got)
	}
	s.end(manual, api.AgentStepResult)
	s.tick(1)
	if got := s.sessions(); got != "One Two Five" {
		t.Fatal(got)
	}
}

func TestAutoPickupNeedsItsAgentAndPerson(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	i := s.issue(s.p, "One")
	s.save(s.member, nil)
	pause := func(paused bool, version int64) {
		t.Helper()
		decode[api.AgentProfile](s.site, s.send(s.owner, "PUT", "/admin/agents/"+s.calvin.Id+"/paused", api.PauseAgentInput{Paused: paused, ExpectedVersion: version}), 200)
	}
	pause(true, 1)
	if got := s.settings().AutoPickup; !got.Enabled || got.AgentId == nil {
		t.Fatalf("pausing the agent changed the settings: %+v", got)
	}
	s.state(i, api.AutoPickupPaused)
	s.tick(0)
	pause(false, 2)
	s.state(i, api.AutoPickupReady)

	blocked := func(says string) {
		t.Helper()
		if got := s.state(i, api.AutoPickupUnavailable); got.Reason == nil || !strings.Contains(*got.Reason, says) {
			t.Fatalf("%+v", got)
		}
		s.tick(0)
	}
	s.exec(`UPDATE memberships SET active=false WHERE user_id=$1`, s.member)
	blocked("member set up auto-pickup but can no longer edit issues")
	s.exec(`UPDATE memberships SET active=true,role='viewer' WHERE user_id=$1`, s.member)
	blocked("can no longer edit issues")
	s.exec(`UPDATE memberships SET role='member' WHERE user_id=$1`, s.member)
	s.exec(`UPDATE agent_profiles SET provider='gone'`)
	blocked("no AI provider")
	s.exec(`UPDATE agent_profiles SET provider='anthropic'`)
	off := agents.NewService(s.db, agents.Options{Runner: agents.RunnerOff})
	if n, err := off.TickAutoPickup(t.Context()); n != 0 || err != nil {
		t.Fatal(n, err)
	}

	// Taking the project away, or the whole agent, turns auto-pickup off.
	in := input("Calvin")
	decode[api.AgentProfile](s.site, s.send(s.owner, "PUT", "/admin/agents/"+s.calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 3}), 200)
	if got := s.settings(); got.AutoPickup.Enabled || got.AutoPickup.AgentId != nil || got.AutoPickup.ColumnId == nil || len(got.Agents) != 0 {
		t.Fatalf("%+v", got)
	}
	in = input("Calvin", s.p)
	decode[api.AgentProfile](s.site, s.send(s.owner, "PUT", "/admin/agents/"+s.calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 4}), 200)
	if s.settings().AutoPickup.Enabled {
		t.Fatal("auto-pickup came back by itself")
	}
	s.save(s.member, nil)
	in.Instructions = "Something else."
	decode[api.AgentProfile](s.site, s.send(s.owner, "PUT", "/admin/agents/"+s.calvin.Id, api.UpdateAgentInput{Agent: in, ExpectedVersion: 5}), 200)
	if !s.settings().AutoPickup.Enabled {
		t.Fatal("an unrelated edit turned auto-pickup off")
	}
	decode[api.BatchResult](s.site, s.send(s.owner, "DELETE", "/admin/agents/"+s.calvin.Id, api.ExpectedVersion{ExpectedVersion: 6}), 200)
	if got := s.settings().AutoPickup; got.Enabled || got.AgentId != nil {
		t.Fatalf("%+v", got)
	}
	s.tick(0)
}

// A failing session costs the issue its only turn, so a workspace that cannot
// run anything yet starts nothing.
func TestAutoPickupChecksWhatARealRunNeeds(t *testing.T) {
	s := setupPickup(t, agents.RunnerAuto)
	i := s.issue(s.p, "One")
	s.save(s.member, nil)
	blocked := func(says string) {
		t.Helper()
		if got := s.state(i, api.AutoPickupUnavailable); got.Reason == nil || !strings.Contains(*got.Reason, says) {
			t.Fatalf("%+v", got)
		}
		s.tick(0)
	}
	blocked("No sandbox is connected")
	s.exec(`INSERT INTO agent_settings(workspace_id,provider,config,credentials_ciphertext,connected_by,connected_at)
		VALUES ($1,'instabox','{}','x',$2,now()) ON CONFLICT (workspace_id) DO UPDATE SET provider='instabox',credentials_ciphertext='x',connected_by=$2,connected_at=now()`, s.ws, s.owner)
	s.exec(`UPDATE agent_profiles SET key_name=''`)
	blocked("no InstaBox key name")
	s.exec(`UPDATE agent_profiles SET key_name='CALVIN_KEY'`)
	blocked("GitHub is not connected")
	repo := s.repository(1, "acme/web", "main", s.p)
	s.exec(`UPDATE github_connections SET app_id=1,private_key_ciphertext='x',connected_by=$1,connected_at=now()`, s.owner)
	s.exec(`UPDATE github_repositories SET available=false WHERE id=$1`, repo)
	blocked("no linked GitHub repository")
	s.exec(`UPDATE github_repositories SET available=true WHERE id=$1`, repo)
	for n := range int64(8) {
		s.repository(n+2, "acme/r"+string(rune('a'+n)), "main", s.p)
	}
	blocked("9 linked GitHub repositories")
	s.exec(`UPDATE github_repositories SET available=false WHERE external_id=9`)
	s.state(i, api.AutoPickupReady)
	s.tick(1)
}

// One project that cannot be served does not hold up the next one.
func TestAutoPickupGoesOnAfterAnError(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.issue(s.p, "One")
	s.save(s.member, nil)
	other := s.project("OT", api.Workspace)
	helper := s.agent("Huang", other)
	s.issue(other, "Two")
	column := s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='To do'`, other.Id)
	decode[api.ProjectAgentSettings](s.site, s.send(s.owner, "PUT", "/projects/OT/agents", api.UpdateProjectAgentsInput{ExpectedVersion: 1, Repositories: []api.ProjectAgentNotesInput{},
		AutoPickup: &api.ProjectAgentAutoPickupInput{Enabled: true, AgentId: &helper.Id, ColumnId: &column, MaxConcurrent: 1, BlockerMode: api.AutoPickupBlockerDoneColumn}}), 200)
	s.exec(`CREATE FUNCTION refuse_one() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken'; END $$`)
	s.exec(`CREATE TRIGGER refuse_one BEFORE INSERT ON agent_sessions FOR EACH ROW WHEN (NEW.project_id='` + s.p.Id + `') EXECUTE FUNCTION refuse_one()`)
	n, err := s.service.TickAutoPickup(t.Context())
	if n != 1 || err == nil || !strings.Contains(err.Error(), s.p.Id) || s.sessions() != "Two" {
		t.Fatal(n, err, s.sessions())
	}
	s.exec(`DROP TRIGGER refuse_one ON agent_sessions`)
	s.tick(1)
}

func TestAutoPickupColumnGoesAway(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	s.issue(s.p, "One")
	s.save(s.member, func(in *api.ProjectAgentAutoPickupInput) {
		column := s.column["In progress"]
		in.ColumnId = &column
	})
	s.exec(`UPDATE columns SET category='done' WHERE id=$1`, s.column["In progress"])
	got := s.settings()
	if got.AutoPickup.Enabled || got.AutoPickup.ColumnId != nil || got.AutoPickup.AgentId == nil {
		t.Fatalf("%+v", got.AutoPickup)
	}
	names := []string{}
	for _, c := range got.Columns {
		names = append(names, c.Name+"="+string(c.Category))
	}
	if want := []string{"To do=todo", "In progress=done", "In review=active", "Done=done"}; !slices.Equal(names, want) {
		t.Fatal(names)
	}
}

func TestAutoPickupWorkflowTransitionsAndReviewerValidation(t *testing.T) {
	s := setupPickup(t, agents.RunnerFake)
	inProgress := s.column["In progress"]
	inReview := s.value(`SELECT id FROM columns WHERE project_id=$1 AND name='In review'`, s.p.Id)
	done := s.column["Done"]
	rounds := 4
	merge := true

	// Reviewer requires all three workflow columns.
	res := s.send(s.member, "PUT", "/projects/AP/agents", s.input(func(in *api.ProjectAgentAutoPickupInput) {
		in.ReviewerAgentId = &s.calvin.Id
	}))
	if res.status != 400 {
		t.Fatalf("status = %d, want 400: %s", res.status, res.body)
	}

	saved := s.save(s.member, func(in *api.ProjectAgentAutoPickupInput) {
		in.InProgressColumnId = &inProgress
		in.ReviewColumnId = &inReview
		in.DoneColumnId = &done
		in.ReviewerAgentId = &s.calvin.Id
		in.MaxReviewRounds = &rounds
		in.MergeOnApprove = &merge
	})
	if saved.AutoPickup.InProgressColumnId == nil || *saved.AutoPickup.InProgressColumnId != inProgress ||
		saved.AutoPickup.ReviewColumnId == nil || *saved.AutoPickup.ReviewColumnId != inReview ||
		saved.AutoPickup.DoneColumnId == nil || *saved.AutoPickup.DoneColumnId != done ||
		saved.AutoPickup.ReviewerAgentId == nil || *saved.AutoPickup.ReviewerAgentId != s.calvin.Id ||
		saved.AutoPickup.MaxReviewRounds != 4 || !saved.AutoPickup.MergeOnApprove {
		t.Fatalf("unexpected saved auto-pickup: %+v", saved.AutoPickup)
	}

	// Picking up moves the issue to In progress; finishing moves it to In review;
	// next tick picks it up for review.
	first := s.issue(s.p, "Task 1")
	s.tick(1)
	if col := s.value(`SELECT column_id FROM issues WHERE id=$1`, first.Id); col != inProgress {
		t.Fatalf("after pickup column = %s, want In progress (%s)", col, inProgress)
	}
	s.end(first, api.AgentStepResult)
	if col := s.value(`SELECT column_id FROM issues WHERE id=$1`, first.Id); col != inReview {
		t.Fatalf("after worker done column = %s, want In review (%s)", col, inReview)
	}
	s.tick(1)
	if role := s.value(`SELECT role FROM agent_sessions WHERE issue_id=$1 ORDER BY created_at DESC LIMIT 1`, first.Id); role != "review" {
		t.Fatalf("latest session role = %q, want review", role)
	}

	// Changing Done column away from done category clears done_column_id and reviewer_agent_id.
	s.exec(`UPDATE columns SET category='active' WHERE id=$1`, done)
	after := s.settings()
	if after.AutoPickup.DoneColumnId != nil || after.AutoPickup.ReviewerAgentId != nil {
		t.Fatalf("expected done column and reviewer cleared, got %+v", after.AutoPickup)
	}
}
