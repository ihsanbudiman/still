package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func TestCommentsVersionsModerationAndReplay(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	member := s.person(t, a.workspace, "member")
	moderator := s.person(t, a.workspace, "admin")
	otherAdmin := s.person(t, a.workspace, "admin")
	outside := s.person(t, "", "admin")
	b := s.project(t, "CM", viewer, api.Private)
	for _, user := range []account{member, moderator} {
		s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", a.workspace, b.Project.Id, user.id)
	}
	i := s.card(t, b, "Discuss", 0)
	path := issuePath(i) + "/comments"
	newComment := api.CreateCommentInput{Body: richtext.Plain("Private content")}
	add := func(actor account) response { return s.request(actor, path, "new", newComment) }
	for _, bad := range []api.RichText{nil, richtext.Plain("  \n\t"), richtext.Plain(strings.Repeat("🌛", 10001)), {"type": "doc", "content": []any{fields{"type": "image"}}}} {
		expect(t, s.request(viewer, path, "bad", api.CreateCommentInput{Body: bad}), 400)
	}
	first := add(viewer)
	c := decode[api.IssueComment](t, first, 201)
	if first != add(viewer) || c.Author.Id != viewer.id || c.Version != 1 || c.EditedAt != nil || c.IssueId != i.Id || !reflect.DeepEqual(c.Body, newComment.Body) {
		t.Fatal("initial comment or replay failed")
	}
	id := "/comments/" + c.Id
	change := api.EditCommentInput{ExpectedVersion: 1, Body: richtext.Plain("Edited")}
	remove := func(actor account, v int64) response {
		return s.send(actor, "DELETE", id, "remove", api.DeleteCommentInput{ExpectedVersion: v})
	}
	for _, other := range []account{otherAdmin, outside} {
		expect(t, add(other), 404)
		expect(t, s.request(other, path, "", nil), 404)
		expect(t, s.request(other, issuePath(i)+"/history", "", nil), 404)
		expect(t, s.send(other, "PATCH", id, "edit", change), 404)
		expect(t, remove(other, 1), 404)
	}
	expect(t, s.send(member, "PATCH", id, "edit", change), 403)
	expect(t, remove(member, 1), 403)
	expect(t, remove(viewer, 0), 400)
	updated := decode[api.IssueComment](t, s.send(viewer, "PATCH", id, "edit", change), 200)
	if updated.EditedAt == nil || updated.Version != 2 || updated.Author != c.Author || !reflect.DeepEqual(updated.Body, change.Body) {
		t.Fatalf("bad edit %+v", updated)
	}
	expect(t, s.send(viewer, "PATCH", id, "stale", change), 409)
	expect(t, remove(viewer, 1), 409)
	change.ExpectedVersion = 2
	change.Body = richtext.Plain("Reviewed")
	moderate := func() response { return s.send(moderator, "PATCH", id, "moderate", change) }
	result := moderate()
	if v := decode[api.IssueComment](t, result, 200); v.Author != c.Author || v.Version != 3 || moderate() != result {
		t.Fatal("moderator changed authorship or replay")
	}
	s.exec(t, "UPDATE memberships SET role='member' WHERE user_id=$1", moderator.id)
	expect(t, moderate(), 403)
	second := decode[api.IssueComment](t, add(member), 201)
	expect(t, s.send(viewer, "DELETE", "/comments/"+second.Id, "lead", api.DeleteCommentInput{ExpectedVersion: 1}), 403)
	for _, query := range []string{"limit=101", "page=-1", "direction=bad", "direction=asc&direction=desc"} {
		for _, suffix := range []string{"comments", "history"} {
			expect(t, s.request(viewer, issuePath(i)+"/"+suffix+"?"+query, "", nil), 400)
		}
	}
	for _, query := range []string{"?limit=1", "?limit=1&direction=asc&page=2"} {
		page := decode[api.CommentPage](t, s.request(viewer, path+query, "", nil), 200)
		if page.Total != 2 || page.PageCount != 2 || len(page.Items) != 1 || page.Items[0].Id != second.Id {
			t.Fatal("incorrect comment order/page")
		}
	}
	deleted := remove(a, 3)
	if v := decode[api.BatchResult](t, deleted, 200); v.AffectedCount != 1 || v.BatchId != nil || remove(a, 3) != deleted {
		t.Fatal("bad deletion result")
	}
	expect(t, add(viewer), 404)
	expect(t, s.send(viewer, "PATCH", id, "edit", api.EditCommentInput{ExpectedVersion: 1, Body: richtext.Plain("Edited")}), 404)
	expect(t, remove(viewer, 3), 404)
	// Even this author's own committed create key may not reveal that
	// a now-deleted comment exists through a 409 instead of a 404.
	expect(t, s.send(viewer, "DELETE", id, "new", api.DeleteCommentInput{ExpectedVersion: 3}), 404)
	expect(t, remove(a, 2), 404) // same deleting actor and key, different payload
	s.exec(t, "UPDATE memberships SET role='member' WHERE user_id=$1", a.id)
	expect(t, remove(a, 3), 403)
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, member.id)
	expect(t, add(member), 404)
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", member.workspace, b.Project.Id, member.id)
	expect(t, s.send(member, "DELETE", "/comments/"+second.Id, "own", api.DeleteCommentInput{ExpectedVersion: 1}), 200)
	page := decode[api.CommentPage](t, s.request(viewer, path, "", nil), 200)
	if page.Items == nil || page.Total != 0 || page.PageCount != 0 || len(page.Items) != 0 {
		t.Fatal("expected empty comment page")
	}
	activity := s.request(viewer, issuePath(i)+"/history", "", nil)
	history := decode[api.HistoryPage](t, activity, 200)
	if history.Total != 7 || strings.Contains(activity.body, "Private content") || strings.Contains(activity.body, "Reviewed") || strings.Contains(activity.body, "before_state") {
		t.Fatal("missing or unsafe activity")
	}
}

func TestConcurrentCommentsAndIssueDeletion(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "CO", a, api.Workspace)
	i := s.card(t, b, "Race", 0)
	path := issuePath(i) + "/comments"
	in := api.CreateCommentInput{Body: richtext.Plain("Text")}
	created := concurrent(8, func(j int) response { return s.request(a, path, "one", in) })
	c := decode[api.IssueComment](t, created[0], 201)
	for _, r := range created {
		if r != created[0] {
			t.Fatal("divergent concurrent comment create")
		}
	}
	attempt := func(j int) response {
		return s.send(a, "PATCH", "/comments/"+c.Id, fmt.Sprintf("edit-%d", j), api.EditCommentInput{ExpectedVersion: 1, Body: richtext.Plain(fmt.Sprint(j))})
	}
	winner := -1
	for j, r := range concurrent(8, attempt) {
		if r.status == 200 {
			if winner != -1 {
				t.Fatal("multiple comment edits won")
			}
			winner = j
		} else {
			expect(t, r, 409)
		}
	}
	if winner < 0 {
		t.Fatal("no winning edit")
	}
	expect(t, s.send(a, "DELETE", issuePath(i), "delete", fields{}), 200)
	expect(t, s.request(a, path, "one", in), 404)
	expect(t, s.request(a, path, "new", in), 404)
	expect(t, s.request(a, path, "", nil), 404)
	expect(t, attempt(winner), 404)
	expect(t, s.send(a, "DELETE", "/comments/"+c.Id, "remove", api.DeleteCommentInput{ExpectedVersion: 2}), 404)
}

func TestDuplicateCopiesOnlyEditableFields(t *testing.T) {
	s := setup(t)
	a := s.admin
	member := s.person(t, a.workspace, "member")
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "DU", viewer, api.Workspace)
	epic := s.child(t, b, api.Epic, nil, "Parent")
	label := decode[api.Label](t, s.request(a, "/projects/DU/labels", "label", fields{"name": "Tag"}), 201)
	release := decode[api.Release](t, s.request(a, "/projects/DU/releases", "release", fields{"name": "Next"}), 201)
	original := decode[api.Issue](t, s.request(a, "/projects/DU/issues", "original", fields{
		"title": strings.Repeat("雪", 255), "type": "bug", "priority": "high", "assigneeId": viewer.id, "columnId": b.Columns[3].Id,
		"parentId": epic.Id, "flagged": true, "releaseId": release.Id, "points": 0, "startDate": "2027-10-01", "dueDate": "2027-10-01",
		"labelIds": []string{label.Id},
	}), 201)
	s.child(t, b, api.Subtask, &original, "Child")
	path := issuePath(original)
	expect(t, s.request(a, path+"/comments", "comment", api.CreateCommentInput{Body: richtext.Plain("Important")}), 201)
	body := api.SaveBodyInput{ExpectedBodyVersion: 1, Body: richtext.Plain("Details")}
	saved := decode[api.Issue](t, s.send(a, "PUT", path+"/body", "body", body), 200)
	duplicate := func(actor account) response { return s.request(actor, path+"/duplicate", "copy", fields{}) }
	expect(t, duplicate(viewer), 403)
	expect(t, s.send(viewer, "PATCH", path, "edit", edit(patch("points", 0, 1))), 403)
	expect(t, s.send(viewer, "PUT", path+"/body", "body", body), 403)
	expect(t, s.send(viewer, "DELETE", path, "delete", fields{}), 403)
	expect(t, s.request(viewer, "/projects/DU/issues/bulk", "bulk", fields{"action": "delete", "items": []fields{{"id": original.Id}}}), 403)
	expect(t, s.request(member, path+"/duplicate", "copy", fields{"title": "Unwanted"}), 400)
	result := duplicate(member)
	copy := decode[api.Issue](t, result, 201)
	if result != duplicate(member) || copy.Id == original.Id || copy.Number != 4 || copy.PositionVersion != 1 || copy.Reporter.Id != member.id || copy.Title != strings.Repeat("雪", 248)+" (copy)" ||
		copy.BodyVersion != 1 || !reflect.DeepEqual(copy.Body, saved.Body) || copy.Description != saved.Description || copy.ColumnId != saved.ColumnId || copy.DoneAt == nil || copy.DoneAt.Equal(*saved.DoneAt) ||
		copy.ChildCount != 0 || len(*copy.Children) != 0 || *copy.DescendantCount != 0 || copy.Parent.Id != epic.Id || copy.Type != api.Bug || copy.Assignee.Id != viewer.id || !copy.Flagged || copy.Priority != api.High || *copy.Points != 0 ||
		*copy.StartDate != *saved.StartDate || *copy.DueDate != *saved.DueDate || !reflect.DeepEqual(copy.Labels, saved.Labels) || *copy.Release != release {
		t.Fatalf("bad copy: %+v", copy)
	}
	if decode[api.HistoryPage](t, s.request(a, issuePath(copy)+"/history", "", nil), 200).Total != 1 || decode[api.CommentPage](t, s.request(a, issuePath(copy)+"/comments", "", nil), 200).Total != 0 {
		t.Fatal("copied comment or activity")
	}
	expect(t, s.send(member, "DELETE", path, "delete", fields{}), 200)
	expect(t, duplicate(member), 404)
	expect(t, s.send(a, "PUT", path+"/body", "body", body), 404)
	s.detail(t, copy)
}

func TestHistoryDistinguishesPeopleWithTheSameName(t *testing.T) {
	s := setup(t)
	b := s.project(t, "NS", s.admin, api.Workspace)
	a := s.person(t, s.admin.workspace, "member")
	other := s.person(t, s.admin.workspace, "member")
	i := decode[api.Issue](t, s.request(s.admin, "/projects/NS/issues", "namesakes", api.CreateIssueInput{
		Title: "Same names", ColumnId: b.Columns[0].Id, AssigneeId: &a.id, ReporterId: &a.id,
	}), 201)
	expect(t, s.send(s.admin, "PATCH", issuePath(i), "change", edit(
		patch("assigneeId", a.id, other.id), patch("reporterId", a.id, other.id))), 200)
	history := decode[api.HistoryPage](t, s.request(s.admin, issuePath(i)+"/history", "", nil), 200)
	changes := history.Items[0].Changes
	if len(changes) != 2 || changes[0].Field != "Assignee" || changes[1].Field != "Reporter" {
		t.Fatalf("lost assignment between two members with identical names: %+v", changes)
	}
	for _, c := range changes {
		if c.Before == nil || c.After == nil || *c.Before == *c.After ||
			!strings.HasPrefix(*c.Before, "member · "+a.id[:8]) || !strings.HasPrefix(*c.After, "member · "+other.id[:8]) {
			t.Fatalf("assignment is ambiguous: %+v", c)
		}
	}
}

func TestHistoryDistinguishesLabelsContainingDelimiters(t *testing.T) {
	s := setup(t)
	b := s.project(t, "LC", s.admin, api.Private)
	label := func(name, key string) string {
		t.Helper()
		return decode[api.Label](t, s.request(s.admin, "/projects/LC/labels", key, fields{"name": name}), 201).Id
	}
	single := label("API, Web", "joined")
	alpha := label("API", "first")
	beta := label("Web", "second")
	quoted := label(`"API, Web"`, "quoted")
	i := decode[api.Issue](t, s.request(s.admin, "/projects/LC/issues", "create", fields{
		"title": "Distinct labels", "columnId": b.Columns[0].Id, "labelIds": []string{single},
	}), 201)
	for j, tc := range []struct {
		remove, add   []string
		before, after string
	}{
		{[]string{single}, []string{alpha, beta}, `"API, Web"`, `API, Web`},
		{[]string{alpha, beta}, []string{single}, `API, Web`, `"API, Web"`},
		{[]string{single}, []string{quoted}, `"API, Web"`, `"\"API, Web\""`},
	} {
		in := fields{"removeLabelIds": tc.remove, "addLabelIds": tc.add}
		expect(t, s.send(s.admin, "PATCH", issuePath(i), fmt.Sprintf("swap-%d", j), in), 200)
		page := decode[api.HistoryPage](t, s.request(s.admin, issuePath(i)+"/history?limit=1", "", nil), 200)
		changes := page.Items[0].Changes
		if len(changes) != 1 || changes[0].Field != "Labels" || changes[0].Before == nil || changes[0].After == nil ||
			*changes[0].Before != tc.before || *changes[0].After != tc.after {
			if len(changes) == 1 && changes[0].Before != nil && changes[0].After != nil {
				t.Fatalf("label change %d got %q -> %q, want %q -> %q", j, *changes[0].Before, *changes[0].After, tc.before, tc.after)
			}
			t.Fatalf("missing label change %d: %+v", j, changes)
		}
	}
}
