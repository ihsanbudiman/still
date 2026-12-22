package issues_test

import (
	"fmt"
	"reflect"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

// Replay only immutable inputs, then compare every card's nullable estimate
// and completion state with an independent live recount. In particular, a
// compound edit must form two connected edges, not two overlapping deltas.
func (s *site) eventRecount(t *testing.T, sprint api.Sprint, want int) {
	t.Helper()
	type value struct {
		Points *int
		Done   bool
	}
	var actual map[string]value
	var seq int
	err := s.db.QueryRow(t.Context(), `SELECT s.event_seq,coalesce((
		SELECT jsonb_object_agg(i.id,jsonb_build_object('points',i.points,'done',c.category='done'))
		FROM issues i JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
		WHERE i.sprint_id=s.id AND i.deleted_at IS NULL AND i.type IN ('task','story','bug')
	),'{}') FROM sprints s WHERE s.id=$1`, sprint.Id).Scan(&seq, &actual)
	if err != nil || seq != want {
		t.Fatalf("event sequence = %d, want %d: %v", seq, want, err)
	}
	rows, err := s.db.Query(t.Context(), `SELECT 0 AS seq,issue_id,NULL AS before_state,state AS after_state FROM sprint_baseline WHERE sprint_id=$1
		UNION ALL SELECT seq,issue_id,before_state,after_state FROM sprint_events WHERE sprint_id=$1 ORDER BY seq`, sprint.Id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	tracked := make(map[string]value)
	count := 0
	for rows.Next() {
		var n int
		var id string
		var before, after *value
		if err := rows.Scan(&n, &id, &before, &after); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			count++
			if n != count {
				t.Fatalf("sequence gap at %d: got %d", count, n)
			}
		}
		old, present := tracked[id]
		if present != (before != nil) || present && !reflect.DeepEqual(old, *before) {
			t.Fatalf("inconsistent prior state for %s at sequence %d", id, n)
		}
		if after == nil {
			delete(tracked, id)
		} else {
			tracked[id] = *after
		}
	}
	if err := rows.Err(); err != nil || count != want || !reflect.DeepEqual(tracked, actual) {
		t.Fatalf("replay after %d events differs from live recount (%d cards vs %d): %v", count, len(tracked), len(actual), err)
	}
}

func TestSprintEventsCompoundEditsAndPlacement(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EC", s.admin, api.Workspace)
	member := s.person(t, s.admin.workspace, "member")
	plan := s.commandSprint(t, b, "Current")
	next := s.commandSprint(t, b, "Later")
	card := s.commandCard(t, b, plan, "Original", 0)
	other := s.commandCard(t, b, next, "Outside", 3)
	s.child(t, b, api.Subtask, &card, "Not a second card")
	active := s.commandStart(t, b, plan)
	s.eventRecount(t, active, 0)
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(b.actor_id=$2 AND b.source='api' AND b.action='start' AND b.occurred_at=s.started_at
		AND b.state=jsonb_build_object('id',i.id,'key','EC-1','title','Original','type','task','columnId',i.column_id,
		'columnName','To do','points',NULL,'done',false)) FROM sprint_baseline b JOIN sprints s ON s.id=b.sprint_id
		JOIN issues i ON i.id=b.issue_id WHERE s.id=$1`, active.Id, s.admin.id)
	path := issuePath(card)
	mutate := func(key string, count int, changes ...fields) api.Issue {
		t.Helper()
		request := func() response { return s.send(member, "PATCH", path, key, edit(changes...)) }
		rev := s.commandRevision(t, b)
		result := request()
		got := decode[api.Issue](t, result, 200)
		if request() != result || s.commandRevision(t, b) != rev+1 {
			t.Fatal("edit replay advanced state", key)
		}
		s.eventRecount(t, active, count)
		return got
	}
	mutate("rename", 0, patch("title", "Original", "Updated"))
	expect(t, s.send(member, "PUT", path+"/body", "body", api.SaveBodyInput{ExpectedBodyVersion: 1, Body: richtext.Plain("Body only")}), 200)
	mutate("zero", 1, patch("points", nil, 0))
	mutate("clear", 2, patch("points", 0, nil))
	finished := mutate("finish", 4, patch("columnId", card.ColumnId, b.Columns[3].Id), patch("points", nil, 8))
	s.assertWorkflow(t, `SELECT e.actor_id=$2 AND e.source='api.edit' AND e.action='estimate' AND f.action='complete'
		AND e.before_state->'points'='null' AND e.after_state->'points'='8' AND e.after_state=f.before_state
		AND e.after_state->>'columnName'='To do' AND f.after_state->>'columnName'='Done' AND f.after_state->>'title'='Updated'
		AND e.occurred_at=f.occurred_at AND e.occurred_at>=s.started_at AND NOT (e.after_state ? 'body')
		FROM sprint_events e JOIN sprint_events f USING(sprint_id) JOIN sprints s ON s.id=e.sprint_id
		WHERE e.sprint_id=$1 AND e.seq=3 AND f.seq=4`, active.Id, member.id)
	// Changes outside the sprint are not tracked. An addition of a finished
	// issue is one event, not an addition followed by completion.
	planned := commandPlan(other, &active.Id, &finished)
	request := func() response { return s.request(member, issuePath(other)+"/plan", "add", planned) }
	results := concurrent(4, func(int) response { return request() })
	added := decode[api.Issue](t, results[0], 200)
	for _, result := range results {
		if result != results[0] {
			t.Fatal("same-key request diverged")
		}
	}
	if !reflect.DeepEqual(added.DoneAt, other.DoneAt) {
		t.Fatal("planning rewrote a completion time")
	}
	s.eventRecount(t, active, 5)
	added = decode[api.Issue](t, s.request(member, issuePath(other)+"/plan", "reorder", commandPlan(added, &active.Id, nil)), 200)
	if cards := viewCards(t, s, b.Id).Cards; cards[len(cards)-1].Id != added.Id {
		t.Fatal("append did not move the card to the project tail")
	}
	s.eventRecount(t, active, 5)
	leave := mutate("leave", 6, patch("points", 8, 5), patch("sprintId", active.Id, next.Id), patch("columnId", finished.ColumnId, card.ColumnId))
	if leave.DoneAt != nil || leave.PositionVersion != finished.PositionVersion+1 || viewCards(t, s, b.Id).Cards[0].Id != card.Id {
		t.Fatal("compound scalar transfer changed rank, version or completion incorrectly")
	}
	back := mutate("back", 7, patch("points", 5, 3), patch("columnId", card.ColumnId, finished.ColumnId), patch("sprintId", next.Id, active.Id))
	s.assertWorkflow(t, `SELECT array_agg(action ORDER BY seq)=ARRAY['estimate','estimate','estimate','complete','add','remove','add']
		AND bool_and(CASE seq WHEN 5 THEN source='api.plan' AND before_state IS NULL AND after_state->'done'='true'
		WHEN 6 THEN before_state->'points'='8' AND before_state->'done'='true' AND after_state IS NULL
		WHEN 7 THEN before_state IS NULL AND after_state->'points'='3' AND after_state->'done'='true' ELSE true END)
		FROM sprint_events WHERE sprint_id=$1`, active.Id)
	move := rankedMove(back, b, 1, nil)
	move["lane"] = fields{"field": "assigneeId", "expected": nil, "value": member.id}
	moved := decode[api.Issue](t, s.request(member, movePath(back), "grouped", move), 200)
	if moved.DoneAt != nil || moved.SprintId == nil || *moved.SprintId != active.Id || moved.Assignee == nil || moved.Assignee.Id != member.id {
		t.Fatal("grouped reopening lost the sprint or row")
	}
	s.eventRecount(t, active, 8)
	s.assertWorkflow(t, `SELECT source='api.move' AND action='reopen' FROM sprint_events WHERE sprint_id=$1 AND seq=8`, active.Id)
	// Ineligible types cannot retain an assignment, even when no explicit
	// sprint edit accompanies the type change.
	epic := decode[api.Issue](t, s.send(member, "PATCH", issuePath(added), "epic", edit(patch("type", "task", "epic"))), 200)
	if epic.SprintId != nil || epic.PositionVersion != added.PositionVersion+1 {
		t.Fatal("conversion left a sprint on the epic")
	}
	s.eventRecount(t, active, 9)
	expect(t, s.send(member, "PATCH", issuePath(epic), "bug", edit(patch("sprintId", nil, active.Id), patch("type", "epic", "bug"))), 200)
	s.eventRecount(t, active, 10)
}

func TestSprintEventsDeletionBatchesAndWorkflow(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EW", s.admin, api.Workspace)
	plan := s.commandSprint(t, b, "Work")
	epic := s.child(t, b, api.Epic, nil, "Parent")
	first := s.commandCard(t, b, plan, "Before", 1)
	active := s.commandStart(t, b, plan)
	input := api.CreateIssueInput{ColumnId: b.Columns[0].Id, ParentId: &epic.Id, Title: "New", SprintId: &active.Id}
	add := func() response { return s.request(s.admin, "/projects/EW/issues", "add", input) }
	created := add()
	card := decode[api.Issue](t, created, 201)
	if add() != created {
		t.Fatal("create replay changed")
	}
	s.eventRecount(t, active, 1)
	s.child(t, b, api.Subtask, &card, "Inherited")
	copy := decode[api.Issue](t, s.request(s.admin, issuePath(card)+"/duplicate", "duplicate", fields{}), 201)
	s.eventRecount(t, active, 2)
	remove := func() response { return s.send(s.admin, "DELETE", issuePath(copy), "delete", fields{}) }
	deleted := remove()
	old := decode[api.BatchResult](t, deleted, 200)
	if remove() != deleted {
		t.Fatal("delete replay diverged")
	}
	s.eventRecount(t, active, 3)
	bulk := fields{"action": "delete", "items": []fields{{"id": epic.Id}, {"id": first.Id}, {"id": card.Id}}}
	batch := decode[api.BatchResult](t, s.request(s.admin, "/projects/EW/issues/bulk", "bulk", bulk), 200)
	if batch.AffectedCount != 4 {
		t.Fatal("bulk deletion included an independent tombstone or duplicated a child")
	}
	s.eventRecount(t, active, 5)
	restore := func(batch api.BatchResult) response {
		return s.request(s.admin, "/delete-batches/"+*batch.BatchId+"/restore", "restore-"+*batch.BatchId, fields{})
	}
	expect(t, restore(old), 409)
	restored := restore(batch)
	if decode[api.BatchResult](t, restored, 200).AffectedCount != 4 || restore(batch) != restored {
		t.Fatal("restore replay diverged")
	}
	s.eventRecount(t, active, 7)
	const path = "/projects/EW/columns/"
	col := b.Columns[0]
	impact := s.impact(t, b, col)
	update := api.UpdateColumnInput{Name: "Resolved", Category: api.Done, ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: &impact.ProjectRevision}
	expect(t, s.send(s.admin, "PUT", path+col.Id, "recategorize", update), 200)
	s.eventRecount(t, active, 8)
	impact = s.impact(t, b, col)
	reassign := api.DeleteColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision, DestinationId: &b.Columns[1].Id}
	expect(t, s.request(s.admin, path+col.Id+"/delete", "reassign", reassign), 200)
	s.eventRecount(t, active, 9)
	expect(t, restore(old), 200)
	s.eventRecount(t, active, 10)
	s.assertWorkflow(t, `SELECT array_agg(source ORDER BY seq)=ARRAY['api.create','api.duplicate','api.delete','bulk.delete','bulk.delete',
		'api.restore','api.restore','api.workflow.recategorize','api.workflow.reassign','api.restore']
		AND bool_and(CASE seq WHEN 8 THEN action='complete' AND before_state->>'columnName'='To do' AND after_state->>'columnName'='Resolved'
		WHEN 9 THEN action='reopen' AND before_state->>'columnName'='Resolved' AND after_state->>'columnName'='In progress'
		WHEN 10 THEN action='add' AND after_state->>'columnName'='In progress' ELSE true END)
		FROM sprint_events WHERE sprint_id=$1`, active.Id)
}

func TestSprintEventsBulkRollbackAcrossChunks(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EB", s.admin, api.Workspace)
	plan := s.commandSprint(t, b, "Large")
	// Exercise both the history and event batch boundaries. The document
	// stays in the database and never appears in report state.
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,sprint_id,number,title,description,body,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,$2,n,'Card '||n,repeat('x',20000),jsonb_build_object('text',repeat('x',20000)),
		c.id,p.lead_id,n*65536 FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
		CROSS JOIN generate_series(1,66) n WHERE p.id=$1`, b.Project.Id, plan.Id)
	s.exec(t, `UPDATE projects SET next_issue_no=67 WHERE id=$1`, b.Project.Id)
	active := s.commandStart(t, b, plan)
	s.eventRecount(t, active, 0)
	var ids []string
	if err := s.db.QueryRow(t.Context(), `SELECT array_agg(id::text ORDER BY number) FROM issues WHERE project_id=$1`, b.Project.Id).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	items := make([]fields, len(ids))
	for i, id := range ids {
		items[i] = fields{"id": id, "edit": edit(patch("columnId", b.Columns[0].Id, b.Columns[3].Id), patch("points", nil, i))}
	}
	request := func() response {
		return s.request(s.admin, "/projects/EB/issues/bulk", "batch", fields{"action": "edit", "items": items})
	}
	revision := s.commandRevision(t, b)
	s.exec(t, `ALTER TABLE sprint_events ADD CONSTRAINT fail_late_event CHECK (seq<>130)`)
	expect(t, request(), 500)
	s.eventRecount(t, active, 0)
	s.assertWorkflow(t, `SELECT revision=$2 AND NOT EXISTS (SELECT FROM issue_history WHERE project_id=$1)
		AND NOT EXISTS (SELECT FROM idempotency_keys WHERE key='batch') AND NOT EXISTS (SELECT FROM issues WHERE points IS NOT NULL OR done_at IS NOT NULL)
		FROM projects WHERE id=$1`, b.Project.Id, revision)
	s.exec(t, `ALTER TABLE sprint_events DROP CONSTRAINT fail_late_event`)
	result := request()
	if decode[api.BatchResult](t, result, 200).AffectedCount != len(ids) || request() != result || s.commandRevision(t, b) != revision+1 {
		t.Fatal("retried batch changed the wrong number of issues or revisions")
	}
	s.eventRecount(t, active, 132)
	s.assertWorkflow(t, `SELECT count(*)=132 AND bool_and(e.source='bulk.edit' AND e.action=CASE WHEN e.seq%2=1 THEN 'estimate' ELSE 'complete' END
		AND length(e.after_state::text)<512 AND h.after_state->'body'=i.body AND h.before_state->'body'=i.body)
		FROM sprint_events e JOIN issues i ON e.issue_id=i.id JOIN issue_history_full h ON h.issue_id=i.id WHERE e.sprint_id=$1`, active.Id)
	// Workflow operations split groups independently of history and event batches.
	expect(t, s.request(s.admin, "/projects/EB/columns", "new-done", api.CreateColumnInput{
		ExpectedWorkflowVersion: b.WorkflowVersion, Name: "Released", Category: api.Done}), 201)
	impact := s.impact(t, b, b.Columns[3])
	in := api.DeleteColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision, DestinationId: &b.Columns[1].Id}
	expect(t, s.request(s.admin, "/projects/EB/columns/"+b.Columns[3].Id+"/delete", "reassign", in), 200)
	s.eventRecount(t, active, 198)
	// Neither a 66-card write nor a workflow transfer may cross the
	// reporting boundary partway through its history or event chunks.
	s.assertWorkflow(t, `SELECT count(*)=2 AND bool_and(instants=1 AND matches)
        FROM (SELECT e.source,count(DISTINCT e.occurred_at) AS instants,
            bool_and(e.occurred_at=h.created_at) AS matches
            FROM sprint_events e JOIN issue_history h
              ON h.issue_id=e.issue_id AND h.source||'.'||h.action=e.source
            WHERE e.sprint_id=$1 GROUP BY e.source) mutations`, active.Id)
}

func TestSprintEventsSkipUntrackedImports(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EU", s.admin, api.Workspace)
	plan := s.commandSprint(t, b, "Imported")
	card := s.commandCard(t, b, plan, "Existing", 0)
	// Simulate an import for which no historical snapshot was available.
	s.exec(t, `UPDATE sprints SET state='active',tracking='untracked',start_date=current_date,end_date=current_date,
		started_at=now(),baseline_at=now() WHERE id=$1`, plan.Id)
	expect(t, s.send(s.admin, "PATCH", issuePath(card), "changed", edit(patch("points", nil, 3), patch("columnId", card.ColumnId, b.Columns[3].Id))), 200)
	s.commandCard(t, b, plan, "Added", 1)
	s.assertWorkflow(t, `SELECT event_seq=0 AND NOT EXISTS (SELECT FROM sprint_baseline) AND NOT EXISTS (SELECT FROM sprint_events)
		AND (SELECT count(*) FROM issue_history)=3 FROM sprints WHERE id=$1`, plan.Id)
}

func TestSprintEventsFrozenOnClosedReopen(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EF", s.admin, api.Workspace)
	plan := s.commandSprint(t, b, "Past")
	var done []api.Issue
	for j := range 5 {
		done = append(done, s.commandCard(t, b, plan, fmt.Sprintf("Finished %d", j), 3))
	}
	active := s.commandStart(t, b, plan)
	expect(t, s.send(s.admin, "PATCH", issuePath(done[0]), "estimate", edit(patch("points", nil, 5))), 200)
	s.eventRecount(t, active, 1)
	s.exec(t, `CREATE TABLE frozen AS SELECT * FROM sprint_events`)
	s.exec(t, `CREATE TABLE frozen_baseline AS SELECT * FROM sprint_baseline`)
	expect(t, s.request(s.admin, "/sprints/"+plan.Id+"/complete", "finish", api.SprintComplete{ExpectedVersion: active.Version, ExpectedProjectRevision: s.commandRevision(t, b)}), 200)
	copy := decode[api.Issue](t, s.request(s.admin, issuePath(done[0])+"/duplicate", "copy", fields{}), 201)
	if copy.SprintId != nil {
		t.Fatal("duplicated completed sprint membership")
	}
	expect(t, s.request(s.admin, issuePath(copy)+"/plan", "closed", commandPlan(copy, &plan.Id, nil)), 409)
	expect(t, s.send(s.admin, "PATCH", issuePath(copy), "closed", edit(patch("sprintId", nil, plan.Id))), 409)
	expect(t, s.request(s.admin, "/projects/EF/issues", "closed", api.CreateIssueInput{Title: "No", ColumnId: copy.ColumnId, SprintId: &plan.Id}), 409)
	next := s.commandSprint(t, b, "Now")
	s.commandCard(t, b, next, "Next", 0)
	next = s.commandStart(t, b, next)
	expect(t, s.request(s.admin, movePath(done[0]), "board", rankedMove(done[0], b, 0, nil)), 200)
	expect(t, s.send(s.admin, "PATCH", issuePath(done[1]), "scalar", edit(patch("columnId", done[1].ColumnId, b.Columns[1].Id))), 200)
	expect(t, s.send(s.admin, "PATCH", issuePath(done[2]), "explicit", edit(patch("columnId", done[2].ColumnId, b.Columns[1].Id), patch("sprintId", plan.Id, next.Id))), 200)
	expect(t, s.request(s.admin, issuePath(done[3])+"/plan", "transfer", commandPlan(done[3], &next.Id, nil)), 200)
	s.eventRecount(t, next, 2)
	expect(t, s.request(s.admin, "/projects/EF/columns", "new-done", api.CreateColumnInput{
		ExpectedWorkflowVersion: b.WorkflowVersion, Name: "Released", Category: api.Done}), 201)
	impact := s.impact(t, b, b.Columns[3])
	in := api.UpdateColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: &impact.ProjectRevision, Name: "Review again", Category: api.Active}
	expect(t, s.send(s.admin, "PUT", "/projects/EF/columns/"+done[4].ColumnId, "reopen", in), 200)
	s.eventRecount(t, next, 3)
	for _, j := range []int{0, 1, 4} {
		got := s.detail(t, done[j])
		if got.SprintId != nil || got.DoneAt != nil || got.PositionVersion != 2 {
			t.Fatalf("closed sprint was not detached on reopen of %s", got.Key)
		}
	}
	s.assertWorkflow(t, `SELECT event_seq=1 AND (SELECT count(*) FROM sprint_events WHERE sprint_id=$1)=1
		AND NOT EXISTS (SELECT * FROM frozen EXCEPT SELECT * FROM sprint_events)
		AND NOT EXISTS (SELECT * FROM frozen_baseline EXCEPT SELECT * FROM sprint_baseline)
		AND EXISTS (SELECT FROM issue_history WHERE issue_id=$2 AND action='workflow.recategorize'
		AND before_state->>'sprint_name'='Past' AND after_state->'sprint_id'='null') FROM sprints WHERE id=$1`, active.Id, done[4].Id)
}
