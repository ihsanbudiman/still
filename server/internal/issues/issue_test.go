package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

type fields map[string]any

func patch(field string, expected, next any) fields {
	return fields{"field": field, "expected": expected, "value": next}
}

func edit(changes ...fields) fields { return fields{"changes": changes} }
func issuePath(i api.Issue) string  { return "/issues/" + i.Id }

func (s *site) detail(t *testing.T, i api.Issue) api.Issue {
	t.Helper()
	return decode[api.Issue](t, s.request(s.admin, fmt.Sprintf("/projects/%s/issues/%d", strings.Split(i.Key, "-")[0], i.Number), "", nil), 200)
}

func (s *site) child(t *testing.T, b api.Board, kind api.IssueType, parent *api.Issue, title string) api.Issue {
	t.Helper()
	in := api.CreateIssueInput{Type: &kind, Title: title, ColumnId: b.Columns[0].Id, AssigneeId: &s.admin.id}
	if parent != nil {
		in.ParentId = &parent.Id
	}
	return decode[api.Issue](t, s.request(s.admin, "/projects/"+b.Project.Key+"/issues", "create-"+title, in), 201)
}

func TestMultilineDescriptionRoundTrip(t *testing.T) {
	s := setup(t)
	b := s.project(t, "ML", s.admin, api.Workspace)
	const path = "/projects/ML/issues"
	for j, text := range []string{strings.Repeat("a\n", 6000), strings.Repeat("界\n", 10000)} {
		in := api.CreateIssueInput{Title: "Multiline", ColumnId: b.Columns[0].Id, Description: &text}
		i := decode[api.Issue](t, s.request(s.admin, path, fmt.Sprintf("create-%d", j), in), 201)
		if i.Description != text || i.Body == nil {
			t.Fatal("plain description not preserved")
		}
		// The expanded document must fit through the editor's save endpoint.
		save := api.SaveBodyInput{ExpectedBodyVersion: i.BodyVersion, Body: *i.Body}
		saved := decode[api.Issue](t, s.send(s.admin, "PUT", issuePath(i)+"/body", fmt.Sprintf("save-%d", j), save), 200)
		if saved.BodyVersion != 2 || saved.Description != text {
			t.Fatal("saved document diverged")
		}
	}
	in := fields{"title": "Too many lines", "columnId": b.Columns[0].Id, "description": strings.Repeat("\n", 20001)}
	expect(t, s.request(s.admin, path, "long", in), 400)
	s.counts(t, b.Project.Id, 2, 2)
}

func TestIssueDetailsTaxonomyAndStatus(t *testing.T) {
	s := setup(t)
	a := s.admin
	member := s.person(t, a.workspace, "member")
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "HI", viewer, api.Workspace)
	const path = "/projects/HI"
	for _, suffix := range []string{"/labels", "/releases"} {
		expect(t, s.request(viewer, path+suffix, "viewer", fields{"name": "Team"}), 403)
		for _, name := range []string{" ", strings.Repeat("a", 101), "a\x00"} {
			expect(t, s.request(member, path+suffix, "invalid", fields{"name": name}), 400)
		}
	}
	expect(t, s.request(a, path+"/labels", "bad", fields{"name": "Team", "color": "red"}), 400)
	labelInput := fields{"name": " Team ", "color": "#fedcba"}
	result := s.request(member, path+"/labels", "label", labelInput)
	label := decode[api.Label](t, result, 201)
	if label.Name != "Team" || label.Color != "#fedcba" || result != s.request(member, path+"/labels", "label", labelInput) {
		t.Fatal("label normalization or replay failed")
	}
	release := decode[api.Release](t, s.request(member, path+"/releases", "release", fields{"name": " Team "}), 201)
	for _, suffix := range []string{"/labels", "/releases"} {
		expect(t, s.request(member, path+suffix, "duplicate", fields{"name": "team"}), 409)
	}
	epic := s.child(t, b, api.Epic, nil, "Root")
	in := fields{"title": " Child ", "type": "story", "columnId": b.Columns[0].Id, "parentId": epic.Id, "reporterId": member.id,
		"assigneeId": viewer.id, "points": 0, "startDate": "2028-02-29", "dueDate": "2028-03-01", "releaseId": release.Id,
		"labelIds": []string{label.Id}, "flagged": true, "description": "One\n\nTwo 🌏"}
	child := decode[api.Issue](t, s.request(a, path+"/issues", "child", in), 201)
	if child.Parent == nil || child.Parent.Key != epic.Key || child.Parent.Assignee.Id != a.id || child.Reporter.Id != member.id || child.Assignee.Id != viewer.id ||
		child.Points == nil || *child.Points != 0 || *child.StartDate != "2028-02-29" || *child.DueDate != "2028-03-01" || *child.Release != release ||
		!reflect.DeepEqual(child.Labels, []api.Label{label}) || !child.Flagged || child.BodyVersion != 1 || !reflect.DeepEqual(*child.Body, richtext.Plain(child.Description)) {
		t.Fatalf("incomplete create: %+v", child)
	}
	sub := s.child(t, b, api.Subtask, &child, "Sub")
	other := s.child(t, b, api.Bug, &epic, "Bug")
	task := s.child(t, b, api.Task, nil, "Task")
	s.exec(t, `UPDATE columns SET category='done' WHERE project_id=$1 AND position=2`, b.Project.Id)
	move := func(i api.Issue, index int, key string) api.Issue {
		t.Helper()
		return decode[api.Issue](t, s.send(member, "PATCH", issuePath(i), key, edit(patch("columnId", i.ColumnId, b.Columns[index].Id))), 200)
	}
	done := move(child, 3, "complete")
	alsoDone := move(done, 2, "complete-again")
	if done.DoneAt == nil || !done.DoneAt.Equal(*alsoDone.DoneAt) || alsoDone.PositionVersion != 3 || alsoDone.Body == nil || (*alsoDone.Children)[0].Id != sub.Id {
		t.Fatal("completion semantics or detail lost")
	}
	expect(t, s.request(a, movePath(child), "stale", api.MoveIssueInput{ColumnId: child.ColumnId, ExpectedPositionVersion: 1}), 409)
	root := s.detail(t, epic)
	if root.ChildCount != 2 || root.ChildDone != 1 || *root.DescendantCount != 3 || (*root.Children)[0].Id != other.Id || (*root.Children)[1].Assignee.Id != viewer.id {
		t.Fatalf("bad root: %+v", root)
	}
	list := decode[[]api.Issue](t, s.request(a, path+"/issues", "", nil), 200)
	cards := decode[api.Board](t, s.request(a, boardPath(b.Project), "", nil), 200).Cards
	if len(list) != 5 || list[0].ChildDone != 1 || list[0].ChildCount != 2 || list[1].Id != sub.Id ||
		len(cards) != 3 || cards[0].Id != other.Id || cards[1].Id != task.Id || cards[2].Id != child.Id ||
		cards[2].ChildCount != 1 || cards[2].Children != nil || cards[2].Body != nil || cards[2].DescendantCount != nil {
		t.Fatal("board, list or summary mismatch")
	}
	reopened := move(alsoDone, 0, "reopen")
	if reopened.DoneAt != nil || reopened.PositionVersion != 4 || s.detail(t, epic).ChildDone != 0 {
		t.Fatal("reopen failed")
	}
	clear := edit(patch("reporterId", member.id, a.id), patch("assigneeId", viewer.id, nil), patch("startDate", "2028-02-29", nil), patch("dueDate", "2028-03-01", nil),
		patch("releaseId", release.Id, nil), patch("flagged", true, false), patch("points", 0, nil), patch("parentId", epic.Id, nil), patch("title", "Child", " Changed "), patch("priority", "medium", "highest"))
	clear["removeLabelIds"] = []string{label.Id}
	v := decode[api.Issue](t, s.send(member, "PATCH", issuePath(child), "clear", clear), 200)
	if v.Assignee != nil || v.Points != nil || v.StartDate != nil || v.DueDate != nil || v.Release != nil || v.Parent != nil ||
		v.Flagged || v.Title != "Changed" || v.Priority != api.Highest || v.Reporter.Id != a.id || v.Labels == nil || len(v.Labels) != 0 || v.PositionVersion != 4 {
		t.Fatalf("clear failed: %+v", v)
	}
	page := decode[api.HistoryPage](t, s.request(viewer, issuePath(child)+"/history?limit=2", "", nil), 200)
	if page.Total != 5 || page.PageCount != 3 || len(page.Items) != 2 || page.Items[0].Actor.Id != member.id ||
		page.Items[1].Changes[0].Field != "Status" || *page.Items[1].Changes[0].Before != "In review" {
		t.Fatalf("bad history: %+v", page)
	}
	values := map[string]string{}
	for _, c := range page.Items[0].Changes {
		if c.Before != nil {
			values[c.Field] = *c.Before
		}
	}
	for field, want := range map[string]string{"Title": "Child", "Assignee": "viewer", "Reporter": "member", "Points": "0", "Labels": "Team", "Release": "Team",
		"Parent": epic.Key, "Start date": "2028-02-29", "Flagged": "Yes"} {
		if values[field] != want {
			t.Fatalf("missing readable %s in %v", field, values)
		}
	}
}

func TestIssueValidationAndScopedRelationships(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "VV", a, api.Private)
	outside := s.person(t, a.workspace, "member")
	other := s.project(t, "OO", a, api.Private)
	foreign := s.child(t, other, api.Epic, nil, "Other")
	label := decode[api.Label](t, s.request(a, "/projects/OO/labels", "l", fields{"name": "Wrong"}), 201)
	release := decode[api.Release](t, s.request(a, "/projects/OO/releases", "r", fields{"name": "Wrong"}), 201)
	const path = "/projects/VV/issues"
	epic := s.child(t, b, api.Epic, nil, "Root")
	child := s.child(t, b, api.Task, &epic, "Child")
	sub := s.child(t, b, api.Subtask, &child, "Sub")
	for _, bad := range []fields{
		{"type": "epic", "parentId": epic.Id}, {"type": "subtask", "parentId": epic.Id}, {"parentId": child.Id}, {"parentId": sub.Id},
		{"reporterId": nil}, {"flagged": nil}, {"points": 1000001}, {"points": -1}, {"points": 0.9}, {"points": "1"},
		{"startDate": "2025-02-29"}, {"dueDate": "0000-01-01"}, {"dueDate": "2026-02-03", "startDate": "2026-02-04"},
		{"labelIds": []string{label.Id, strings.ToUpper(label.Id)}}, {"body": richtext.Plain("rich"), "description": "text"}, {"body": fields{"type": "html"}},
	} {
		bad["columnId"] = child.ColumnId
		bad["title"] = "Invalid"
		expect(t, s.request(a, path, "bad", bad), 400)
	}
	for _, bad := range []fields{{"reporterId": outside.id}, {"parentId": foreign.Id}, {"releaseId": release.Id}, {"labelIds": []string{label.Id}}} {
		bad["title"] = "No"
		bad["columnId"] = child.ColumnId
		expect(t, s.request(a, path, "bad", bad), 404)
	}
	for _, bad := range []fields{
		{}, edit(fields{"field": "points", "expected": nil}), edit(fields{"field": "points", "value": 0}), edit(patch("points", nil, "3")), edit(patch("points", nil, 1.25)),
		edit(patch("points", nil, -1)), edit(patch("points", "", 0)), edit(patch("points", nil, 1000001)), edit(patch("flagged", false, nil)), edit(patch("flagged", nil, false)),
		edit(patch("title", "Child", nil)), edit(patch("title", "Child", []string{"x"})), edit(patch("title", "Child", "\x00")), edit(patch("title", "Child", "")),
		edit(patch("type", "task", "subtask")), edit(patch("type", "task", "epic"), patch("parentId", epic.Id, nil)), edit(patch("parentId", epic.Id, sub.Id)), edit(patch("parentId", epic.Id, child.Id)),
		edit(patch("priority", "medium", "urgent")), edit(patch("priority", "medium", "high"), patch("priority", "high", "low")), edit(patch("body", nil, "bad")),
		edit(patch("startDate", nil, "2026-02-30")), edit(patch("dueDate", nil, "2028-01-01"), patch("startDate", nil, "2028-02-01")),
		{"addLabelIds": []string{label.Id}, "removeLabelIds": []string{label.Id}},
	} {
		expect(t, s.send(a, "PATCH", issuePath(child), "bad", bad), 400)
	}
	for _, bad := range []fields{
		edit(patch("assigneeId", a.id, outside.id)), edit(patch("reporterId", a.id, outside.id)),
		edit(patch("releaseId", nil, release.Id)), edit(patch("parentId", epic.Id, foreign.Id)),
		edit(patch("columnId", child.ColumnId, foreign.ColumnId)), {"removeLabelIds": []string{label.Id}},
	} {
		expect(t, s.send(a, "PATCH", issuePath(child), "bad", bad), 404)
	}
	expect(t, s.send(a, "PATCH", issuePath(epic), "bad", edit(patch("type", "epic", "task"))), 400)
	expect(t, s.send(a, "PATCH", issuePath(sub), "bad", edit(patch("parentId", child.Id, nil))), 400)
	s.counts(t, b.Project.Id, 3, 0)
	in := edit(patch("points", nil, 1000000))
	expect(t, s.send(a, "PATCH", issuePath(child), "nullable", in), 200)
	expect(t, s.send(a, "PATCH", issuePath(child), "nullable", edit(fields{"field": "points", "value": 1000000})), 400)
	expect(t, s.request(a, path, "nulls", fields{"title": "Clear", "columnId": child.ColumnId, "parentId": nil, "releaseId": nil, "points": nil, "startDate": nil, "dueDate": nil, "assigneeId": nil}), 201)
}

func TestUnusedLabelsCanBeDeleted(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "DL", a, api.Workspace)
	const base = "/projects/DL"
	create := func(key, name string) api.Label {
		t.Helper()
		return decode[api.Label](t, s.request(a, base+"/labels", key, fields{"name": name}), 201)
	}
	unused := create("unused", "Unused")
	used := create("used", "Used")
	scoped := create("scoped", "Scoped")
	s.project(t, "OT", a, api.Workspace)

	issue := decode[api.Issue](t, s.request(a, base+"/issues", "issue", fields{
		"title": "Uses a label", "columnId": b.Columns[0].Id, "labelIds": []string{used.Id},
	}), 201)
	if issue.Labels[0].Id != used.Id {
		t.Fatal("label was not attached")
	}
	expect(t, s.request(a, base+"/boards", "board", fields{
		"kind": "flow", "name": "Scoped board", "scope": fields{"kind": "label", "labelId": scoped.Id},
	}), 201)

	expect(t, s.send(viewer, "DELETE", base+"/labels/"+unused.Id, "denied", fields{}), 403)
	expect(t, s.send(a, "DELETE", base+"/labels/"+used.Id, "used", fields{}), 409)
	expect(t, s.send(a, "DELETE", base+"/labels/"+scoped.Id, "scoped", fields{}), 409)
	expect(t, s.send(a, "DELETE", "/projects/OT/labels/"+used.Id, "foreign", fields{}), 404)
	expect(t, s.send(a, "DELETE", base+"/labels/not-an-id", "invalid", fields{}), 404)

	deleted := decode[api.DeletedLabel](t, s.send(a, "DELETE", base+"/labels/"+unused.Id, "delete", fields{}), 200)
	if deleted.Id != unused.Id {
		t.Fatal("deleted label id mismatch")
	}
	// The committed receipt is replayed even after the row is gone.
	expect(t, s.send(a, "DELETE", base+"/labels/"+unused.Id, "delete", fields{}), 200)
	expect(t, s.send(a, "DELETE", base+"/labels/"+unused.Id, "again", fields{}), 404)

	options := decode[api.IssueOptions](t, s.request(a, base+"/issue-options", "", nil), 200)
	for _, item := range options.Labels {
		if item.Id == unused.Id {
			t.Fatal("deleted label is still listed")
		}
	}
	if len(options.Labels) != 2 {
		t.Fatalf("unexpected labels after deletion: %+v", options.Labels)
	}
}
