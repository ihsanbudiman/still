package issues_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"still/internal/api"
	"testing"
	"time"
)

// Opt in to avoid making shared CI depend on the host's resource limits.
func TestLargeIssueView(t *testing.T) {
	if os.Getenv("STILL_RUN_LOAD_TESTS") != "1" {
		t.Skip("run with STILL_RUN_LOAD_TESTS=1 against the disposable test database")
	}
	s := setup(t)
	b := s.project(t, "LP", s.admin, api.Private)
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,assignee_id,reporter_id,rank,points)
 SELECT p.workspace_id,p.id,g,'Project sample '||g,
 CASE WHEN g=1 THEN 'epic' WHEN g%3=0 THEN 'bug' WHEN g%3=1 THEN 'story' ELSE 'task' END,
 c.id,p.lead_id,p.lead_id,g*65536,g%10
 FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
 CROSS JOIN generate_series(1,10000) AS g WHERE p.id=$1`, b.Project.Id)
	s.exec(t, "UPDATE projects SET next_issue_no=10001 WHERE id=$1", b.Project.Id)
	s.exec(t, "UPDATE issues SET parent_id=(SELECT id FROM issues WHERE project_id=$1 AND number=1) WHERE project_id=$1 AND number BETWEEN 2 AND 301", b.Project.Id)
	s.exec(t, "ANALYZE issues")
	first := decode[api.IssueView](t, s.request(s.admin, "/projects/LP/issue-view?limit=1", "", nil), 200)
	if first.Total != 10000 || first.PageCount != 9700 || len(first.Rows) != 301 {
		t.Fatal("large root split or aggregates wrong")
	}
	measure := func(label string, status int, fn func(int) response) {
		t.Helper()
		const n = 30
		samples := make([]time.Duration, 0, n)
		size := 0
		for j := -2; j < n; j++ {
			start := time.Now()
			result := fn(j)
			elapsed := time.Since(start)
			expect(t, result, status)
			if j >= 0 {
				samples = append(samples, elapsed)
			}
			size = len(result.body)
		}
		slices.Sort(samples)
		t.Logf("%s n=%d p50=%s p95=%s last-response-bytes=%d", label, n, samples[14].Round(time.Microsecond), samples[28].Round(time.Microsecond), size)
	}
	for _, item := range []struct{ label, path string }{
		{"tree page 2", "/projects/LP/issue-view?limit=50&page=2"},
		{"large epic page", "/projects/LP/issue-view?limit=1"},
		{"filter and group", "/projects/LP/issue-view?q=sample&type=bug&status=open&group=assignee&limit=50"},
		{"issue detail", "/projects/LP/issues/9852"},
		{"workspace search", "/search?q=sample&limit=20"},
		{"full Board", boardPath(b.Project)},
	} {
		measure(item.label, 200, func(int) response { return s.request(s.admin, item.path, "", nil) })
	}
	measure("create", 201, func(j int) response {
		return s.request(s.admin, "/projects/LP/issues", fmt.Sprintf("load-%d", j), api.CreateIssueInput{Title: "Small write", ColumnId: b.Columns[0].Id})
	})
	items := make([]api.BulkItem, 200)
	for j := range items {
		items[j].Id = first.Rows[j+1].Issue.Id
	}
	measure("200-item bulk edit", 200, func(j int) response {
		before, after := json.RawMessage(`"medium"`), json.RawMessage(`"high"`)
		if j%2 != 0 {
			before, after = after, before
		}
		changes := []api.FieldChange{{Field: api.FieldPriority, Expected: before, Value: after}}
		for i := range items {
			items[i].Edit = &api.EditIssueInput{Changes: &changes}
		}
		return s.request(s.admin, "/projects/LP/issues/bulk", fmt.Sprintf("bulk-%d", j), api.BulkInput{Action: api.BulkEdit, Items: items})
	})
}
