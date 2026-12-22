package issues_test

import (
	"encoding/json"
	"fmt"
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
	s := csvSite(t)
	b := s.project(t, "LH", s.admin, api.Private)
	description := strings.Repeat("a\n", 10000)
	document, err := json.Marshal(richtext.Plain(description))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,number,title,description,body,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Heavy card '||n,$2,$3::jsonb,c.id,p.lead_id,n*65536
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
		CROSS JOIN generate_series(1,200) AS n WHERE p.id=$1`, b.Project.Id, description, document)
	s.exec(t, "UPDATE projects SET next_issue_no=201 WHERE id=$1", b.Project.Id)
	t.Logf("200 maximum multiline descriptions, population: %s", time.Since(start))
	var ids []string
	if err := s.db.QueryRow(t.Context(), "SELECT array_agg(id::text ORDER BY number) FROM issues WHERE project_id=$1", b.Project.Id).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	storage := func() int64 {
		t.Helper()
		var size int64
		err := s.db.QueryRow(t.Context(), `SELECT sum(pg_total_relation_size(oid)) FROM pg_class
			WHERE relnamespace=current_schema()::regnamespace AND relname IN ('issue_history','issue_documents')`).Scan(&size)
		if err != nil {
			t.Fatal(err)
		}
		return size
	}
	initial := storage()
	before, after := "medium", "high"
	for round := 1; round <= 3; round++ {
		items := make([]fields, len(ids))
		for i, id := range ids {
			items[i] = fields{"id": id, "edit": edit(patch("priority", before, after))}
		}
		key := fmt.Sprintf("full-documents-%d", round)
		request := func() response {
			return s.request(s.admin, "/projects/LH/issues/bulk", key, fields{"action": "edit", "items": items})
		}
		start = time.Now()
		r := request()
		elapsed := time.Since(start)
		if decode[api.BatchResult](t, r, 200).AffectedCount != 200 {
			t.Fatal("bulk edit incomplete")
		}
		start = time.Now()
		if request() != r {
			t.Fatal("receipt replay diverged")
		}
		t.Logf("200 maximum multiline descriptions, priority edit %d: %s, replay: %s", round, elapsed, time.Since(start))
		before, after = after, before
	}
	t.Logf("history storage including indexes, initial bytes %d, growth for 600 edits %d", initial, storage()-initial)
	var intact bool
	err = s.db.QueryRow(t.Context(), `SELECT p.revision=4 AND count(*)=600 AND count(DISTINCT h.issue_id)=200
		AND count(*) FILTER (WHERE h.before_state->>'priority'='medium' AND h.after_state->>'priority'='high')=400
		AND count(*) FILTER (WHERE h.before_state->>'priority'='high' AND h.after_state->>'priority'='medium')=200
		AND bool_and((h.before_state->'body'=i.body AND h.after_state->'body'=i.body
		 AND h.before_state->>'description'=$2 AND h.after_state->>'description'=$2
		 AND i.priority='high' AND i.description=$2) IS TRUE)
		FROM projects p JOIN issue_history_full h ON h.project_id=p.id
		JOIN issues i ON i.project_id=p.id AND i.id=h.issue_id WHERE p.id=$1 GROUP BY p.id`, b.Project.Id, description).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("history or revision mismatch: %v", err)
	}

	// Include actual body writes and import costs, not only scalar edits.
	update := api.SaveBodyInput{Body: richtext.Plain(strings.Repeat("b\n", 10000)), ExpectedBodyVersion: 1}
	start = time.Now()
	expect(t, s.send(s.admin, "PUT", "/issues/"+ids[0]+"/body", "replace-large", update), 200)
	t.Logf("maximum multiline document replacement: %s", time.Since(start))

	var csv strings.Builder
	csv.WriteString("Issue key,Summary,Description\n")
	for n := 201; n <= 400; n++ {
		fmt.Fprintf(&csv, "LH-%d,Imported item %d,%s\n", n, n, strings.Repeat("abcd", 250))
	}
	input := s.csvConfirm(t, "LH", csvFile(csv.String()))
	start = time.Now()
	result := decode[api.CsvApplied](t, s.request(s.admin, "/projects/LH/csv/apply", "load-import", input), 200)
	if result.Counts.Issues != 200 {
		t.Fatal("large import incomplete")
	}
	t.Logf("200-row CSV apply with 1,000-character descriptions: %s", time.Since(start))
}
