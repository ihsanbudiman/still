package issues_test

import (
	"strings"
	"testing"

	"still/internal/api"
)

func TestTimelineProjectAndLiveHierarchy(t *testing.T) {
	s := setup(t)
	viewer := s.person(t, s.admin.workspace, "viewer")
	peer := s.person(t, s.admin.workspace, "admin")
	other := s.person(t, "", "admin")
	b := s.project(t, "TL", viewer, api.Private)
	const path = "/projects/TL/timeline"
	get := func(a account) response { return s.request(a, path, "", nil) }
	expect(t, get(account{}), 401)
	expect(t, get(peer), 404)
	expect(t, get(other), 404)
	empty := decode[api.Timeline](t, get(viewer), 200)
	if empty.ProjectId != b.Project.Id || empty.Sprints == nil || empty.Issues == nil || len(empty.Sprints)+len(empty.Issues) != 0 {
		t.Fatal("empty timeline must provide arrays")
	}
	expect(t, s.request(viewer, path+"?project=ZZ", "", nil), 400)
	elsewhere := s.project(t, "OO", s.admin, api.Workspace)
	s.child(t, elsewhere, api.Task, nil, "Other project")
	s.commandSprint(t, elsewhere, "Other interval")
	epic := s.child(t, b, api.Epic, nil, "Travel")
	in := fields{"title": "Prepare luggage", "type": "story", "columnId": b.Columns[3].Id, "parentId": epic.Id,
		"assigneeId": viewer.id, "startDate": "2024-02-29", "dueDate": "2024-03-01", "description": "Timeline omits full content"}
	done := decode[api.Issue](t, s.request(s.admin, "/projects/TL/issues", "done-item", in), 201)
	s.child(t, b, api.Subtask, &done, "Hidden sub-task")
	open := s.child(t, b, api.Task, &epic, "Review the plan")
	retired := s.child(t, b, api.Bug, &epic, "Deleted child")
	loose := decode[api.Issue](t, s.request(s.admin, "/projects/TL/issues", "single-date", fields{"title": "Pack water", "columnId": b.Columns[0].Id, "dueDate": "2025-11-02"}), 201)
	plan := s.commandSprint(t, b, "Work to schedule")
	expect(t, s.send(s.admin, "DELETE", issuePath(retired), "delete", fields{}), 200)
	got := get(viewer)
	for _, v := range []string{"Timeline omits full content", "Deleted child", "Hidden sub-task", "Other project", "Other interval", "bodyVersion"} {
		if strings.Contains(got.body, v) {
			t.Fatalf("unexpected payload: %s", v)
		}
	}
	timeline := decode[api.Timeline](t, got, 200)
	if timeline.Revision != s.commandRevision(t, b) || len(timeline.Sprints) != 1 || timeline.Sprints[0].Id != plan.Id || len(timeline.Issues) != 4 {
		t.Fatal("inconsistent timeline revision, issue scope or sprint directory")
	}
	rows := timeline.Issues
	for j, i := range []api.Issue{epic, done, open, loose} {
		if rows[j].Id != i.Id || rows[j].Key != i.Key || rows[j].Title != i.Title || rows[j].Type != i.Type {
			t.Fatal("unanticipated order or identity")
		}
	}
	if rows[0].ChildCount != 2 || rows[0].ChildDone != 1 || rows[1].ChildCount != 0 || rows[1].ParentId == nil || *rows[1].ParentId != epic.Id || rows[1].Assignee == nil || rows[1].Assignee.Id != viewer.id || rows[1].Category != api.Done {
		t.Fatal("wrong hierarchy, progress or assignment")
	}
	if rows[1].StartDate == nil || *rows[1].StartDate != "2024-02-29" || rows[1].DueDate == nil || *rows[1].DueDate != "2024-03-01" || rows[3].StartDate != nil || rows[3].DueDate == nil || *rows[3].DueDate != "2025-11-02" || rows[3].Assignee != nil {
		t.Fatal("date or optional assignment lost in projection")
	}
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, viewer.id)
	expect(t, get(viewer), 404)
}
