package issues_test

import (
	"testing"

	"still/internal/api"
)

func TestIssueAllocatorPreservesBrowserSafeNumbers(t *testing.T) {
	s := setup(t)
	b := s.project(t, "IN", s.admin, api.Private)
	const maxNumber int64 = 1<<53 - 1
	s.exec(t, "UPDATE projects SET next_issue_no=$1 WHERE id=$2", maxNumber, b.Project.Id)
	last := s.card(t, b, "Last addressable card", 0)
	if last.Number != maxNumber || last.Key != "IN-9007199254740991" {
		t.Fatal("unexpected last key")
	}
	expect(t, s.request(s.admin, "/projects/IN/issues/9007199254740991", "", nil), 200)
	for _, r := range []response{
		s.request(s.admin, "/projects/IN/issues", "new-at-limit", api.CreateIssueInput{Title: "Too high", ColumnId: b.Columns[0].Id}),
		s.request(s.admin, "/issues/"+last.Id+"/duplicate", "duplicate-at-limit", struct{}{}),
	} {
		problem := decode[api.APIError](t, r, 409)
		if problem.Code != "issue_number_limit" {
			t.Fatalf("unexpected allocator response %s", problem.Code)
		}
	}
	s.assertWorkflow(t, `SELECT next_issue_no=$1 AND revision=2 AND (SELECT count(*) FROM issues)=1 AND (SELECT count(*) FROM issue_history)=1 AND
 NOT EXISTS(SELECT FROM idempotency_keys WHERE key IN ('new-at-limit','duplicate-at-limit')) FROM projects WHERE id=$2`, maxNumber+1, b.Project.Id)
}
