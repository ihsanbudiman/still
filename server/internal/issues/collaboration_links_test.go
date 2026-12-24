package issues_test

import (
	"testing"

	"still/internal/api"
	"still/internal/docs"
	"still/internal/richtext"
)

func TestIssueLinkDirectionPagingReplayAndVisibility(t *testing.T) {
	s := setup(t)
	a := s.admin
	member := s.person(t, a.workspace, "member")
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "LK", viewer, api.Workspace)
	plan := s.commandSprint(t, b, "Plan")
	left := s.commandCard(t, b, plan, "Left", 0)
	right := s.commandCard(t, b, plan, "Right", 1)
	active := s.commandStart(t, b, plan)
	other := s.project(t, "LX", member, api.Private)
	outside := s.card(t, other, "Outside", 0)
	link := func(actor account, from, to api.Issue, kind, key string) response {
		return s.request(actor, issuePath(from)+"/links", key, api.LinkIssueInput{Kind: kind, TargetId: to.Id})
	}
	get := func(i api.Issue, query string) api.IssueLinks {
		t.Helper()
		return decode[api.IssueLinks](t, s.request(viewer, issuePath(i)+"/links"+query, "", nil), 200)
	}
	expect(t, link(viewer, left, right, "relates", "denied"), 403)
	expect(t, link(member, left, left, "relates", "self"), 400)
	expect(t, link(member, left, right, "unsupported", "bad"), 400)
	expect(t, link(member, left, outside, "relates", "cross-project"), 404)
	expect(t, s.request(viewer, issuePath(outside)+"/links", "", nil), 404)
	var first api.IssueLink
	for j, pair := range [][2]string{{"blocked_by", "blocks"}, {"duplicates", "duplicated_by"}, {"caused_by", "causes"}, {"relates", "relates"}} {
		kind, inverse := pair[0], pair[1]
		r := link(member, left, right, kind, kind)
		got := decode[api.IssueLink](t, r, 201)
		if j == 0 {
			first = got
		}
		if got.Kind != kind || got.Issue.Id != right.Id || got.Issue.Title != right.Title || r != link(member, left, right, kind, kind) {
			t.Fatalf("wrong direction or replay: %+v", got)
		}
		expect(t, link(member, right, left, inverse, "inverse-"+inverse), 409)
		found := false
		for _, back := range get(right, "").Issues {
			if back.Id == got.Id && back.Kind == inverse && back.Issue.Id == left.Id {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing inverse %s", inverse)
		}
	}
	// The creator watches both issues. Each logical link delivers only once.
	s.assertWorkflow(t, `SELECT count(*)=4 AND bool_and(recipient_id=$2) FROM notifications WHERE project_id=$1 AND kind='link'`, b.Project.Id, a.id)
	p1, p2 := get(left, "?limit=2"), get(left, "?limit=2&page=2")
	if p1.Page != 1 || p2.Page != 2 || p1.IssueCount != 4 || p1.PageCount != 2 || len(p1.Issues) != 2 || len(p2.Issues) != 2 || p1.Issues[0].Id == p2.Issues[0].Id {
		t.Fatal("bad link paging")
	}
	remove := func(actor account, key string) response {
		return s.send(actor, "DELETE", "/issue-links/"+first.Id, key, fields{})
	}
	expect(t, remove(viewer, "denied"), 403)
	deleted := remove(member, "unlink")
	expect(t, deleted, 200)
	expect(t, remove(member, "fresh"), 404)
	expect(t, link(member, left, right, "blocked_by", "blocked_by"), 404)
	newLink := decode[api.IssueLink](t, link(member, right, left, "blocks", "relink"), 201)
	if newLink.Id == first.Id || deleted != remove(member, "unlink") || get(left, "").IssueCount != 4 {
		t.Fatal("delete receipt affected the new edge")
	}
	s.eventRecount(t, active, 0)
	expect(t, s.send(a, "DELETE", issuePath(right), "remove-right", fields{}), 200)
	if got := get(left, ""); got.IssueCount != 0 || len(got.Issues) != 0 {
		t.Fatal("deleted issue projected through a link")
	}
	expect(t, link(member, left, right, "duplicates", "duplicates"), 404)
	expect(t, remove(member, "unlink"), 404)
	expect(t, s.send(member, "DELETE", "/issue-links/"+newLink.Id, "remove-hidden", fields{}), 404)
}

func TestRetainedChipReappearsInBothProjectionsAfterIssueRestore(t *testing.T) {
	s := setup(t)
	docs.Register(s.mux, s.db)
	a := s.admin
	b := s.project(t, "RC", a, api.Workspace)
	i := s.card(t, b, "Referenced", 0)
	chip := collabAtom("issueChip", i.Id)
	input := api.CreateDocInput{Title: "Notes", Body: collaborationBody("See", chip)}
	d := decode[api.DocSummary](t, s.request(a, "/projects/RC/docs", "create", input), 201)
	path, links := "/docs/"+d.Id, issuePath(i)+"/links"
	deleted := decode[api.BatchResult](t, s.send(a, "DELETE", issuePath(i), "delete", fields{}), 200)
	save := api.SaveDocInput{ExpectedVersion: d.Version, Title: d.Title, Body: collaborationBody("Updated text", chip)}
	expect(t, s.send(a, "PUT", path, "save", save), 200)
	expect(t, s.request(a, "/projects/RC/docs", "new-hidden-chip", input), 404)
	if page := decode[api.DocDetail](t, s.request(a, path, "", nil), 200); len(page.Issues) != 0 {
		t.Fatal("retained chip exposed a deleted issue")
	}
	expect(t, s.request(a, links, "", nil), 404)

	expect(t, s.request(a, "/delete-batches/"+*deleted.BatchId+"/restore", "restore", fields{}), 200)
	page := decode[api.DocDetail](t, s.request(a, path, "", nil), 200)
	if len(page.Issues) != 1 || page.Issues[0].Issue.Id != i.Id || !page.Issues[0].Embedded || page.Issues[0].Manual {
		t.Fatal("restored issue missing from the saved page")
	}
	back := decode[api.IssueLinks](t, s.request(a, links, "", nil), 200)
	if back.DocCount != 1 || len(back.Docs) != 1 || back.Docs[0] != (api.DocLink{Id: d.Id, Title: d.Title, Embedded: true}) {
		t.Fatal("restored issue missing its embedded page backlink")
	}
}

func TestPageDiscussionsAndIndependentDocumentLinks(t *testing.T) {
	s := setup(t)
	docs.Register(s.mux, s.db)
	a := s.admin
	viewer, hidden := s.person(t, a.workspace, "viewer"), s.person(t, a.workspace, "admin")
	b := s.project(t, "PD", viewer, api.Private)
	i := s.card(t, b, "Embedded", 0)
	other := s.project(t, "PX", a, api.Private)
	outside := s.card(t, other, "Different project", 0)
	body := collaborationBody("Hello 🌍", collabAtom("issueChip", i.Id))
	d := decode[api.DocSummary](t, s.request(a, "/projects/PD/docs", "page", api.CreateDocInput{Title: "Notes", Body: body}), 201)
	path := "/docs/" + d.Id
	page := path + "/comments"
	inline := func() response {
		return s.request(viewer, path+"/inline-comments", "anchor", api.InlineCommentInput{SourceVersion: 1, Start: 6, End: 7, Quote: "🌍", Prefix: "Hello ", Body: richtext.Plain("An inline comment")})
	}
	result := inline()
	root := decode[api.IssueComment](t, result, 201)
	if result != inline() || root.Anchor == nil || root.Anchor.CurrentStart == nil || *root.Anchor.CurrentStart != 6 || root.DocId == nil || *root.DocId != d.Id || root.IssueId != "" {
		t.Fatal("invalid anchored response")
	}
	regular := decode[api.IssueComment](t, s.request(viewer, page, "general", api.CreateCommentInput{Body: richtext.Plain("General")}), 201)
	reply := api.CreateCommentInput{ParentId: &root.Id, Body: richtext.Plain("Reply")}
	expect(t, s.request(viewer, issuePath(i)+"/comments", "mismatched", reply), 404)
	answer := decode[api.IssueComment](t, s.request(a, page, "reply", reply), 201)
	if answer.ParentId == nil || *answer.ParentId != root.Id || answer.DocId == nil || *answer.DocId != d.Id || answer.Anchor != nil {
		t.Fatal("reply did not inherit document target")
	}
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(recipient_id=$2) FROM notifications WHERE comment_id=$1`, root.Id, a.id)
	get := func(path string) api.CommentPage {
		t.Helper()
		return decode[api.CommentPage](t, s.request(viewer, path, "", nil), 200)
	}
	if got := get(page + "?kind=page"); got.Total != 1 || got.Items[0].Id != regular.Id || got.Items[0].Anchor != nil {
		t.Fatal("incorrect page filter")
	}
	if got := get(page + "?kind=inline&around=" + answer.Id); got.Total != 1 || got.Items[0].Anchor == nil || got.Items[0].Id != root.Id {
		t.Fatal("incorrect inline filter")
	}
	if got := get(page + "?around=" + answer.Id + "&limit=1"); got.Page != 2 || got.Items[0].Id != root.Id {
		t.Fatal("incorrect enclosing page")
	}
	replies := "/comments/" + root.Id + "/replies"
	if got := get(replies + "?around=" + answer.Id); got.Total != 1 || got.Items[0].Id != answer.Id {
		t.Fatal("incorrect reply deep link")
	}
	expect(t, s.request(viewer, page+"?kind=page&around="+answer.Id, "", nil), 404)
	expect(t, s.request(hidden, page, "", nil), 404)
	expect(t, s.request(hidden, replies, "", nil), 404)
	s.assertWorkflow(t, `SELECT version=1 AND updated_at=$2 AND updated_by=$3 FROM docs WHERE id=$1`, d.Id, d.UpdatedAt, a.id)
	set := func(actor account, i api.Issue, key string, linked bool) response {
		return s.send(actor, "PUT", issuePath(i)+"/docs", key, api.LinkDocInput{DocId: d.Id, Linked: linked})
	}
	check := func(manual, embedded bool) {
		t.Helper()
		links := decode[api.IssueLinks](t, s.request(viewer, issuePath(i)+"/links", "", nil), 200)
		if !manual && !embedded {
			if links.DocCount != 0 || len(links.Docs) != 0 {
				t.Fatal("orphan document link")
			}
			return
		}
		if links.DocCount != 1 || links.PageCount != 1 || len(links.Docs) != 1 || links.Docs[0] != (api.DocLink{Id: d.Id, Title: d.Title, Manual: manual, Embedded: embedded}) {
			t.Fatalf("bad document links: %+v", links)
		}
	}
	check(false, true)
	expect(t, set(viewer, i, "viewer", true), 403)
	expect(t, set(a, outside, "cross", true), 404)
	linked := set(a, i, "link", true)
	expect(t, linked, 200)
	check(true, true)
	expect(t, set(a, i, "unlink", false), 200)
	if linked != set(a, i, "link", true) {
		t.Fatal("lost manual link receipt")
	}
	check(false, true)
	expect(t, set(a, i, "link-again", true), 200)
	expect(t, s.send(a, "PUT", path, "save", api.SaveDocInput{ExpectedVersion: 1, Title: d.Title, Body: richtext.Plain("No chip")}), 200)
	check(true, false)
	expect(t, s.send(a, "DELETE", path, "remove", api.ExpectedVersion{ExpectedVersion: 2}), 200)
	check(false, false)
	expect(t, set(a, i, "link", true), 404)
	expect(t, inline(), 404)
	expect(t, s.request(a, page, "reply", reply), 404)
	expect(t, s.request(viewer, replies, "", nil), 404)
}

func TestChangeLinkRelationship(t *testing.T) {
	s := setup(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	b := s.project(t, "RL", a, api.Workspace)
	left, right, third := s.card(t, b, "Left", 0), s.card(t, b, "Right", 0), s.card(t, b, "Third", 0)
	add := func(kind string) api.IssueLink {
		t.Helper()
		in := api.LinkIssueInput{Kind: kind, TargetId: right.Id}
		return decode[api.IssueLink](t, s.request(a, issuePath(left)+"/links", "add-"+kind, in), 201)
	}
	link := add("relates")
	edit := func(actor account, from api.Issue, expected, kind, key string) response {
		return s.send(actor, "PATCH", "/issue-links/"+link.Id, key, api.EditLinkInput{IssueId: from.Id, Expected: expected, Kind: kind})
	}
	kindFrom := func(i api.Issue) string {
		t.Helper()
		for _, item := range decode[api.IssueLinks](t, s.request(viewer, issuePath(i)+"/links", "", nil), 200).Issues {
			if item.Id == link.Id {
				return item.Kind
			}
		}
		return ""
	}
	expect(t, edit(viewer, left, "relates", "blocks", "denied"), 403)
	expect(t, edit(a, third, "relates", "blocks", "stranger"), 404)
	expect(t, edit(a, left, "relates", "unsupported", "unsupported"), 400)
	expect(t, edit(a, left, "causes", "blocks", "stale"), 409)
	// Every direction, from both ends, keeps the same link.
	kinds := []string{"relates", "blocked_by", "blocks", "duplicated_by", "causes", "caused_by", "duplicates", "relates"}
	inverse := map[string]string{"relates": "relates", "blocks": "blocked_by", "blocked_by": "blocks", "duplicates": "duplicated_by",
		"duplicated_by": "duplicates", "causes": "caused_by", "caused_by": "causes"}
	for i := 1; i < len(kinds); i++ {
		saved := edit(a, left, kinds[i-1], kinds[i], "edit-"+kinds[i-1])
		got := decode[api.IssueLink](t, saved, 200)
		if got.Id != link.Id || got.Kind != kinds[i] || got.Issue.Id != right.Id || saved != edit(a, left, kinds[i-1], kinds[i], "edit-"+kinds[i-1]) {
			t.Fatalf("changed link = %+v", got)
		}
		if kindFrom(left) != kinds[i] || kindFrom(right) != inverse[kinds[i]] {
			t.Fatalf("%s reads as %s and %s", kinds[i], kindFrom(left), kindFrom(right))
		}
	}
	if got := decode[api.IssueLink](t, edit(a, right, "relates", "blocks", "other-end"), 200); got.Kind != "blocks" || kindFrom(left) != "blocked_by" {
		t.Fatal("the change was not read from the given issue")
	}
	add("causes")
	expect(t, edit(a, left, "blocked_by", "causes", "taken"), 409)
	if kindFrom(left) != "blocked_by" {
		t.Fatal("a refused change altered the link")
	}
	expect(t, s.send(a, "DELETE", "/issue-links/"+link.Id, "remove", fields{}), 200)
	expect(t, edit(a, left, "blocked_by", "blocks", "removed"), 404)
}
