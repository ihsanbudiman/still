package issues_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"still/internal/api"
)

func TestIssueViewPagesWholeTreesAndCountsOnlyMatches(t *testing.T) {
	s := setup(t)
	b := s.project(t, "TR", s.admin, api.Workspace)
	for j, title := range []string{"Adventure", "Explore", "telescope", "Sibling", "Another", "Nothing"} {
		col := 0
		if j == 2 || j == 4 {
			col = 3
		}
		s.card(t, b, title, col)
	}
	id := b.Project.Id
	s.exec(t, `UPDATE issues i SET
 type=CASE number WHEN 1 THEN 'epic' WHEN 2 THEN 'story' WHEN 3 THEN 'subtask' WHEN 4 THEN 'bug' ELSE 'task' END,
 parent_id=(SELECT a.id FROM issues a WHERE a.project_id=i.project_id AND a.number=CASE i.number WHEN 2 THEN 1 WHEN 3 THEN 2 WHEN 4 THEN 1 END),
 flagged=number=3,points=number::int,assignee_id=reporter_id,
 body_version=CASE number WHEN 3 THEN body_version+1 ELSE body_version END,
 body=CASE number WHEN 3 THEN '{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"April blueprints"}]}]}'::jsonb ELSE body END,
 description=CASE number WHEN 3 THEN 'April blueprints' ELSE '' END WHERE project_id=$1`, id)
	s.exec(t, `WITH label AS(INSERT INTO labels(workspace_id,project_id,name,created_by)
 SELECT workspace_id,id,'Optical',lead_id FROM projects WHERE id=$1 RETURNING id)
 INSERT INTO issue_labels SELECT i.project_id,i.id,l.id FROM issues i,label l WHERE i.project_id=$1 AND i.number=3`, id)
	const path = "/projects/TR/issue-view?"
	view := func(query string) api.IssueView {
		t.Helper()
		return decode[api.IssueView](t, s.request(s.admin, path+query, "", nil), 200)
	}
	check := func(got api.IssueView, numbers, depths []int) {
		t.Helper()
		if len(got.Rows) != len(numbers) {
			t.Fatalf("got %d rows, expected %v", len(got.Rows), numbers)
		}
		for j, row := range got.Rows {
			if row.Issue.Number != int64(numbers[j]) || row.Depth != depths[j] || row.Issue.Body != nil || row.Issue.Children != nil {
				t.Fatalf("row %d got number=%d depth=%d, expected %d/%d without full body or children", j, row.Issue.Number, row.Depth, numbers[j], depths[j])
			}
		}
	}
	first := view("limit=1")
	check(first, []int{1, 2, 3, 4}, []int{0, 1, 2, 1})
	if first.Total != 6 || first.PageCount != 3 || first.Done != 2 || first.Points != 21 || first.Revision != 7 || first.ProjectTotal != 6 {
		t.Fatalf("page aggregates: total=%d pages=%d done=%d points=%d revision=%d size=%d", first.Total, first.PageCount, first.Done, first.Points, first.Revision, first.ProjectTotal)
	}
	check(view("limit=1&page=2"), []int{5}, []int{0})
	check(view("limit=1&page=3"), []int{6}, []int{0})
	check(view("limit=1&page=10"), nil, nil)
	check(view("sort=key&direction=desc"), []int{6, 5, 1, 4, 2, 3}, []int{0, 0, 0, 1, 1, 2})
	for _, query := range []string{"q=TELESC", "q=blueprints", "q=optical", "q=TR-3", "flagged=true", "type=subtask&priority=medium&assignee=me&reporter=me&status=done"} {
		got := view(query)
		check(got, []int{1, 2, 3, 4}, []int{0, 1, 2, 1})
		if got.Total != 1 || got.Points != 3 || got.Done != 1 || got.PageCount != 1 || !got.Rows[2].Matches ||
			got.Rows[0].Matches || got.Rows[1].Matches || got.Rows[3].Matches {
			t.Fatalf("invalid filtered context for %s", query)
		}
	}
	for _, query := range []string{"q=unrelated", "q=%25", "q=_", "assignee=none", "type=bug&flagged=true", "status=done&assignee=none"} {
		got := view(query)
		if len(got.Rows) != 0 || got.Rows == nil || got.ProjectTotal != 6 || got.Total != 0 {
			t.Errorf("expected no matches for %s", query)
		}
	}
	grouped := view("group=status&status=open&type=task&type=bug&sort=points&direction=desc")
	check(grouped, []int{6, 4}, []int{0, 0})
	if grouped.Total != 2 || grouped.Points != 10 {
		t.Fatal("grouped totals did not count only matching rows")
	}
	opts := decode[api.IssueOptions](t, s.request(s.admin, "/projects/TR/issue-options", "", nil), 200)
	if opts.MyWorkCount != 3 || len(opts.Labels) != 1 || len(opts.Columns) != 4 || len(opts.People) != 1 || opts.Releases == nil {
		t.Fatalf("wrong issue options: %#v", opts)
	}
	if view("label="+opts.Labels[0].Id).Total != 1 || view("label=none").Total != 5 {
		t.Fatal("wrong label filter")
	}
	for _, query := range []string{"page=0", "limit=101", "page=1&page=2", "sort=no", "direction=bad", "flagged=1", "type=unknown", "status=closed", "assignee=unknown", "group=epic", "q=%00"} {
		expect(t, s.request(s.admin, path+query, "", nil), 400)
	}
}

func TestDiscoveryScope(t *testing.T) {
	s := setup(t)
	member := s.person(t, s.admin.workspace, "member")
	outsider := s.person(t, "", "admin")
	foreign := &site{db: s.db, mux: s.mux, admin: outsider}
	hidden := s.project(t, "HD", s.admin, api.Private)
	visible := s.project(t, "VS", member, api.Private)
	cross := foreign.project(t, "VS", outsider, api.Workspace)
	private := s.card(t, hidden, "Delivery private", 0)
	foreignIssue := foreign.card(t, cross, "Delivery foreign", 0)
	one := s.card(t, visible, "Delivery available", 0)
	removed := s.card(t, visible, "Delivery archived", 0)
	s.exec(t, "UPDATE issues SET deleted_at=now() WHERE id=$1", removed.Id)
	for _, path := range []string{"/projects/HD/issue-options", "/projects/HD/issue-view", "/search?project=HD&q=delivery"} {
		expect(t, s.request(member, path, "", nil), 404)
	}
	for _, q := range []string{"project=VS&", "limit=1&", "type=bug&type=task&", ""} {
		data := decode[[]api.IssueRef](t, s.request(member, "/search?"+q+"q="+url.QueryEscape("delivery"), "", nil), 200)
		if len(data) != 1 || data[0].Id != one.Id {
			t.Fatalf("wrong results for %s", q)
		}
	}
	for _, suffix := range []string{"issue-view", "issue-options"} {
		path := fmt.Sprintf("/projects/%s/%s", visible.Project.Key, suffix)
		expect(t, s.request(account{}, path, "", nil), 401)
	}
	query := "/search?project=VS&id=" + one.Id + "&id=" + removed.Id + "&id=" + private.Id + "&id=" + foreignIssue.Id
	refs := decode[[]api.IssueRef](t, s.request(member, query, "", nil), 200)
	if len(refs) != 1 || refs[0].Id != one.Id {
		t.Fatal("draft reference escaped the selected project")
	}
	for _, bad := range []string{"id=" + one.Id, "project=VS&id=bad", "project=VS" + strings.Repeat("&id="+one.Id, 51)} {
		expect(t, s.request(member, "/search?"+bad, "", nil), 400)
	}
	if remaining := decode[[]api.IssueRef](t, s.request(member, "/search?project=VS&id="+removed.Id, "", nil), 200); len(remaining) != 0 {
		t.Fatal("unavailable references fell back to unfiltered search")
	}
	got := decode[[]api.IssueRef](t, s.request(member, "/search?q=unknown", "", nil), 200)
	if got == nil || len(got) != 0 {
		t.Fatal("expected an empty JSON array")
	}
}
