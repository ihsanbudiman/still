package issues_test

import (
	"fmt"
	"reflect"
	"testing"

	"still/internal/api"
)

func scopedView(t *testing.T, s *site, b api.Board, name string, scope fields) api.BoardSummary {
	t.Helper()
	return decode[api.BoardSummary](t, s.request(s.admin, "/projects/"+b.Project.Key+"/boards", "make-"+name, fields{"name": name, "kind": "flow", "scope": scope}), 201)
}

func viewCards(t *testing.T, s *site, id string) api.Board {
	t.Helper()
	return decode[api.Board](t, s.request(s.admin, "/boards/"+id+"/cards", "", nil), 200)
}

func rankedMove(i api.Issue, b api.Board, column int, anchor *api.Issue) fields {
	m := fields{"boardId": b.Id, "expectedBoardVersion": b.Version, "columnId": b.Columns[column].Id, "expectedPositionVersion": i.PositionVersion}
	if anchor != nil {
		m["beforeId"] = anchor.Id
		m["beforePositionVersion"] = anchor.PositionVersion
	}
	return m
}

func TestScopedViewMovements(t *testing.T) {
	s := setup(t)
	person := s.person(t, s.admin.workspace, "member")
	other := s.person(t, "", "member")
	b := s.project(t, "GR", person, api.Workspace)
	foreign := s.project(t, "ZZ", s.admin, api.Private)
	epic := s.child(t, b, api.Epic, nil, "Epic")
	source := s.child(t, b, api.Story, &epic, "Source")
	anchor := s.card(t, b, "Destination", 1)
	target := s.card(t, b, "Other", 1)
	task := s.child(t, b, api.Task, nil, "Task")
	s.child(t, b, api.Subtask, &task, "Subtask")
	tag := decode[api.Label](t, s.request(s.admin, "/projects/GR/labels", "label", fields{"name": "Pilot"}), 201)
	for j, i := range []api.Issue{source, anchor} {
		expect(t, s.send(s.admin, "PATCH", issuePath(i), fmt.Sprint("add-", j), fields{"addLabelIds": []string{tag.Id}}), 200)
	}

	named := scopedView(t, s, b, "Pilot", fields{"kind": "label", "labelId": tag.Id})
	var epicBoard api.Board
	for _, tc := range []struct {
		name  string
		scope fields
		want  []string
	}{
		{"All", fields{"kind": "all"}, []string{source.Id, anchor.Id, target.Id, task.Id}},
		{"Stories", fields{"kind": "type", "type": "story"}, []string{source.Id}},
		{"Mine", fields{"kind": "assignee", "assigneeId": s.admin.id}, []string{source.Id, task.Id}},
		{"Epic", fields{"kind": "epic", "epicId": epic.Id}, []string{source.Id}},
	} {
		view := scopedView(t, s, b, tc.name, tc.scope)
		got := viewCards(t, s, view.Id)
		var ids []string
		for _, i := range got.Cards {
			ids = append(ids, i.Id)
		}
		if got.IsDefault || got.Project.Id != b.Project.Id || !got.ScopeAvailable || got.Version != 1 || got.WorkflowVersion != 1 || !reflect.DeepEqual(ids, tc.want) {
			t.Fatalf("%s scope produced %v", tc.name, ids)
		}
		if tc.name == "Epic" {
			epicBoard = got
		}
	}
	if epicBoard.ScopeEpic == nil || epicBoard.ScopeEpic.Id != epic.Id || epicBoard.ScopeEpic.Title != epic.Title {
		t.Fatal("missing epic defaults")
	}
	current := viewCards(t, s, named.Id)
	if len(current.Cards) != 2 || current.Cards[0].Id != source.Id || current.Cards[1].Id != anchor.Id {
		t.Fatal("wrong label scope")
	}
	options := decode[api.IssueOptions](t, s.request(s.admin, "/projects/GR/issue-options", "", nil), 200)
	if len(options.Boards) != 6 || !options.Boards[0].IsDefault || options.Boards[0].Id != b.Id || options.MyWorkCount != 2 {
		t.Fatal("directory or project-wide My work count incorrect")
	}
	rev := current.Project.Revision
	checkUnchanged := func() {
		t.Helper()
		got := viewCards(t, s, named.Id)
		if got.Project.Revision != rev || !reflect.DeepEqual(got.Cards, current.Cards) {
			t.Fatal("failed placement changed project state")
		}
		var count int
		if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM issue_history WHERE issue_id=$1 AND action='move'", source.Id).Scan(&count); err != nil || count != 0 {
			t.Fatal("failed movement left history")
		}
	}
	request := func(m fields) response { return s.request(person, movePath(source), "same-key", m) }
	for _, tc := range []struct {
		changes fields
		code    int
	}{
		{fields{"expectedBoardVersion": 2}, 409},
		{fields{"boardId": foreign.Id}, 404},
		{fields{"beforeId": target.Id}, 409},
		{fields{"lane": fields{"field": "assigneeId", "value": nil}}, 400},
		{fields{"lane": fields{"field": "assigneeId", "expected": s.admin.id}}, 400},
		{fields{"lane": fields{"field": "assigneeId", "expected": nil, "value": nil}}, 409},
		{fields{"lane": fields{"field": "assigneeId", "expected": s.admin.id, "value": other.id}}, 404},
		{fields{"lane": fields{"field": "assigneeId", "expected": s.admin.id, "value": person.id}}, 409},
		{fields{"lane": fields{"field": "parentId", "expected": epic.Id, "value": task.Id}, "beforeId": nil}, 400},
	} {
		m := rankedMove(source, current, 1, &anchor)
		for k, v := range tc.changes {
			m[k] = v
		}
		expect(t, request(m), tc.code)
	}
	invalid := rankedMove(source, current, 3, nil)
	invalid["lane"] = fields{"field": "parentId", "expected": epic.Id, "value": task.Id}
	expect(t, request(invalid), 400)
	checkUnchanged()

	ok := rankedMove(source, current, 1, &anchor)
	ok["lane"] = fields{"field": "assigneeId", "expected": s.admin.id, "value": nil}
	result := request(ok)
	moved := decode[api.Issue](t, result, 200)
	if result != request(ok) || moved.Assignee != nil || moved.ColumnId != anchor.ColumnId || moved.PositionVersion != 2 || moved.Parent == nil || moved.Parent.Id != epic.Id {
		t.Fatal("assignee, placement or retry diverged")
	}
	cards := viewCards(t, s, named.Id)
	if cards.Project.Revision != rev+1 || cards.Cards[0].Id != source.Id || cards.Cards[1].Id != anchor.Id {
		t.Fatal("unconfirmed order or revision")
	}
	opt := decode[api.IssueOptions](t, s.request(s.admin, "/projects/GR/issue-options", "", nil), 200)
	if opt.MyWorkCount != 1 {
		t.Fatal("project count stale after change")
	}
	m := rankedMove(moved, epicBoard, 3, nil)
	m["lane"] = fields{"field": "parentId", "expected": epic.Id, "value": nil}
	final := decode[api.Issue](t, s.request(person, movePath(moved), "leave", m), 200)
	if final.Parent != nil || final.DoneAt == nil || len(viewCards(t, s, epicBoard.Id).Cards) != 0 || len(viewCards(t, s, b.Id).Cards) != 4 {
		t.Fatal("a card leaving its epic did not move atomically")
	}
	history := decode[api.HistoryPage](t, s.request(person, issuePath(source)+"/history", "", nil), 200)
	if history.Total != 4 || history.Items[0].Action != "move" || history.Items[1].Action != "move" {
		t.Fatalf("unexpected transition count: %d", history.Total)
	}
}

func TestScopedPlacementAnchorLeavesView(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EV", s.admin, api.Workspace)
	epic := s.child(t, b, api.Epic, nil, "Group")
	card := s.child(t, b, api.Task, &epic, "One")
	anchor := s.child(t, b, api.Task, &epic, "Two")
	named := scopedView(t, s, b, "Group", fields{"kind": "epic", "epicId": epic.Id})
	view := viewCards(t, s, named.Id)
	m := rankedMove(card, view, 0, &anchor)
	changed := decode[api.Issue](t, s.send(s.admin, "PATCH", issuePath(anchor), "leave", edit(patch("parentId", epic.Id, nil))), 200)
	if changed.PositionVersion != anchor.PositionVersion {
		t.Fatal("test requires unchanged rank")
	}
	expect(t, s.request(s.admin, movePath(card), "stale", m), 409)
	outside := rankedMove(changed, view, 1, nil)
	expect(t, s.request(s.admin, movePath(anchor), "outside", outside), 409)
	noBoard := rankedMove(card, b, 0, &changed)
	noBoard["lane"] = fields{"field": "parentId", "expected": epic.Id, "value": epic.Id}
	expect(t, s.request(s.admin, movePath(card), "row", noBoard), 409)
	delete(noBoard, "boardId")
	delete(noBoard, "expectedBoardVersion")
	expect(t, s.request(s.admin, movePath(card), "no-board", noBoard), 400)

	removed := decode[api.BatchResult](t, s.send(s.admin, "DELETE", issuePath(epic), "delete", fields{}), 200)
	empty := viewCards(t, s, named.Id)
	if empty.ScopeAvailable || len(empty.Cards) != 0 || empty.ScopeEpic != nil || empty.ScopeLabel != nil {
		t.Fatal("unavailable scope exposed data")
	}
	expect(t, s.request(s.admin, "/delete-batches/"+*removed.BatchId+"/restore", "restore", fields{}), 200)
	restored := viewCards(t, s, named.Id)
	if !restored.ScopeAvailable || len(restored.Cards) != 1 || restored.Cards[0].Id != card.Id {
		t.Fatal("restored board mismatch")
	}
}

func TestGroupedMoveAfterEpicDeletion(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EA", s.admin, api.Workspace)
	src := s.child(t, b, api.Task, nil, "Source")
	epic := s.child(t, b, api.Epic, nil, "Destination")
	anchor := s.child(t, b, api.Story, &epic, "Anchor")
	foreign := s.project(t, "FA", s.admin, api.Private)
	other := s.child(t, foreign, api.Story, nil, "Other")
	input := rankedMove(src, b, 0, &anchor)
	input["lane"] = fields{"field": "parentId", "expected": nil, "value": epic.Id}
	expect(t, s.send(s.admin, "DELETE", issuePath(epic), "remove", fields{}), 200)
	before := viewCards(t, s, b.Id)
	send := func() response { return s.request(s.admin, movePath(src), "departed-anchor", input) }
	if problem := decode[api.APIError](t, send(), 409); problem.Code != "stale_anchor" {
		t.Fatal("expected an actionable placement conflict", problem.Code)
	}
	input["beforeId"] = other.Id
	expect(t, send(), 404)
	input["beforeId"] = "00000000-0000-0000-0000-000000000000"
	expect(t, send(), 404)
	delete(input, "beforeId")
	delete(input, "beforePositionVersion")
	expect(t, send(), 404)
	if !reflect.DeepEqual(viewCards(t, s, b.Id), before) {
		t.Fatal("departed anchor changed the board")
	}
	s.assertWorkflow(t, `SELECT NOT EXISTS(SELECT FROM issue_history WHERE issue_id=$1 AND action='move')
		AND NOT EXISTS(SELECT FROM idempotency_keys WHERE key='departed-anchor')`, src.Id)
}

func TestDepartedAnchorAfterDestinationRemoval(t *testing.T) {
	for _, kind := range []string{"column", "epic"} {
		t.Run(kind, func(t *testing.T) {
			s := setup(t)
			b := s.project(t, "DA", s.admin, api.Workspace)
			src := s.card(t, b, "Source", 1)
			unrelated := s.card(t, b, "Unrelated", 2)
			epic := s.child(t, b, api.Epic, nil, "Destination")
			anchor := s.child(t, b, api.Story, &epic, "Anchor")
			foreign := s.project(t, "OF", s.admin, api.Private)
			other := s.child(t, foreign, api.Epic, nil, "Foreign")
			input := rankedMove(src, b, 0, &anchor)
			if kind == "epic" {
				input["lane"] = fields{"field": "parentId", "expected": nil, "value": epic.Id}
				expect(t, s.send(s.admin, "PATCH", issuePath(anchor), "remove-parent", edit(patch("parentId", epic.Id, nil))), 200)
				expect(t, s.send(s.admin, "DELETE", issuePath(epic), "remove-epic", fields{}), 200)
			} else {
				srcCol := b.Columns[0]
				impact := s.impact(t, b, srcCol)
				expect(t, s.request(s.admin, "/projects/DA/columns/"+srcCol.Id+"/delete", "remove-column", api.DeleteColumnInput{
					ExpectedWorkflowVersion: impact.WorkflowVersion, ExpectedProjectRevision: impact.ProjectRevision, DestinationId: &b.Columns[2].Id,
				}), 200)
			}
			before := viewCards(t, s, b.Id)
			s.exec(t, `CREATE TABLE prior_positions AS SELECT id,rank,position_version FROM issues WHERE project_id=$1`, b.Project.Id)
			send := func() response { return s.request(s.admin, movePath(src), "prior-destination", input) }
			if problem := decode[api.APIError](t, send(), 409); problem.Code != "stale_anchor" {
				t.Fatal("expected a stale anchor conflict", problem.Code)
			}
			// A different known anchor never occupied this removed destination.
			input["beforeId"] = unrelated.Id
			input["beforePositionVersion"] = unrelated.PositionVersion
			expect(t, send(), 404)
			input["beforeId"] = anchor.Id
			input["beforePositionVersion"] = anchor.PositionVersion
			for _, id := range []string{other.Id, "00000000-0000-0000-0000-000000000000"} {
				if kind == "epic" {
					input["lane"] = fields{"field": "parentId", "expected": nil, "value": id}
				} else {
					input["columnId"] = id
				}
				expect(t, send(), 404)
			}
			if !reflect.DeepEqual(before, viewCards(t, s, b.Id)) {
				t.Fatal("rejected movement changed the board")
			}
			s.assertWorkflow(t, `SELECT NOT EXISTS (SELECT FROM issue_history WHERE project_id=$1 AND action='move')
				AND NOT EXISTS (SELECT FROM idempotency_keys WHERE key='prior-destination')
				AND NOT EXISTS (SELECT FROM issues i JOIN prior_positions pp ON pp.id=i.id WHERE i.rank<>pp.rank OR i.position_version<>pp.position_version)`, b.Project.Id)
		})
	}
}

func TestRemovedAssigneeWithoutAnchorMovement(t *testing.T) {
	s := setup(t)
	member := s.person(t, s.admin.workspace, "member")
	b := s.project(t, "AA", s.admin, api.Workspace)
	source := s.card(t, b, "Unassigned", 0)
	const path = "/projects/AA/issues"
	var inputs []fields
	for n := range 2 {
		key := fmt.Sprintf("assignee-%d", n)
		anchor := decode[api.Issue](t, s.request(s.admin, path, key, api.CreateIssueInput{
			Title: key, ColumnId: b.Columns[1].Id, AssigneeId: &member.id,
		}), 201)
		if n == 1 {
			expect(t, s.send(s.admin, "PATCH", issuePath(anchor), "title-only", edit(patch("title", key, "Updated title"))), 200)
		}
		input := rankedMove(source, b, 1, &anchor)
		input["lane"] = fields{"field": "assigneeId", "expected": nil, "value": member.id}
		inputs = append(inputs, input)
	}
	s.exec(t, "UPDATE memberships SET active=false WHERE user_id=$1", member.id)
	for _, input := range inputs {
		expect(t, s.request(s.admin, movePath(source), "revoked-person", input), 404)
	}
	s.assertWorkflow(t, `SELECT NOT EXISTS(SELECT FROM issue_history WHERE action='move')
		AND NOT EXISTS(SELECT FROM idempotency_keys WHERE key='revoked-person')`)
}
