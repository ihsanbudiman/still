package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
)

func (s *site) impact(t *testing.T, b api.Board, col api.Column) api.ColumnImpact {
	t.Helper()
	return decode[api.ColumnImpact](t, s.request(s.admin, "/projects/"+b.Project.Key+"/columns/"+col.Id+"/impact", "", nil), 200)
}

func TestWorkflowColumnConfigurationAndPermutation(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "CF", a, api.Workspace)
	foreign := s.project(t, "XF", a, api.Private).Columns[0].Id
	card := s.card(t, b, "Untouched", 0)
	const path = "/projects/CF/columns"
	initial := b.Columns[0]
	expect(t, s.request(a, path+"/"+foreign+"/impact", "", nil), 404)
	for _, in := range []fields{
		{"category": "active", "name": "Missing"}, {"category": "active", "name": "Limit", "wipLimit": 0}, {"category": "active", "name": "Limit", "wipLimit": 1000001},
		{"category": "unknown", "name": "Invalid", "wipLimit": nil}, {"category": "done", "name": "\tBad", "wipLimit": nil}, {"category": "done", "name": strings.Repeat("界", 31), "wipLimit": nil},
	} {
		in["expectedWorkflowVersion"] = 1
		expect(t, s.request(a, path, "invalid", in), 400)
	}
	in := api.CreateColumnInput{Category: api.Active, Name: " In Review  ", ExpectedWorkflowVersion: 1}
	expect(t, s.request(a, path, "create", in), 409)
	limit := 7
	in.Name, in.WipLimit, in.AfterId = " Next ", &limit, &foreign
	expect(t, s.request(a, path, "create", in), 404)
	in.AfterId = nil
	r := s.request(a, path, "create", in)
	next := decode[api.Column](t, r, 201)
	if next.Name != "Next" || next.Position != 3 || *next.WipLimit != 7 || next.Category != api.Active || r != s.request(a, path, "create", in) {
		t.Fatal("category placement/replay", next)
	}
	expect(t, s.request(a, path, "stale", in), 409)
	in.ExpectedWorkflowVersion, in.Name, in.AfterId, in.WipLimit = 2, "Inserted", &initial.Id, nil
	inserted := decode[api.Column](t, s.request(a, path, "insert", in), 201)
	if inserted.Position != 1 || inserted.WipLimit != nil {
		t.Fatal("wrong explicit insertion")
	}
	update := api.UpdateColumnInput{Category: api.Todo, Name: " Ready ", WipLimit: &limit, ExpectedWorkflowVersion: 3}
	put := func(id, key string) response { return s.send(a, "PUT", path+"/"+id, key, update) }
	expect(t, put(foreign, "update"), 404)
	renamed := put(initial.Id, "update")
	if col := decode[api.Column](t, renamed, 200); col.Name != "Ready" || *col.WipLimit != limit || col.Position != 0 || put(initial.Id, "update") != renamed {
		t.Fatal("bad rename", col)
	}
	expect(t, put(initial.Id, "stale"), 409)
	order := func(ids []string) response {
		return s.send(a, "PUT", path+"/order", "order", api.OrderColumnsInput{ColumnIds: ids, ExpectedWorkflowVersion: 4})
	}
	ids := []string{b.Columns[3].Id, b.Columns[1].Id, initial.Id, b.Columns[2].Id, inserted.Id, next.Id}
	expect(t, order(ids[:5]), 400)
	expect(t, order(append([]string{strings.ToUpper(initial.Id)}, ids[1:]...)), 400)
	expect(t, order(append([]string{foreign}, ids[1:]...)), 404)
	result := order(ids)
	columns := decode[[]api.Column](t, result, 200)
	for j, id := range ids {
		if columns[j].Id != id || columns[j].Position != j {
			t.Fatal("non-contiguous order", columns)
		}
	}
	options := decode[api.IssueOptions](t, s.request(a, "/projects/CF/issue-options", "", nil), 200)
	if options.WorkflowVersion != 5 || options.Project.Revision != 6 || !reflect.DeepEqual(options.Columns, columns) || result != order(ids) || !reflect.DeepEqual(card, s.detail(t, card)) {
		t.Fatal("unrelated changes or replay divergence")
	}
	impact := s.impact(t, b, next)
	remove := api.DeleteColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision}
	del := s.request(a, path+"/"+next.Id+"/delete", "empty", remove)
	if decode[api.DeletedColumn](t, del, 200).AffectedCount != 0 {
		t.Fatal("empty deletion")
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM audit_log WHERE project_id=$1 AND action<>'project.create')=5 AND (SELECT count(*) FROM issue_history WHERE project_id=$1)=1
		AND workflow_version=6 AND revision=7 FROM projects WHERE id=$1`, b.Project.Id)
}

func TestWorkflowAllTypesAndIndependentDeletionBatches(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "MX", a, api.Private)
	const path = "/projects/MX/columns/"
	src, dst := b.Columns[0], b.Columns[3]
	epic := s.child(t, b, api.Epic, nil, "Root")
	story := s.child(t, b, api.Story, &epic, "Story")
	sub := s.child(t, b, api.Subtask, &story, "Sub")
	s.child(t, b, api.Bug, &epic, "Bug")
	task := s.child(t, b, api.Task, &epic, "Task")
	deleteIssue := func(i api.Issue) string {
		return *decode[api.BatchResult](t, s.send(a, "DELETE", issuePath(i), "delete-"+i.Id, fields{}), 200).BatchId
	}
	subBatch, storyBatch := deleteIssue(sub), deleteIssue(story)
	s.exec(t, `CREATE TABLE original AS SELECT * FROM issues`)
	impact := s.impact(t, b, src)
	if impact.ColumnId != src.Id || impact.LiveCount != 3 || impact.DeletedCount != 2 || impact.WorkflowVersion != 1 || impact.ProjectRevision != 8 {
		t.Fatal("incorrect impact", impact)
	}
	update := api.UpdateColumnInput{ExpectedWorkflowVersion: 1, Name: "Finished", Category: api.Done}
	changeCategory := func(key string) response { return s.send(a, "PUT", path+src.Id, key, update) }
	expect(t, changeCategory("category"), 400)
	update.ExpectedProjectRevision = &impact.ProjectRevision
	s.card(t, b, "Unrelated", 1)
	expect(t, changeCategory("category"), 409)
	impact = s.impact(t, b, src)
	s.exec(t, `ALTER TABLE idempotency_keys ADD CONSTRAINT fail_workflow CHECK (key<>'fail' OR status IS NULL)`)
	expect(t, changeCategory("fail"), 500)
	s.assertWorkflow(t, `SELECT workflow_version=1 AND revision=9 AND NOT EXISTS (SELECT FROM issue_history WHERE action LIKE 'workflow.%')
		AND NOT EXISTS (SELECT FROM audit_log WHERE action<>'project.create') AND NOT EXISTS (SELECT FROM idempotency_keys WHERE key='fail')
		AND (SELECT name='To do' FROM columns WHERE id=$1) AND NOT EXISTS(SELECT FROM issues WHERE done_at IS NOT NULL) FROM projects`, src.Id)
	updated := changeCategory("category")
	if got := decode[api.Column](t, updated, 200); got.Category != api.Done || got.Id != src.Id || changeCategory("category") != updated {
		t.Fatal("bad recategorization", got)
	}
	s.assertWorkflow(t, `SELECT count(*)=5 AND count(DISTINCT i.done_at)=1 AND bool_and(i.done_at=i.updated_at AND i.position_version=o.position_version+1
		AND i.column_id=o.column_id AND i.rank=o.rank AND i.parent_id IS NOT DISTINCT FROM o.parent_id
		AND i.deleted_at IS NOT DISTINCT FROM o.deleted_at AND i.deletion_batch_id IS NOT DISTINCT FROM o.deletion_batch_id)
		FROM issues i JOIN original o ON o.id=i.id`)
	expect(t, s.request(a, movePath(task), "stale", api.MoveIssueInput{ExpectedPositionVersion: 1, ColumnId: dst.Id}), 409)
	impact = s.impact(t, b, src)
	remove := api.DeleteColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision - 1}
	deleteColumn := func(actor account) response { return s.request(actor, path+src.Id+"/delete", "remove", remove) }
	expect(t, deleteColumn(a), 409)
	remove.ExpectedProjectRevision++
	expect(t, deleteColumn(a), 400)
	remove.DestinationId = &src.Id
	expect(t, deleteColumn(a), 400)
	remove.DestinationId = &story.Id
	expect(t, deleteColumn(a), 404)
	remove.DestinationId = &dst.Id
	deleted := deleteColumn(a)
	if got := decode[api.DeletedColumn](t, deleted, 200); got.AffectedCount != 5 || got.Id != src.Id || deleteColumn(a) != deleted {
		t.Fatal("wrong reassignment count/replay", got)
	}
	s.assertWorkflow(t, `SELECT count(*)=5 AND bool_and(i.column_id=$1 AND i.position_version=o.position_version+2 AND i.rank=o.rank
		AND i.parent_id IS NOT DISTINCT FROM o.parent_id AND i.deleted_at IS NOT DISTINCT FROM o.deleted_at
		AND i.deletion_batch_id IS NOT DISTINCT FROM o.deletion_batch_id AND i.done_at=(h.before_state->>'done_at')::timestamptz
		AND h.after_state->'body'=i.body AND h.before_state->'body'=i.body AND h.before_state->>'column_name'='Finished'
		AND h.after_state->>'column_name'='Done' AND h.before_state->>'column_category'='done' AND h.after_state->>'column_category'='done')
		FROM issues i JOIN original o ON o.id=i.id JOIN issue_history_full h ON h.issue_id=i.id WHERE h.action='workflow.reassign'`, dst.Id)
	restore := func(batch string) response {
		return s.request(a, "/delete-batches/"+batch+"/restore", "restore-"+batch, fields{})
	}
	expect(t, restore(subBatch), 409)
	expect(t, restore(storyBatch), 200)
	if got := s.detail(t, story); got.ColumnId != dst.Id || got.DoneAt == nil || got.ChildCount != 0 {
		t.Fatal("story restore lost reassignment or included earlier deletion")
	}
	expect(t, restore(subBatch), 200)
	if got := s.detail(t, sub); got.ColumnId != dst.Id || got.DoneAt == nil || got.Parent.Id != story.Id {
		t.Fatal("subtask restore lost hierarchy")
	}
	impact = s.impact(t, b, dst)
	update = api.UpdateColumnInput{Name: "Final", Category: api.Done, ExpectedWorkflowVersion: impact.WorkflowVersion}
	expect(t, s.send(a, "PUT", path+dst.Id, "rename", update), 200)
	page := decode[api.HistoryPage](t, s.request(a, issuePath(sub)+"/history?direction=asc", "", nil), 200)
	if page.Total != 5 || page.Items[2].Action != "workflow.recategorize" || page.Items[3].Action != "workflow.reassign" {
		t.Fatal("wrong activity", page)
	}
	cat, moved := page.Items[2].Changes, page.Items[3].Changes
	if len(cat) != 2 || cat[0].Field != "Status" || *cat[0].Before != "To do" || *cat[0].After != "Finished" || cat[1].Field != "Category" || *cat[1].Before != "todo" || *cat[1].After != "done" || len(moved) != 1 || *moved[0].Before != "Finished" || *moved[0].After != "Done" {
		t.Fatal("history followed mutable columns", cat, moved)
	}
	s.assertWorkflow(t, `SELECT workflow_version=4 AND revision=14 AND (SELECT count(*) FROM audit_log WHERE action<>'project.create')=3
		AND (SELECT count(*) FROM issue_history WHERE action LIKE 'workflow.%')=10 FROM projects`)
}

func TestWorkflowTombstoneOnlyReopenAndBoundedHistory(t *testing.T) {
	s := setup(t)
	b := s.project(t, "TS", s.admin, api.Workspace)
	const path = "/projects/TS/columns/"
	src, dst := b.Columns[1], b.Columns[0]
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,description,body,body_version)
		SELECT workspace_id,id,n,'Issue '||n,$1,lead_id,n*100,'Original',
		'{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Original"}]}]}',7
		FROM projects CROSS JOIN generate_series(1,65) n`, src.Id)
	var ids []string
	if err := s.db.QueryRow(t.Context(), `SELECT array_agg(id::text) FROM issues`).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	items := make([]fields, len(ids))
	for i, id := range ids {
		items[i] = fields{"id": id}
	}
	batch := decode[api.BatchResult](t, s.request(s.admin, "/projects/TS/issues/bulk", "delete", fields{"action": "delete", "items": items}), 200)
	impact := s.impact(t, b, src)
	if impact.DeletedCount != 65 || impact.LiveCount != 0 {
		t.Fatal(impact)
	}
	in := api.UpdateColumnInput{Name: src.Name, Category: api.Done, ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: &impact.ProjectRevision}
	expect(t, s.send(s.admin, "PUT", path+src.Id, "complete", in), 200)
	s.assertWorkflow(t, `SELECT count(*)=65 AND count(DISTINCT done_at)=1 AND bool_and(done_at=updated_at AND deleted_at IS NOT NULL) FROM issues`)
	impact = s.impact(t, b, src)
	remove := api.DeleteColumnInput{ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision}
	expect(t, s.request(s.admin, path+src.Id+"/delete", "evacuate", remove), 400)
	remove.DestinationId = &dst.Id
	if got := decode[api.DeletedColumn](t, s.request(s.admin, path+src.Id+"/delete", "evacuate", remove), 200); got.AffectedCount != 65 {
		t.Fatal(got)
	}
	expect(t, s.request(s.admin, "/delete-batches/"+*batch.BatchId+"/restore", "restore", fields{}), 200)
	s.assertWorkflow(t, `SELECT count(*)=130 AND bool_and(i.deleted_at IS NULL AND i.done_at IS NULL AND i.position_version=5 AND i.column_id=$1
		AND i.rank=100*i.number AND i.body_version=7 AND h.before_state->'body'=i.body AND h.after_state->'body'=i.body)
		FROM issues i JOIN issue_history_full h ON h.issue_id=i.id WHERE h.action LIKE 'workflow.%'`, dst.Id)
}

func TestWorkflowConcurrentCategoryAndMove(t *testing.T) {
	s := setup(t)
	b := s.project(t, "RA", s.admin, api.Workspace)
	const path = "/projects/RA/columns/"
	card := s.card(t, b, "Race", 0)
	a, bDone := b.Columns[0], b.Columns[3]
	changeCategory := func(c api.Column, impact api.ColumnImpact, category api.ColumnCategory, key string) response {
		return s.send(s.admin, "PUT", path+c.Id, key, api.UpdateColumnInput{Name: c.Name, Category: category, ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: &impact.ProjectRevision})
	}
	impact := s.impact(t, b, a)
	expect(t, changeCategory(bDone, impact, api.Active, "last"), 409)
	raced := concurrent(2, func(i int) response {
		if i == 0 {
			return changeCategory(a, impact, api.Done, "finish")
		}
		return s.request(s.admin, movePath(card), "move", api.MoveIssueInput{ColumnId: b.Columns[2].Id, ExpectedPositionVersion: 1})
	})
	if raced[0].status == 409 {
		expect(t, raced[1], 200)
		expect(t, changeCategory(a, s.impact(t, b, a), api.Done, "finish"), 200)
	} else {
		expect(t, raced[0], 200)
		expect(t, raced[1], 409)
	}
	impact = s.impact(t, b, a)
	done := []api.Column{a, bDone}
	attempt := func(i int) response { return changeCategory(done[i], impact, api.Todo, fmt.Sprintf("open-%d", i)) }
	wins := 0
	for j, result := range concurrent(2, attempt) {
		if result.status == 200 {
			wins++
			if result != attempt(j) {
				t.Fatal("winner did not replay")
			}
		} else {
			expect(t, result, 409)
			expect(t, changeCategory(done[j], s.impact(t, b, done[j]), api.Todo, "last-done"), 409)
		}
	}
	if wins != 1 {
		t.Fatal("expected one winner")
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM columns WHERE category='done')=1 AND (SELECT count(*) FROM audit_log WHERE action<>'project.create')=2
		AND bool_and((c.category='done')=(i.done_at IS NOT NULL)) FROM issues i JOIN columns c ON c.id=i.column_id`)
}
