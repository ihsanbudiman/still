package issues_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"still/internal/api"
	"still/internal/richtext"
)

// The edit itself is small. Its before and after snapshots would together
// exceed the PostgreSQL JSONB array limit if sent in one statement.
func TestLargeDocumentHistory(t *testing.T) {
	if os.Getenv("STILL_RUN_LOAD_TESTS") != "1" {
		t.Skip("run make test-scale to exercise the maximum document workload")
	}
	s := setup(t)
	b := s.project(t, "LH", s.admin, api.Private)
	description := strings.Repeat("a\n", 10000)
	document, err := json.Marshal(richtext.Plain(description))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,description,body,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Heavy card '||n,$2,$3::jsonb,c.id,p.lead_id,n*65536
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
		CROSS JOIN generate_series(1,200) AS n WHERE p.id=$1`, b.Project.Id, description, document)
	s.exec(t, "UPDATE projects SET next_issue_no=201 WHERE id=$1", b.Project.Id)
	var ids []string
	if err := s.db.QueryRow(t.Context(), "SELECT array_agg(id::text ORDER BY number) FROM issues WHERE project_id=$1", b.Project.Id).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	items := make([]fields, len(ids))
	for i, id := range ids {
		items[i] = fields{"id": id, "edit": edit(patch("priority", "medium", "high"))}
	}
	request := func() response {
		return s.request(s.admin, "/projects/LH/issues/bulk", "full-documents", fields{"action": "edit", "items": items})
	}
	start := time.Now()
	r := request()
	if decode[api.BatchResult](t, r, 200).AffectedCount != 200 || request() != r {
		t.Fatal("bulk edit or replay diverged")
	}
	t.Logf("200 maximum multiline descriptions, priority edit and retry: %s", time.Since(start))
	var intact bool
	err = s.db.QueryRow(t.Context(), `SELECT p.revision=2 AND count(*)=200 AND count(DISTINCT h.issue_id)=200
		AND bool_and((h.before_state->>'priority'='medium' AND h.after_state->>'priority'='high'
		 AND h.before_state->'body'=i.body AND h.after_state->'body'=i.body
		 AND i.priority='high' AND i.description=$2) IS TRUE)
		FROM projects p JOIN issue_history h ON h.project_id=p.id
		JOIN issues i ON i.project_id=p.id AND i.id=h.issue_id WHERE p.id=$1 GROUP BY p.id`, b.Project.Id, description).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("history or revision mismatch: %v", err)
	}
}
