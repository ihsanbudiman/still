package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func TestConcurrentFieldAndBodyEdits(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "CE", a, api.Workspace)
	i := s.card(t, b, "First", 0)
	path := issuePath(i)
	for _, r := range concurrent(3, func(j int) response {
		if j == 2 {
			return s.send(a, "PUT", path+"/body", "initial", api.SaveBodyInput{ExpectedBodyVersion: 1, Body: richtext.Plain("First body")})
		}
		patches := []fields{patch("title", "First", "New"), patch("points", nil, 0)}
		return s.send(a, "PATCH", path, fmt.Sprint(j), edit(patches[j]))
	}) {
		expect(t, r, 200)
	}
	v := s.detail(t, i)
	if v.Title != "New" || *v.Points != 0 || v.BodyVersion != 2 || v.Description != "First body" || !reflect.DeepEqual(*v.Body, richtext.Plain(v.Description)) {
		t.Fatal("independent edit lost")
	}
	for _, body := range []api.RichText{richtext.Plain(strings.Repeat("a", 20001)), {"type": "html"}, nil} {
		expect(t, s.send(a, "PUT", path+"/body", "invalid", api.SaveBodyInput{ExpectedBodyVersion: 2, Body: body}), 400)
	}
	for _, kind := range []string{"scalar", "body"} {
		attempt := func(j int) response {
			key := fmt.Sprintf("%s-%d", kind, j)
			if kind == "scalar" {
				return s.send(a, "PATCH", path, key, edit(patch("title", "New", key)))
			}
			return s.send(a, "PUT", path+"/body", key, api.SaveBodyInput{ExpectedBodyVersion: 2, Body: richtext.Plain(key)})
		}
		wins := 0
		for j, r := range concurrent(8, attempt) {
			if r.status == 200 {
				wins++
				if attempt(j) != r {
					t.Fatal("retry diverged")
				}
			} else {
				expect(t, r, 409)
			}
		}
		if wins != 1 {
			t.Fatalf("expected one successful %s write, got %d", kind, wins)
		}
	}
	v = s.detail(t, i)
	if !strings.HasPrefix(v.Title, "scalar-") || v.BodyVersion != 3 || !strings.HasPrefix(v.Description, "body-") || v.PositionVersion != 1 || *v.Points != 0 {
		t.Fatal("lost concurrent edits")
	}
	s.counts(t, b.Project.Id, 1, 5)
}

func TestBulkExplicitNulls(t *testing.T) {
	s := setup(t)
	b := s.project(t, "NU", s.admin, api.Workspace)
	card := s.card(t, b, "Card", 0)
	send := func(action string, input any) response {
		return s.request(s.admin, "/projects/NU/issues/bulk", action, fields{
			"action": action, "items": []fields{{"id": card.Id, "edit": input}},
		})
	}
	expect(t, send("delete", nil), 400)
	in := edit(patch("points", nil, 0))
	for _, key := range []string{"addLabelIds", "removeLabelIds"} {
		in[key] = nil
		expect(t, send("edit", in), 400)
		delete(in, key)
	}
	s.counts(t, b.Project.Id, 1, 0)
	expect(t, send("edit", in), 200)
	// An omitted optional array and null hash alike after decoding. A replay
	// must still reject the invalid wire shape.
	in["addLabelIds"] = nil
	expect(t, send("edit", in), 400)
	s.counts(t, b.Project.Id, 1, 1)
}

func TestBulkValidationAtomicityAndReplay(t *testing.T) {
	s := setup(t)
	a := s.admin
	member := s.person(t, a.workspace, "member")
	b := s.project(t, "BA", a, api.Workspace)
	first := s.card(t, b, "First", 0)
	second := s.card(t, b, "Second", 0)
	foreign := s.card(t, s.project(t, "FB", a, api.Private), "Other", 0)
	const path = "/projects/BA/issues/bulk"
	for _, bad := range []fields{
		{"action": "delete", "items": []fields{}}, {"action": "delete", "items": make([]fields, 201)},
		{"action": "delete", "items": []fields{{"id": first.Id}, {"id": strings.ToUpper(first.Id)}}},
		{"action": "edit", "items": []fields{{"id": first.Id}}}, {"action": "delete", "items": []fields{{"id": first.Id, "edit": fields{}}}},
		{"action": "other", "items": []fields{{"id": first.Id}}},
	} {
		expect(t, s.request(a, path, "bad", bad), 400)
	}
	expect(t, s.request(a, path, "bad", fields{"action": "delete", "items": []fields{{"id": first.Id}, {"id": foreign.Id}}}), 404)
	label := decode[api.Label](t, s.request(member, "/projects/BA/labels", "l1", fields{"name": "One"}), 201)
	secondLabel := decode[api.Label](t, s.request(member, "/projects/BA/labels", "l2", fields{"name": "Two"}), 201)
	// Force a rank rebalance. The selected items must append in request order.
	s.exec(t, `UPDATE issues SET rank=9223372036853727231 WHERE id=$1`, second.Id)
	firstEdit := edit(patch("columnId", first.ColumnId, b.Columns[3].Id), patch("assigneeId", nil, member.id), patch("type", "task", "epic"))
	firstEdit["addLabelIds"] = []string{label.Id}
	secondEdit := edit(patch("columnId", second.ColumnId, b.Columns[3].Id), patch("parentId", nil, first.Id), patch("assigneeId", nil, member.id))
	secondEdit["addLabelIds"] = []string{label.Id, secondLabel.Id}
	items := []fields{{"id": second.Id, "edit": secondEdit}, {"id": first.Id, "edit": firstEdit}}
	input := fields{"action": "edit", "items": items}
	attempt := func() response { return s.request(member, path, "atomic", input) }
	items[1]["edit"] = edit(patch("title", "stale", "Changed"))
	expect(t, attempt(), 409)
	items[1]["edit"] = edit(patch("title", first.Title, "Changed"))
	expect(t, attempt(), 400) // child has no valid epic after applying the whole set
	items[1]["edit"] = firstEdit
	firstEdit["addLabelIds"] = []string{foreign.Id}
	expect(t, attempt(), 404) // failure after scalar updates and label DML
	firstEdit["addLabelIds"] = []string{label.Id}
	s.exec(t, `ALTER TABLE idempotency_keys ADD CONSTRAINT fail_save CHECK (key <> 'atomic' OR status IS NULL)`)
	expect(t, attempt(), 500) // failure after writing history and advancing revision
	s.exec(t, `ALTER TABLE idempotency_keys DROP CONSTRAINT fail_save`)
	check := func(revision, history, retries int) {
		t.Helper()
		var rev, hist, keys int
		err := s.db.QueryRow(t.Context(), `SELECT p.revision,(SELECT count(*) FROM issue_history h WHERE h.project_id=p.id),
			(SELECT count(*) FROM idempotency_keys WHERE key='atomic') FROM projects p WHERE p.id=$1`, b.Project.Id).Scan(&rev, &hist, &keys)
		if err != nil || rev != revision || hist != history || keys != retries {
			t.Fatalf("revision=%d history=%d retries=%d err=%v", rev, hist, keys, err)
		}
	}
	check(5, 2, 0)
	if !reflect.DeepEqual(first, s.detail(t, first)) || !reflect.DeepEqual(second, s.detail(t, second)) {
		t.Fatal("partial edit survived rollback")
	}
	result := attempt()
	out := decode[api.BatchResult](t, result, 200)
	if out.AffectedCount != 2 || out.BatchId != nil || result != attempt() {
		t.Fatal("bulk replay failed")
	}
	check(6, 4, 1)
	list := decode[[]api.Issue](t, s.request(a, "/projects/BA/issues", "", nil), 200)
	if list[0].Id != second.Id || list[1].Id != first.Id || list[1].Type != api.Epic || list[0].Parent.Id != first.Id || list[1].ChildDone != 1 || len(list[0].Labels) != 2 || len(list[1].Labels) != 1 {
		t.Fatalf("bulk status, label or hierarchy mismatch: %+v", list)
	}
	for _, v := range list {
		if v.PositionVersion != 2 || v.DoneAt == nil || v.Assignee.Id != member.id {
			t.Fatal("bulk did not use move semantics")
		}
	}
	s.exec(t, "UPDATE memberships SET role='viewer' WHERE user_id=$1", member.id)
	expect(t, attempt(), 403)
	check(6, 4, 1)
}

func TestConcurrentMultiChunkDeletion(t *testing.T) {
	s := setup(t)
	b := s.project(t, "CH", s.admin, api.Workspace)
	epic := s.child(t, b, api.Epic, nil, "Parent")
	// Exercise multiple history chunks without issuing hundreds of requests.
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,reporter_id,rank,parent_id)
		SELECT workspace_id,project_id,g,'Issue '||g,'bug',column_id,reporter_id,g*1048576,id
		FROM issues CROSS JOIN generate_series(2,131) AS g WHERE id=$1`, epic.Id)
	s.exec(t, `UPDATE projects SET next_issue_no=132 WHERE id=$1`, b.Project.Id)
	var batchID string
	for _, action := range []string{"delete", "restore"} {
		results := concurrent(6, func(j int) response {
			if action == "delete" {
				return s.send(s.admin, "DELETE", issuePath(epic), "remove", fields{})
			}
			return s.request(s.admin, "/delete-batches/"+batchID+"/restore", "restore", fields{})
		})
		for _, r := range results {
			v := decode[api.BatchResult](t, r, 200)
			if v.AffectedCount != 131 || v.BatchId == nil || r != results[0] {
				t.Fatal("non-atomic replay of multi-chunk operation")
			}
			if batchID == "" {
				batchID = *v.BatchId
			}
			if batchID != *v.BatchId {
				t.Fatal("batch changed during replay")
			}
		}
	}
	var revision, history, members int
	err := s.db.QueryRow(t.Context(), `SELECT revision,
		(SELECT count(*) FROM issue_history WHERE project_id=$1 AND action IN ('delete','restore')),
		(SELECT count(*) FROM delete_batch_issues WHERE project_id=$1 AND batch_id=$2)
		FROM projects WHERE id=$1`, b.Project.Id, batchID).Scan(&revision, &history, &members)
	if err != nil || revision != 4 || history != 262 || members != 131 || s.detail(t, epic).ChildCount != 130 {
		t.Fatalf("revision=%d history=%d members=%d err=%v", revision, history, members, err)
	}
}

func TestExactSubtreeDeletionAndRestore(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "DX", viewer, api.Private)
	epic := s.child(t, b, api.Epic, nil, "Epic")
	child := s.child(t, b, api.Story, &epic, "Story")
	older := s.child(t, b, api.Subtask, &child, "Older")
	sub := s.child(t, b, api.Subtask, &child, "Later")
	independent := s.child(t, b, api.Task, nil, "Independent")
	dupPath := issuePath(child) + "/duplicate"
	expect(t, s.request(a, dupPath, "copy", fields{}), 201)
	remove := func() response { return s.send(a, "DELETE", issuePath(older), "delete", fields{}) }
	first := remove()
	old := decode[api.BatchResult](t, first, 200)
	if old.AffectedCount != 1 || old.BatchId == nil || remove() != first {
		t.Fatal("delete replay failed")
	}
	expect(t, s.send(viewer, "DELETE", issuePath(older), "gone", fields{}), 404)
	expect(t, s.send(a, "DELETE", issuePath(older), "gone", fields{}), 404)
	expect(t, s.send(a, "DELETE", issuePath(older), "copy", fields{}), 404)
	// Even hidden children constrain the type of their live parent.
	expect(t, s.send(a, "DELETE", issuePath(sub), "second", fields{}), 200)
	expect(t, s.send(a, "PATCH", issuePath(child), "change", edit(patch("type", "story", "epic"), patch("parentId", epic.Id, nil))), 400)
	newChild := s.child(t, b, api.Subtask, &child, "New")
	bulk := fields{"action": "delete", "items": []fields{{"id": epic.Id}, {"id": child.Id}, {"id": newChild.Id}}}
	deleteTree := func() response { return s.request(a, "/projects/DX/issues/bulk", "delete-tree", bulk) }
	second := deleteTree()
	batch := decode[api.BatchResult](t, second, 200)
	if batch.AffectedCount != 4 || batch.BatchId == nil || deleteTree() != second {
		t.Fatalf("unexpected membership: %+v", batch)
	}
	expect(t, s.request(a, dupPath, "copy", fields{}), 404)
	// A bulk receipt does not authorize a DELETE for an individual member.
	expect(t, s.send(a, "DELETE", issuePath(child), "delete-tree", fields{}), 404)
	expect(t, s.request(a, issuePath(child)+"/history", "", nil), 404)
	expect(t, s.request(a, "/projects/DX/issues/1", "", nil), 404)
	list := decode[[]api.Issue](t, s.request(a, "/projects/DX/issues", "", nil), 200)
	if len(list) != 1 || list[0].Id != independent.Id {
		t.Fatal("deleted unrelated issue")
	}
	undo := func(actor account, batch api.BatchResult, key string) response {
		return s.request(actor, "/delete-batches/"+*batch.BatchId+"/restore", key, fields{})
	}
	expect(t, undo(viewer, batch, "restore"), 403)
	expect(t, undo(s.person(t, a.workspace, "admin"), batch, "restore"), 404)
	expect(t, undo(a, old, "undo-old"), 409)
	restored := undo(a, batch, "restore")
	out := decode[api.BatchResult](t, restored, 200)
	if !reflect.DeepEqual(batch, out) || restored != undo(a, batch, "restore") {
		t.Fatal("restore replay mismatch")
	}
	expect(t, undo(a, batch, "again"), 409)
	if *s.detail(t, epic).DescendantCount != 3 || s.detail(t, child).ChildCount != 1 {
		t.Fatal("restored independent deletions")
	}
	expect(t, undo(a, old, "undo-old"), 200)
	if s.detail(t, child).ChildCount != 2 {
		t.Fatal("older child did not restore")
	}
	expect(t, s.request(a, "/projects/DX/issues/4", "", nil), 404)
	expect(t, s.request(a, movePath(child), "stale", api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: child.PositionVersion}), 409)
	history := decode[api.HistoryPage](t, s.request(a, issuePath(child)+"/history?direction=asc", "", nil), 200)
	if history.Total != 3 || history.Items[1].Action != "delete" || history.Items[1].Source != "bulk" || history.Items[2].Action != "restore" {
		t.Fatalf("missing subtree history: %+v", history)
	}
}
