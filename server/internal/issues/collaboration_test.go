package issues_test

import (
	"fmt"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func collaborationBody(text string, atoms ...fields) api.RichText {
	content := []fields{{"type": "text", "text": text}}
	return api.RichText{"type": "doc", "content": []fields{{"type": "paragraph", "content": append(content, atoms...)}}}
}

func collabAtom(kind, id string) fields { return fields{"type": kind, "attrs": fields{"id": id}} }

func TestThreadPagingReactionsAndModeratedTombstone(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	hidden := s.person(t, a.workspace, "admin")
	b := s.project(t, "TH", viewer, api.Private)
	i := s.card(t, b, "Thread", 0)
	other := s.card(t, b, "Other target", 0)
	path := issuePath(i) + "/comments"
	create := func() response {
		return s.request(viewer, path, "root", api.CreateCommentInput{Body: richtext.Plain("Secret original")})
	}
	root := decode[api.IssueComment](t, create(), 201)
	expect(t, s.request(a, path, "next", api.CreateCommentInput{Body: richtext.Plain("Next root")}), 201)
	comment := "/comments/" + root.Id
	replies := comment + "/replies"
	reply := api.CreateCommentInput{ParentId: &root.Id, Body: richtext.Plain("Reply one")}
	expect(t, s.request(viewer, issuePath(other)+"/comments", "other", reply), 404)
	expect(t, s.request(hidden, replies, "", nil), 404)
	first := decode[api.IssueComment](t, s.request(a, path, "first", reply), 201)
	if first.IssueId != i.Id || first.ParentId == nil || *first.ParentId != root.Id {
		t.Fatal("reply target lost")
	}
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(recipient_id=$2 AND kind='reply') FROM notifications WHERE comment_id=$1`, first.Id, viewer.id)
	expect(t, s.request(viewer, path, "nested", api.CreateCommentInput{Body: reply.Body, ParentId: &first.Id}), 404)
	expect(t, s.request(viewer, "/comments/"+first.Id+"/replies", "", nil), 404)
	reply.Body = richtext.Plain("Reply two")
	second := decode[api.IssueComment](t, s.request(a, path, "second", reply), 201)
	get := func(path string) api.CommentPage {
		t.Helper()
		return decode[api.CommentPage](t, s.request(viewer, path, "", nil), 200)
	}
	for _, id := range []string{root.Id, second.Id} {
		p := get(path + "?limit=1&around=" + id)
		if p.Total != 2 || p.PageCount != 2 || p.Page != 2 || len(p.Items) != 1 || p.Items[0].Id != root.Id || p.Items[0].ReplyCount == nil || *p.Items[0].ReplyCount != 2 {
			t.Fatalf("bad enclosing page: %+v", p)
		}
	}
	if p := get(replies + "?limit=1&around=" + second.Id); p.Page != 2 || p.Total != 2 || len(p.Items) != 1 || p.Items[0].Id != second.Id {
		t.Fatalf("bad reply page: %+v", p)
	}
	expect(t, s.request(a, issuePath(other)+"/comments?around="+first.Id, "", nil), 404)
	expect(t, s.request(a, path+"?around=invalid", "", nil), 400)
	react := func(user account, key, emoji string, active bool) response {
		return s.send(user, "PUT", comment+"/reactions", key, api.ReactionInput{Emoji: emoji, Active: active})
	}
	expect(t, react(hidden, "hidden", "👍", true), 404)
	expect(t, react(a, "bad", "bogus", true), 400)
	results := concurrent(3, func(int) response { return react(a, "like", "👍", true) })
	if decode[api.BatchResult](t, results[0], 200).AffectedCount != 1 || results[0] != results[1] || results[0] != results[2] ||
		decode[api.BatchResult](t, react(a, "again", "👍", true), 200).AffectedCount != 0 {
		t.Fatal("reaction was not idempotent")
	}
	expect(t, react(viewer, "own", "👍", true), 200)
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(recipient_id=$2) FROM notifications WHERE comment_id=$1 AND kind='reaction'`, root.Id, viewer.id)
	check := func(count int, mine bool) {
		t.Helper()
		item := get(path + "?direction=asc").Items[0]
		if item.Reactions == nil || len(*item.Reactions) != 1 || (*item.Reactions)[0] != (api.Reaction{Count: count, Mine: mine, Emoji: "👍"}) {
			t.Fatalf("bad reaction summary: %+v", item.Reactions)
		}
	}
	check(2, true)
	expect(t, react(viewer, "unlike", "👍", false), 200)
	check(1, false)
	remove := func(id string) response {
		return s.send(a, "DELETE", "/comments/"+id, "delete-"+id, api.DeleteCommentInput{ExpectedVersion: 1})
	}
	expect(t, remove(root.Id), 200)
	expect(t, create(), 404)
	expect(t, react(a, "like", "👍", true), 404)
	expect(t, s.request(a, path, "after", reply), 404)
	r := s.request(viewer, path+"?limit=1&around="+first.Id, "", nil)
	tomb := decode[api.CommentPage](t, r, 200).Items[0]
	if strings.Contains(r.body, "Secret original") || tomb.Deleted == nil || !*tomb.Deleted || tomb.Id != root.Id || len(*tomb.Reactions) != 0 || get(replies).Total != 2 {
		t.Fatal("deleted content leaked or thread lost")
	}
	expect(t, remove(first.Id), 200)
	expect(t, remove(second.Id), 200)
	expect(t, s.request(viewer, replies, "", nil), 404)
	if get(path).Total != 1 {
		t.Fatal("empty tombstone remained visible")
	}
}

func (s *site) issueImage(t *testing.T, project, issue string) string {
	t.Helper()
	a := s.admin
	var image string
	err := s.db.QueryRow(t.Context(), `INSERT INTO attachments(workspace_id,project_id,issue_id,author_id,name,media_type,size,image,digest,object_key,state,cleanup_at)
		VALUES ($1,$2,$3,$4,'one.png','image/png',1,true,decode(repeat('00',32),'hex'),'one','ready',NULL) RETURNING id`, a.workspace, project, issue, a.id).Scan(&image)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func TestDuplicateCommentRetainsOnlyItsOwnImageBinding(t *testing.T) {
	s := setup(t)
	a := s.admin
	b := s.project(t, "IM", a, api.Workspace)
	source := s.card(t, b, "Source", 0)
	image := s.issueImage(t, b.Project.Id, source.Id)
	picture := collabAtom("privateImage", image)
	body := collaborationBody("Original", picture)
	save := func(i api.Issue, key string, body api.RichText) response {
		return s.send(a, "PUT", issuePath(i)+"/body", key, api.SaveBodyInput{ExpectedBodyVersion: i.BodyVersion, Body: body})
	}
	expect(t, save(source, "embed", body), 200)
	dup := decode[api.Issue](t, s.request(a, issuePath(source)+"/duplicate", "duplicate", fields{}), 201)
	comments := issuePath(dup) + "/comments"
	post := func(key string, body api.RichText) response {
		return s.request(a, comments, key, api.CreateCommentInput{Body: body})
	}
	c := decode[api.IssueComment](t, post("with-image", body), 201)
	expect(t, save(dup, "clear-description", richtext.Plain("Removed")), 200)
	edit := func(c api.IssueComment, key string, body api.RichText) response {
		return s.send(a, "PATCH", "/comments/"+c.Id, key, api.EditCommentInput{ExpectedVersion: c.Version, Body: body})
	}
	c = decode[api.IssueComment](t, edit(c, "retain", collaborationBody("Edited", picture)), 200)
	s.assertWorkflow(t, `SELECT count(*)=1 FROM attachment_refs WHERE comment_id=$1 AND attachment_id=$2`, c.Id, image)

	// The surviving binding is not permission for another comment to use it.
	expect(t, post("borrow", body), 404)
	sibling := decode[api.IssueComment](t, post("sibling", richtext.Plain("Other")), 201)
	expect(t, edit(sibling, "borrow-on-edit", body), 404)
	c = decode[api.IssueComment](t, edit(c, "remove-image", richtext.Plain("No image")), 200)
	expect(t, edit(c, "reintroduce", body), 404)
}

func TestWatcherEligibilityMentionsAndBindings(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer, member := s.person(t, a.workspace, "viewer"), s.person(t, a.workspace, "member")
	hidden := s.person(t, a.workspace, "viewer")
	b := s.project(t, "WT", viewer, api.Private)
	s.exec(t, `INSERT INTO project_access VALUES ($1,$2,$3)`, a.workspace, b.Project.Id, member.id)
	i := s.card(t, b, "Watched", 0)
	other := s.card(t, b, "No borrowing images", 0)
	path := issuePath(i)
	watch := func(user account, key string, on bool) response {
		return s.send(user, "PUT", path+"/watchers", key, api.WatchInput{Watching: on})
	}
	if got := decode[api.IssueWatchers](t, s.request(viewer, path+"/watchers", "", nil), 200); got.Watching || got.Count != 1 || got.People[0].Id != a.id {
		t.Fatal("creator not subscribed")
	}
	expect(t, watch(hidden, "hidden", true), 404)
	expect(t, s.send(viewer, "PUT", path+"/watchers", "other", fields{"watching": true, "userId": member.id}), 400)
	first := watch(viewer, "on", true)
	if got := decode[api.IssueWatchers](t, first, 200); !got.Watching || got.Count != 2 || first != watch(viewer, "on", true) {
		t.Fatal("subscription or receipt mismatch")
	}
	if got := decode[api.IssueWatchers](t, watch(viewer, "off", false), 200); got.Watching || got.Count != 1 {
		t.Fatal("unwatch failed")
	}
	if first != watch(viewer, "on", true) || decode[api.IssueWatchers](t, s.request(viewer, path+"/watchers", "", nil), 200).Watching {
		t.Fatal("subscription receipt reapplied after unwatch")
	}
	expect(t, watch(viewer, "again", true), 200)
	expect(t, watch(a, "directory", true), 200)
	image := s.issueImage(t, b.Project.Id, i.Id)
	mention := collabAtom("mention", viewer.id)
	picture := collabAtom("privateImage", image)
	body := collaborationBody("Look here", mention, mention, picture)
	comment := func(i api.Issue, key string, body api.RichText) response {
		return s.request(member, issuePath(i)+"/comments", key, api.CreateCommentInput{Body: body})
	}
	expect(t, comment(other, "wrong-image", body), 404)
	expect(t, comment(i, "wrong-user", collaborationBody("Hidden", collabAtom("mention", hidden.id))), 404)
	posted := comment(i, "post", body)
	c := decode[api.IssueComment](t, posted, 201)
	if posted != comment(i, "post", body) {
		t.Fatal("comment replay changed")
	}
	s.assertWorkflow(t, `SELECT count(*)=1 FROM attachment_refs WHERE comment_id=$1 AND attachment_id=$2`, c.Id, image)
	s.assertWorkflow(t, `SELECT count(*)=2 AND count(*) FILTER (WHERE recipient_id=$2 AND kind='mention')=1
		AND count(*) FILTER (WHERE recipient_id=$3 AND kind='comment')=1 FROM notifications WHERE comment_id=$1`, c.Id, viewer.id, a.id)
	newBody := collaborationBody("More", mention, collabAtom("mention", a.id))
	expect(t, s.send(member, "PATCH", "/comments/"+c.Id, "edit", api.EditCommentInput{ExpectedVersion: 1, Body: newBody}), 200)
	s.assertWorkflow(t, `SELECT count(*)=0 FROM attachment_refs WHERE comment_id=$1`, c.Id)
	s.assertWorkflow(t, `SELECT count(*)=3 AND count(*) FILTER (WHERE recipient_id=$2 AND kind='mention')=1 FROM notifications WHERE comment_id=$1`, c.Id, a.id)
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, b.Project.Id, viewer.id)
	expect(t, watch(viewer, "on", true), 404)
	expect(t, watch(a, "directory", true), 404)
	expect(t, s.request(viewer, path+"/watchers", "", nil), 404)
	if got := decode[api.IssueWatchers](t, s.request(a, path+"/watchers", "", nil), 200); got.Count != 1 || got.People[0].Id != a.id {
		t.Fatal("revoked watcher remained visible")
	}
	latest := decode[api.IssueComment](t, comment(i, "latest", richtext.Plain("Only current members")), 201)
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(recipient_id=$2) FROM notifications WHERE comment_id=$1`, latest.Id, a.id)
}

func TestWorklogAndEstimateConflictsDoNotChangeSprint(t *testing.T) {
	s := setup(t)
	a := s.admin
	member, other := s.person(t, a.workspace, "member"), s.person(t, a.workspace, "member")
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "WL", viewer, api.Workspace)
	plan := s.commandSprint(t, b, "In progress")
	i := s.commandCard(t, b, plan, "Tracked", 0)
	active := s.commandStart(t, b, plan)
	path := issuePath(i)
	input := api.CreateWorklogInput{Minutes: 90, WorkedOn: "2024-02-29", Note: "Private work note"}
	create := func() response { return s.request(member, path+"/worklogs", "create", input) }
	expect(t, s.request(viewer, path+"/worklogs", "denied", input), 403)
	for _, bad := range []api.CreateWorklogInput{{Minutes: 0, WorkedOn: input.WorkedOn}, {Minutes: 1, WorkedOn: "2023-02-29"}, {Minutes: 525601, WorkedOn: input.WorkedOn}, {Minutes: 1, WorkedOn: input.WorkedOn, Note: strings.Repeat("界", 2001)}} {
		expect(t, s.request(member, path+"/worklogs", "bad", bad), 400)
	}
	results := concurrent(4, func(int) response { return create() })
	log := decode[api.Worklog](t, results[0], 201)
	for _, result := range results {
		if result != results[0] || log.Author.Id != member.id || log.WorkedOn != input.WorkedOn || log.Version != 1 {
			t.Fatal("lost worklog identity")
		}
	}
	entry := "/worklogs/" + log.Id
	expect(t, s.request(other, path+"/worklogs", "second", api.CreateWorklogInput{Minutes: 30, WorkedOn: "2024-01-01"}), 201)
	editLog := func(user account, key string, v int64) response {
		return s.send(user, "PATCH", entry, key, api.EditWorklogInput{ExpectedVersion: v, WorkedOn: input.WorkedOn, Minutes: 100, Note: input.Note})
	}
	expect(t, editLog(other, "edit", 1), 403)
	expect(t, editLog(viewer, "edit", 1), 403)
	winner := -1
	for j, result := range concurrent(3, func(j int) response { return editLog(member, fmt.Sprint(j), 1) }) {
		if result.status == 200 && winner == -1 {
			winner = j
		} else {
			expect(t, result, 409)
		}
	}
	if winner < 0 {
		t.Fatal("no successful edit")
	}
	if got := decode[api.Worklog](t, editLog(a, "moderate", 2), 200); got.Version != 3 || got.Author.Id != member.id {
		t.Fatal("moderation changed authorship")
	}
	page := func() api.WorklogPage {
		t.Helper()
		return decode[api.WorklogPage](t, s.request(viewer, path+"/worklogs?limit=1&page=2", "", nil), 200)
	}
	if p := page(); p.Total != 2 || p.TotalMinutes != 130 || p.PageCount != 2 || len(p.Items) != 1 || p.Items[0].WorkedOn != "2024-01-01" || p.EstimateMinutes != nil {
		t.Fatalf("bad worklog page %+v", p)
	}
	estimate := func(actor account, key string, expected, minutes any) response {
		return s.send(actor, "PUT", path+"/estimate", key, fields{"expected": expected, "minutes": minutes})
	}
	expect(t, estimate(viewer, "denied", nil, 0), 403)
	expect(t, estimate(member, "invalid", nil, -1), 400)
	expect(t, s.send(member, "PUT", path+"/estimate", "missing", fields{"expected": nil}), 400)
	zero := estimate(member, "zero", nil, 0)
	expect(t, zero, 200)
	if p := page(); p.EstimateMinutes == nil || *p.EstimateMinutes != 0 || p.TotalMinutes != 130 {
		t.Fatal("zero and absent estimate conflated")
	}
	expect(t, estimate(member, "stale", nil, 90), 409)
	expect(t, estimate(member, "set", 0, 150), 200)
	if zero != estimate(member, "zero", nil, 0) || *page().EstimateMinutes != 150 {
		t.Fatal("estimate receipt reapplied")
	}
	expect(t, estimate(member, "clear", 150, nil), 200)
	s.assertWorkflow(t, `SELECT count(*)=3 FROM notifications WHERE recipient_id=$1 AND issue_id=$2 AND kind='estimate'`, a.id, i.Id)
	remove := func(actor account, v int64) response {
		return s.send(actor, "DELETE", entry, "remove", api.ExpectedVersion{ExpectedVersion: v})
	}
	expect(t, remove(other, 3), 403)
	expect(t, remove(member, 2), 409)
	deleted := remove(a, 3)
	expect(t, deleted, 200)
	if deleted != remove(a, 3) {
		t.Fatal("delete replay failed")
	}
	expect(t, create(), 404)
	expect(t, editLog(member, fmt.Sprint(winner), 1), 404)
	if p := page(); p.Total != 1 || p.TotalMinutes != 30 || p.EstimateMinutes != nil {
		t.Fatal("totals not updated")
	}
	expect(t, s.request(viewer, path+"/comments", "discussion", api.CreateCommentInput{Body: richtext.Plain("Private comment")}), 201)
	s.assertWorkflow(t, `SELECT bool_and(after_state::text NOT LIKE '%Private work note%' AND after_state::text NOT LIKE '%Private comment%') FROM issue_history WHERE issue_id=$1`, i.Id)
	s.eventRecount(t, active, 0)
	s.exec(t, `UPDATE memberships SET role='member' WHERE user_id=$1`, a.id)
	expect(t, remove(a, 3), 403)
	expect(t, s.send(member, "DELETE", path, "delete-issue", fields{}), 200)
	expect(t, s.request(viewer, path+"/worklogs", "", nil), 404)
	expect(t, estimate(member, "zero", nil, 0), 404)
}
