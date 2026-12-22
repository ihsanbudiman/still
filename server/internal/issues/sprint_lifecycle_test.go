package issues_test

import (
	"slices"
	"testing"
	"time"

	"still/internal/api"
)

func lifecycleFields(name string) fields {
	return fields{"name": name, "goal": "", "startDate": nil, "endDate": nil, "timezone": "UTC", "nonWorkingDays": []int{7, 6}}
}

func lifecycleStart(plan api.Sprint, revision int64) fields {
	in := lifecycleFields(plan.Name)
	in["startDate"], in["endDate"] = "2020-01-01", "2020-01-14"
	in["expectedVersion"], in["expectedProjectRevision"] = plan.Version, revision
	return in
}

func (s *site) lifecyclePlan(t *testing.T, b api.Board, name string) api.Sprint {
	t.Helper()
	return decode[api.Sprint](t, s.request(s.admin, "/projects/"+b.Project.Key+"/sprints", "plan-"+name, lifecycleFields(name)), 201)
}

func (s *site) lifecycleCard(t *testing.T, b api.Board, plan api.Sprint, name string, column int) api.Issue {
	t.Helper()
	return decode[api.Issue](t, s.request(s.admin, "/projects/"+b.Project.Key+"/issues", "issue-"+name,
		fields{"title": name, "columnId": b.Columns[column].Id, "sprintId": plan.Id}), 201)
}

func (s *site) lifecycleOptions(t *testing.T, b api.Board) api.IssueOptions {
	t.Helper()
	return decode[api.IssueOptions](t, s.request(s.admin, "/projects/"+b.Project.Key+"/issue-options", "", nil), 200)
}

func TestSprintLifecycleAccessScheduleAndReplays(t *testing.T) {
	s := setup(t)
	lead := s.person(t, s.admin.workspace, "viewer")
	member := s.person(t, s.admin.workspace, "member")
	hidden := s.person(t, s.admin.workspace, "admin")
	outsider := s.person(t, "", "admin")
	b := s.project(t, "LC", lead, api.Private)
	const path = "/projects/LC/sprints"
	input := lifecycleFields("  Planned  ")
	input["nonWorkingDays"] = []int{}
	create := func(a account) response { return s.request(a, path, "create", input) }
	for a, status := range map[account]int{lead: 403, member: 404, hidden: 404, outsider: 404, {}: 401} {
		expect(t, create(a), status)
	}
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", member.workspace, b.Project.Id, member.id)
	first := create(member)
	plan := decode[api.Sprint](t, first, 201)
	if first != create(member) || plan.Name != "Planned" || plan.NonWorkingDays == nil || len(plan.NonWorkingDays) != 0 || plan.Version != 1 || plan.StartDate != nil {
		t.Fatal("bad plan or replay", plan)
	}
	expect(t, s.request(member, path, "duplicate", lifecycleFields("pLANNED")), 409)
	visible := decode[api.IssueOptions](t, s.request(lead, "/projects/LC/issue-options", "", nil), 200)
	if len(visible.Sprints) != 1 || visible.Sprints[0].NonWorkingDays == nil {
		t.Fatal("directory lost the empty calendar")
	}
	foreign := s.project(t, "ZZ", s.admin, api.Workspace)
	edit := lifecycleFields("Later")
	edit["expectedVersion"] = plan.Version
	expect(t, s.send(member, "PUT", "/projects/ZZ/sprints/"+plan.Id, "foreign", edit), 404)
	expect(t, s.send(member, "DELETE", "/projects/ZZ/sprints/"+plan.Id, "foreign", api.SprintDelete{ExpectedVersion: 1, ExpectedProjectRevision: foreign.Project.Revision}), 404)
	startPath := "/sprints/" + plan.Id + "/start"
	in := lifecycleStart(plan, visible.Project.Revision)
	in["startDate"], in["endDate"], in["timezone"] = "2099-06-01", "2099-06-30", "Asia/Jakarta"
	start := func(a account) response { return s.request(a, startPath, "start", in) }
	for a, status := range map[account]int{lead: 403, hidden: 404, outsider: 404, member: 409} {
		expect(t, start(a), status)
	}
	card := s.lifecycleCard(t, b, plan, "Scope", 0)
	expect(t, start(member), 409) // old confirmation
	in["expectedProjectRevision"] = s.lifecycleOptions(t, b).Project.Revision
	starts := concurrent(4, func(int) response { return start(member) })
	active := decode[api.Sprint](t, starts[0], 200)
	for _, r := range starts {
		if r != starts[0] {
			t.Fatal("same-key starts diverged")
		}
	}
	if active.Version != 2 || active.State != api.SprintActive || !active.BaselineAt.Equal(time.Date(2099, 5, 31, 17, 0, 0, 0, time.UTC)) || !slices.Equal(active.NonWorkingDays, []int{6, 7}) {
		t.Fatal("incorrect scheduled baseline", active)
	}
	edit["startDate"], edit["endDate"], edit["timezone"] = "2099-06-03", in["endDate"], in["timezone"]
	update := func() response { return s.send(member, "PUT", path+"/"+plan.Id, "edit", edit) }
	expect(t, update(), 409) // stale version
	edit["expectedVersion"] = active.Version
	edit["startDate"] = "2020-01-01"
	expect(t, update(), 409) // cannot reschedule across history
	edit["startDate"] = "2099-06-03"
	updated := update()
	revised := decode[api.Sprint](t, updated, 200)
	if !revised.StartedAt.Equal(*active.StartedAt) || !revised.BaselineAt.Equal(active.BaselineAt.AddDate(0, 0, 2)) ||
		updated != update() || starts[0] != start(member) || create(member) != first {
		t.Fatal("reschedule or replay changed the original activation")
	}
	expect(t, s.send(member, "PATCH", issuePath(card), "early", fields{"changes": []fields{patch("points", nil, 3)}}), 200)
	rev := s.lifecycleOptions(t, b).Project.Revision
	complete := api.SprintComplete{ExpectedVersion: revised.Version, ExpectedProjectRevision: rev}
	expect(t, s.request(member, "/sprints/"+plan.Id+"/complete", "early-close", complete), 409)
	expect(t, s.send(member, "DELETE", path+"/"+plan.Id, "active", api.SprintDelete{ExpectedVersion: revised.Version, ExpectedProjectRevision: rev}), 409)
	s.assertWorkflow(t, `SELECT revision=6 AND (SELECT count(*) FROM audit_log WHERE actor_id=$2)=3
        AND (SELECT count(*)=1 AND bool_and(b.occurred_at=s.started_at AND b.actor_id=$2 AND b.action='start' AND b.source='api')
            FROM sprint_baseline b JOIN sprints s ON s.id=b.sprint_id)
        AND (SELECT count(*)=1 AND bool_and(e.occurred_at<s.baseline_at AND s.version=3 AND s.event_seq=1)
            FROM sprint_events e JOIN sprints s ON s.id=e.sprint_id) FROM projects WHERE id=$1`, b.Project.Id, member.id)
	s.exec(t, "UPDATE memberships SET role='viewer' WHERE user_id=$1", member.id)
	expect(t, start(member), 403)
	expect(t, update(), 403)
	s.exec(t, "DELETE FROM project_access WHERE user_id=$1", member.id)
	expect(t, start(member), 404)
	expect(t, create(member), 404)
	s.exec(t, "UPDATE memberships SET active=false WHERE user_id=$1", member.id)
	expect(t, create(member), 401)
}

func TestSprintLifecycleCloseCarryDeleteAndRollback(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "CL", a, api.Workspace)
	first, next := s.lifecyclePlan(t, b, "First"), s.lifecyclePlan(t, b, "Next")
	foreign := s.lifecyclePlan(t, s.project(t, "FX", a, api.Private), "Foreign")
	open := s.lifecycleCard(t, b, first, "Open", 0)
	done := s.lifecycleCard(t, b, first, "Done", 3)
	earlier := s.lifecycleCard(t, b, first, "Older", 0)
	later := s.lifecycleCard(t, b, first, "Newer", 3)
	remove := func(i api.Issue) string {
		t.Helper()
		batch := decode[api.BatchResult](t, s.send(a, "DELETE", issuePath(i), "remove-"+i.Id, fields{}), 200)
		return *batch.BatchId
	}
	batch1 := remove(earlier)
	// Exercise multiple bounded transfer batches, including tombstones that
	// were not live for the baseline and status-independent rank checks.
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,sprint_id)
        SELECT p.workspace_id,p.id,p.next_issue_no+n-1,'Extra',$2,p.lead_id,r.last_rank+n*1048576::bigint,$3
        FROM projects p CROSS JOIN (SELECT max(rank) AS last_rank FROM issues WHERE project_id=$1) r
        CROSS JOIN generate_series(1,70) n WHERE p.id=$1`,
		b.Project.Id, b.Columns[0].Id, first.Id)
	s.exec(t, "UPDATE projects SET next_issue_no=next_issue_no+70 WHERE id=$1", b.Project.Id)
	options := func() api.IssueOptions { return s.lifecycleOptions(t, b) }
	rev := options().Project.Revision
	start := func() response {
		return s.request(a, "/sprints/"+first.Id+"/start", "activate", lifecycleStart(first, rev))
	}
	s.exec(t, "ALTER TABLE sprint_baseline ADD CONSTRAINT reject_capture CHECK(false)")
	expect(t, start(), 500)
	s.exec(t, "ALTER TABLE sprint_baseline DROP CONSTRAINT reject_capture")
	s.assertWorkflow(t, `SELECT state='planned' AND version=1 AND started_at IS NULL AND NOT EXISTS(SELECT FROM audit_log WHERE action='sprint.start')
        AND NOT EXISTS(SELECT FROM idempotency_keys WHERE key='activate') FROM sprints WHERE id=$1`, first.Id)
	active := decode[api.Sprint](t, start(), 200)
	if !active.StartedAt.Equal(*active.BaselineAt) {
		t.Fatal("past date backdated the sprint")
	}
	in := api.SprintComplete{ExpectedVersion: active.Version, ExpectedProjectRevision: options().Project.Revision, CarryToSprintId: &next.Id}
	batch2 := remove(later)
	closeSprint := func() response { return s.request(a, "/sprints/"+first.Id+"/complete", "finish", in) }
	expect(t, closeSprint(), 409)
	in.ExpectedProjectRevision = options().Project.Revision
	in.CarryToSprintId = &foreign.Id
	expect(t, closeSprint(), 404)
	in.CarryToSprintId = &first.Id
	expect(t, closeSprint(), 409)
	in.CarryToSprintId = &next.Id
	// Fail at the receipt, after closing, carrying, auditing and advancing.
	s.exec(t, `ALTER TABLE idempotency_keys ADD CONSTRAINT fail_close CHECK(key<>'finish' OR status IS NULL)`)
	expect(t, closeSprint(), 500)
	s.exec(t, "ALTER TABLE idempotency_keys DROP CONSTRAINT fail_close")
	s.assertWorkflow(t, `SELECT state='active' AND completed_at IS NULL AND version=2 AND event_seq=1
        AND (SELECT count(*) FROM issues WHERE sprint_id=$1)=74
        AND NOT EXISTS(SELECT FROM issue_history WHERE action='sprint.complete')
        AND NOT EXISTS(SELECT FROM audit_log WHERE action='sprint.complete') FROM sprints WHERE id=$1`, first.Id)
	result := closeSprint()
	closed := decode[api.Sprint](t, result, 200)
	if closed.CompletedAt == nil || closed.State != api.SprintCompleted || closed.Version != 3 || closeSprint() != result {
		t.Fatal("close failed", closed)
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM sprint_baseline)=73 AND (SELECT count(*) FROM sprint_events)=1
        AND (SELECT count(*)=73 AND bool_and(before_state->>'sprint_name'='First'
            AND (before_state->>'rank')=(after_state->>'rank') AND (before_state->'done_at')=(after_state->'done_at')
            AND (after_state->>'position_version')::int=(before_state->>'position_version')::int+1)
            FROM issue_history WHERE action='sprint.complete')
        AND (SELECT count(*) FROM issue_history WHERE action='sprint.complete' AND after_state->>'sprint_name'='Next')=71
        AND (SELECT count(*) FROM audit_log WHERE action='sprint.complete')=1
        AND (SELECT count(*) FROM issues WHERE sprint_id=$1)=1 AND (SELECT count(*) FROM issues WHERE sprint_id=$2)=71
        AND (SELECT count(*) FROM issues WHERE sprint_id IS NULL AND deleted_at IS NOT NULL AND deletion_batch_id IN ($3,$4))=2`,
		first.Id, next.Id, batch1, batch2)
	retained := s.detail(t, done)
	if retained.SprintId == nil || *retained.SprintId != first.Id || !retained.DoneAt.Equal(*done.DoneAt) || retained.PositionVersion != done.PositionVersion {
		t.Fatal("finished card changed at close")
	}
	bad := lifecycleFields("Changed")
	bad["expectedVersion"] = closed.Version
	expect(t, s.send(a, "PUT", "/projects/CL/sprints/"+closed.Id, "closed", bad), 409)
	del := api.SprintDelete{ExpectedVersion: next.Version, ExpectedProjectRevision: options().Project.Revision}
	batch3 := remove(open)
	drop := func() response { return s.send(a, "DELETE", "/projects/CL/sprints/"+next.Id, "drop", del) }
	expect(t, drop(), 409)
	del.ExpectedProjectRevision = options().Project.Revision
	s.exec(t, `ALTER TABLE audit_log ADD CONSTRAINT fail_delete CHECK(action<>'sprint.delete')`)
	expect(t, drop(), 500)
	s.exec(t, "ALTER TABLE audit_log DROP CONSTRAINT fail_delete")
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM issues WHERE sprint_id=$1)=71 AND NOT EXISTS(SELECT FROM issue_history WHERE action='sprint.delete')`, next.Id)
	deleted := drop()
	batch := decode[api.BatchResult](t, deleted, 200)
	if deleted != drop() || batch.AffectedCount != 71 || batch.BatchId != nil {
		t.Fatal("incorrect planned deletion", batch)
	}
	expect(t, s.request(a, "/projects/CL/sprints", "plan-Next", lifecycleFields("Next")), 404)
	s.assertWorkflow(t, `SELECT NOT EXISTS(SELECT FROM sprints WHERE id=$1)
        AND (SELECT count(*)=71 AND bool_and(before_state->>'sprint_name'='Next' AND after_state->>'sprint_id' IS NULL)
            FROM issue_history WHERE action='sprint.delete')
        AND (SELECT count(*) FROM audit_log WHERE action='sprint.delete')=1`, next.Id)
	for _, item := range []struct {
		batch string
		card  api.Issue
	}{{batch2, later}, {batch1, earlier}, {batch3, open}} {
		expect(t, s.request(a, "/delete-batches/"+item.batch+"/restore", "restore-"+item.batch, fields{}), 200)
		if got := s.detail(t, item.card); got.SprintId != nil || item.card.DoneAt != nil && !got.DoneAt.Equal(*item.card.DoneAt) {
			t.Fatal("restore resurrected a closed or deleted assignment")
		}
	}
	s.assertWorkflow(t, `SELECT event_seq=1 AND (SELECT count(*) FROM sprint_events)=1 AND
        (SELECT count(*) FROM sprint_baseline)=73 FROM sprints WHERE id=$1`, first.Id)
}

func TestSprintLifecycleCompetingStartsAndMoveAtClose(t *testing.T) {
	s := setup(t)
	b := s.project(t, "RC", s.admin, api.Workspace)
	plans := []api.Sprint{s.lifecyclePlan(t, b, "Red"), s.lifecyclePlan(t, b, "Blue")}
	cards := []api.Issue{s.lifecycleCard(t, b, plans[0], "Red", 0), s.lifecycleCard(t, b, plans[1], "Blue", 0)}
	options := func() api.IssueOptions { return s.lifecycleOptions(t, b) }
	rev := options().Project.Revision
	start := func(i int, revision int64) response {
		return s.request(s.admin, "/sprints/"+plans[i].Id+"/start", "start-"+plans[i].Id, lifecycleStart(plans[i], revision))
	}
	attempts := concurrent(2, func(i int) response { return start(i, rev) })
	winner := 0
	if attempts[1].status == 200 {
		winner = 1
	}
	active := decode[api.Sprint](t, attempts[winner], 200)
	expect(t, attempts[1-winner], 409)
	directory := options()
	expect(t, start(1-winner, directory.Project.Revision), 409)
	if len(directory.Sprints) != 2 || directory.Sprints[0].Id != active.Id || directory.Project.Revision != rev+1 {
		t.Fatal("competing starts did not serialize")
	}
	card := cards[winner]
	complete := api.SprintComplete{ExpectedVersion: active.Version, ExpectedProjectRevision: directory.Project.Revision}
	closeSprint := func() response { return s.request(s.admin, "/sprints/"+active.Id+"/complete", "close", complete) }
	results := concurrent(2, func(i int) response {
		if i == 0 {
			return closeSprint()
		}
		return s.request(s.admin, movePath(card), "done", rankedMove(card, b, 3, nil))
	})
	if results[0].status == 200 {
		expect(t, results[1], 409)
		s.assertWorkflow(t, `SELECT sprint_id IS NULL AND done_at IS NULL AND position_version=2 AND NOT EXISTS(SELECT FROM sprint_events)
            FROM issues WHERE id=$1`, card.Id)
	} else {
		expect(t, results[0], 409)
		expect(t, results[1], 200)
		complete.ExpectedProjectRevision = options().Project.Revision
		expect(t, closeSprint(), 200)
		s.assertWorkflow(t, `SELECT sprint_id=$2 AND done_at IS NOT NULL AND position_version=2
            AND (SELECT count(*)=1 AND bool_and(action='complete' AND occurred_at<=s.completed_at)
            FROM sprint_events e JOIN sprints s ON e.sprint_id=s.id) FROM issues WHERE id=$1`, card.Id, active.Id)
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM sprint_baseline)=1 AND (SELECT count(*) FROM audit_log WHERE action='sprint.start')=1
        AND (SELECT count(*) FROM audit_log WHERE action='sprint.complete')=1 AND NOT EXISTS(SELECT FROM sprints WHERE state='active')`)
	second := decode[api.Sprint](t, start(1-winner, options().Project.Revision), 200)
	expect(t, s.request(s.admin, "/sprints/"+second.Id+"/complete", "close-second", api.SprintComplete{
		ExpectedVersion: second.Version, ExpectedProjectRevision: options().Project.Revision}), 200)
	s.lifecyclePlan(t, b, "Undated")
	earlier := lifecycleFields("Dated")
	earlier["startDate"], earlier["endDate"] = "2026-12-14", "2026-12-25"
	expect(t, s.request(s.admin, "/projects/RC/sprints", "dated", earlier), 201)
	sorted := options().Sprints
	if len(sorted) != 4 || sorted[0].Name != "Dated" || sorted[1].Name != "Undated" || sorted[2].Id != second.Id || sorted[3].Id != active.Id {
		t.Fatalf("wrong sprint directory order: %+v", sorted)
	}
}
