package issues_test

import (
	"fmt"
	"testing"
	"time"

	"still/internal/api"
)

// Drive ordinary HTTP writes through the issue and lifecycle handlers. The
// dated daily buckets are tested via the report calculator; here the same
// Sprint 24 changes must first produce the right immutable inputs.
func TestSprint24CaptureAndDiscovery(t *testing.T) {
	s := setup(t)
	b := s.project(t, "GA", s.admin, api.Workspace)
	const root = "/projects/GA"
	opts := func() api.IssueOptions {
		t.Helper()
		return decode[api.IssueOptions](t, s.request(s.admin, root+"/issue-options", "", nil), 200)
	}
	list := func(query string) api.IssueView {
		t.Helper()
		return decode[api.IssueView](t, s.request(s.admin, root+"/issue-view?"+query, "", nil), 200)
	}
	if got := opts().Sprints; got == nil || len(got) != 0 {
		t.Fatalf("expected an empty directory: %v", got)
	}
	now := time.Now().UTC()
	input := fields{"name": "Sprint 24", "goal": "Reconcile totals", "timezone": "UTC", "nonWorkingDays": []int{6, 7}, "startDate": now.Format(time.DateOnly), "endDate": now.AddDate(0, 0, 11).Format(time.DateOnly)}
	sp := decode[api.Sprint](t, s.request(s.admin, root+"/sprints", "plan-sprint", input), 201)
	if sp.State != api.SprintPlanned || sp.Tracking != api.SprintTracked {
		t.Fatal("expected a planned tracked sprint")
	}
	epic := s.child(t, b, api.Epic, nil, "Roadmap")
	var tasks []api.Issue
	add := func(points int) {
		t.Helper()
		n := len(tasks) + 1
		key := fmt.Sprintf("task-%d", n)
		data := fields{"title": key, "columnId": b.Columns[0].Id, "type": "story", "sprintId": sp.Id, "points": points, "parentId": epic.Id}
		resp := s.request(s.admin, root+"/issues", key, data)
		task := decode[api.Issue](t, resp, 201)
		if task.SprintId == nil || *task.SprintId != sp.Id || resp != s.request(s.admin, root+"/issues", key, data) {
			t.Fatal("membership lost on creation or retry")
		}
		tasks = append(tasks, task)
	}
	for _, points := range []int{5, 1, 5, 5, 4, 4, 4, 4, 4} {
		add(points)
	}
	sub := s.child(t, b, api.Subtask, &tasks[0], "Inherited")
	assertMembership := func(issue api.Issue, want string) {
		t.Helper()
		got := s.detail(t, issue)
		if want == "" && got.SprintId != nil || want != "" && (got.SprintId == nil || *got.SprintId != want) {
			t.Fatalf("unexpected membership of %s", issue.Key)
		}
	}
	assertMembership(epic, "")
	assertMembership(sub, sp.Id)
	if got := list("sprint=" + sp.Id); got.Total != 10 || got.Points != 36 || len(got.Rows) != 11 || got.Rows[0].Matches {
		t.Fatalf("membership filter failed to retain epic context, matches=%d rows=%d points=%d", got.Total, len(got.Rows), got.Points)
	}
	if got := list("sprint=active"); got.Total != 0 {
		t.Fatal("planned work counted as active")
	}
	if got := list("sprint=none"); got.Total != 0 {
		t.Fatal("epics must not match backlog")
	}
	expect(t, s.request(s.admin, root+"/issue-view?sprint=nonsense", "", nil), 400)
	input["expectedVersion"], input["expectedProjectRevision"] = sp.Version, opts().Project.Revision
	active := decode[api.Sprint](t, s.request(s.admin, "/sprints/"+sp.Id+"/start", "activate", input), 200)
	if active.State != api.SprintActive || list("sprint=active").Total != 10 {
		t.Fatal("active sprint or query missing")
	}
	check := func(seq int, remainingPoints, remainingIssues int) {
		t.Helper()
		var scope, points int
		err := s.db.QueryRow(t.Context(), `WITH latest AS (
    SELECT issue_id,after_state state FROM (
      SELECT DISTINCT ON(issue_id) issue_id,after_state FROM sprint_events
      WHERE sprint_id=$1 AND seq<=$2 ORDER BY issue_id,seq DESC
    ) events
    UNION ALL
    SELECT issue_id,state FROM sprint_baseline b WHERE sprint_id=$1 AND NOT EXISTS (
      SELECT FROM sprint_events e WHERE e.sprint_id=b.sprint_id AND e.issue_id=b.issue_id AND e.seq<=$2)
  ) SELECT count(*),coalesce(sum((state->>'points')::int),0) FROM latest WHERE (state->>'done')::boolean=false`, sp.Id, seq).Scan(&scope, &points)
		if err != nil || scope != remainingIssues || points != remainingPoints {
			t.Fatalf("sequence %d remaining: %d/%d want %d/%d: %v", seq, points, scope, remainingPoints, remainingIssues, err)
		}
		s.assertWorkflow(t, `SELECT (SELECT count(*) FROM sprint_events WHERE sprint_id=$1)=$2
     AND (SELECT event_seq FROM sprints WHERE id=$1)=$2
     AND (SELECT count(*) FROM sprint_baseline WHERE sprint_id=$1)=9`, sp.Id, seq)
	}
	check(0, 36, 9)
	first := tasks[0]
	expect(t, s.send(s.admin, "PATCH", issuePath(first), "descope", edit(patch("sprintId", sp.Id, nil))), 200)
	check(1, 31, 8)
	assertMembership(sub, "")
	if list("sprint=none").Total != 2 || list("sprint=active").Total != 8 || list("sprint=active&sprint=none").Total != 10 {
		t.Fatal("inherited membership not updated")
	}
	add(3)
	check(2, 34, 9)
	done := func(i int) {
		issue := tasks[i]
		expect(t, s.request(s.admin, movePath(issue), "finish-"+issue.Id, rankedMove(issue, b, 3, nil)), 200)
	}
	done(1)
	check(3, 33, 8)
	done(2)
	check(4, 28, 7)
	add(1)
	check(5, 29, 8)
	add(2)
	check(6, 31, 9)
	visible := list("sprint=active")
	if visible.Total != 11 || visible.Points != 37 || visible.Done != 2 {
		t.Fatal("live project and recorded scope diverged")
	}
	closeInput := fields{"expectedVersion": active.Version, "expectedProjectRevision": opts().Project.Revision, "carryToSprintId": nil}
	closePath := "/sprints/" + sp.Id + "/complete"
	output := s.request(s.admin, closePath, "complete", closeInput)
	closed := decode[api.Sprint](t, output, 200)
	if closed.State != api.SprintCompleted || output != s.request(s.admin, closePath, "complete", closeInput) {
		t.Fatal("failed to freeze or replay completion")
	}
	assertMembership(tasks[1], sp.Id)
	assertMembership(tasks[8], "")
	reopened := s.detail(t, tasks[1])
	expect(t, s.request(s.admin, movePath(reopened), "reopen", rankedMove(reopened, b, 0, nil)), 200)
	assertMembership(tasks[1], "")
	if list("sprint=active").Total != 0 || list("sprint="+sp.Id).Total != 1 {
		t.Fatal("wrong live distribution after close")
	}
	check(6, 31, 9)
}
