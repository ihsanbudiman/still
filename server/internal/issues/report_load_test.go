package issues_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/cache"
)

// One authenticated reader, warm PostgreSQL, no HTTP transport. Keep the
// latency gate out of normal CI and the fixture writes outside the samples.
func TestLargeBurndown(t *testing.T) {
	if os.Getenv("STILL_RUN_LOAD_TESTS") != "1" {
		t.Skip("run make test-scale against the disposable test database")
	}
	s := setup(t)
	b := s.project(t, "LB", s.admin, api.Private)
	sprintID := seedReportLoad(t, s, b)
	revision := s.commandRevision(t, b)
	t.Log("issues=10000 baseline=9000 events=10000 (1000 adds, 4000 estimates + completions, 1000 reopens) days=14 UTC readers=1")

	// Trace only the serial read workload, using the same isolated schema.
	var trace reportLoadTrace
	cfg := s.db.Config()
	cfg.ConnConfig.Tracer = &trace
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reader := &site{db: pool, admin: s.admin}
	plain := optionsSite(reader, nil)
	store := &configStore{}
	warm := optionsSite(reader, store)
	down := cache.New(t.TempDir() + "/missing.sock")
	defer down.Close()
	fallback := optionsSite(reader, down)

	const warmups, samples = 2, 30
	for _, unit := range []api.BurndownUnit{api.BurnPoints, api.BurnIssues} {
		path := "/sprints/" + sprintID + "/burndown?unit=" + string(unit)
		want := plain.request(s.admin, path, "", nil)
		checkLoadReport(t, decode[api.BurndownReport](t, want, 200), b.Project.Id, sprintID, revision, unit)
		measure := func(label string, client *site) {
			t.Helper()
			var times [samples]time.Duration
			for i := -warmups; i < samples; i++ {
				if i == 0 {
					trace = reportLoadTrace{}
				}
				start := time.Now()
				got := client.request(s.admin, path, "", nil)
				elapsed := time.Since(start)
				expect(t, got, 200)
				if got != want {
					t.Fatalf("%s %s sample %d differs from authoritative report", unit, label, i)
				}
				if i >= 0 {
					times[i] = elapsed
				}
			}
			slices.Sort(times[:])
			p50, p95 := times[(samples*50-1)/100], times[(samples*95-1)/100]
			t.Logf("unit=%s cache=%s warmups=%d n=%d p50=%s p95=%s response-bytes=%d mean-baseline-stream=%s mean-event-stream=%s",
				unit, label, warmups, samples, p50.Round(time.Microsecond), p95.Round(time.Microsecond), len(want.body),
				(trace.baseline / samples).Round(time.Microsecond), (trace.events / samples).Round(time.Microsecond))
			if client == plain && p95 >= 300*time.Millisecond {
				t.Errorf("%s uncached p95 %s, want <300ms", unit, p95)
			}
		}
		measure("off", plain)
		measure("warm-json-store", warm)
		measure("unavailable", fallback)
	}
	const requests = 2 * (samples + warmups)
	if store.gets != requests || store.sets != 2 {
		t.Fatalf("expected one fill per unit then warm hits, gets=%d sets=%d", store.gets, store.sets)
	}
	m := down.Metrics()
	t.Logf("unavailable cache failures=%d bypassed=%d", m.Failures, m.Bypassed)
	if !m.Open || m.Failures == 0 || m.Bypassed == 0 || m.Failures+m.Bypassed != 2*requests {
		t.Fatalf("expected failed probes and breaker fallback on GET and SET: %+v", m)
	}
}

func seedReportLoad(t *testing.T, s *site, b api.Board) string {
	t.Helper()
	plan := s.commandSprint(t, b, "Release")
	s.exec(t, `INSERT INTO issues(workspace_id,project_id,sprint_id,number,title,type,column_id,reporter_id,rank,points)
		SELECT p.workspace_id,p.id,CASE WHEN n<=9000 THEN $2::uuid END,n,'Card '||n,
		CASE n%3 WHEN 0 THEN 'story' WHEN 1 THEN 'task' ELSE 'bug' END,c.id,p.lead_id,n*65536,3
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
		CROSS JOIN generate_series(1,10000) n WHERE p.id=$1`, b.Project.Id, plan.Id)
	s.exec(t, "UPDATE projects SET next_issue_no=10001 WHERE id=$1", b.Project.Id)
	s.exec(t, "ANALYZE issues")
	var ids []string
	if err := s.db.QueryRow(t.Context(), "SELECT array_agg(id::text ORDER BY number) FROM issues WHERE project_id=$1", b.Project.Id).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 10000 {
		t.Fatalf("seeded %d issues", len(ids))
	}

	// Let M4 capture the actual baseline, compound transitions and carry-over.
	active := s.commandStart(t, b, plan)
	bulk := func(label string, cards []string, changes ...fields) {
		t.Helper()
		for group := range slices.Chunk(cards, 200) {
			items := make([]fields, len(group))
			for i, id := range group {
				items[i] = fields{"id": id, "edit": edit(changes...)}
			}
			r := s.request(s.admin, "/projects/LB/issues/bulk", label+group[0], fields{"action": "edit", "items": items})
			if decode[api.BatchResult](t, r, 200).AffectedCount != len(group) {
				t.Fatalf("incomplete %s batch", label)
			}
		}
	}
	bulk("add", ids[9000:], patch("sprintId", nil, active.Id))
	bulk("finish", ids[:4000], patch("points", 3, 5), patch("columnId", b.Columns[0].Id, b.Columns[3].Id))
	bulk("reopen", ids[:1000], patch("columnId", b.Columns[3].Id, b.Columns[0].Id))
	expect(t, s.request(s.admin, "/sprints/"+active.Id+"/complete", "close", api.SprintComplete{
		ExpectedVersion: active.Version, ExpectedProjectRevision: s.commandRevision(t, b),
	}), 200)

	// Map the captured report to commandStart's fixed fortnight. Keep whole
	// batches together: add on day 2, finish 400/day on days 3–12, reopen on 13.
	s.exec(t, `UPDATE sprints SET started_at='2020-01-01T09:00Z',baseline_at='2020-01-01T09:00Z',
		completed_at='2020-01-14T17:00Z' WHERE id=$1`, active.Id)
	s.exec(t, `UPDATE sprint_baseline SET occurred_at='2020-01-01T09:00Z' WHERE sprint_id=$1`, active.Id)
	s.exec(t, `UPDATE sprint_events SET occurred_at=CASE
		WHEN seq<=1000 THEN timestamptz '2020-01-02T09:00Z'+((seq-1)/200)*interval '1 hour'
		WHEN seq<=9000 THEN timestamptz '2020-01-03T09:00Z'+((seq-1001)/400)*interval '12 hours'
		ELSE timestamptz '2020-01-13T09:00Z'+((seq-9001)/200)*interval '1 hour' END WHERE sprint_id=$1`, active.Id)
	s.exec(t, "ANALYZE issues, sprint_baseline, sprint_events")
	return active.Id
}

func checkLoadReport(t *testing.T, r api.BurndownReport, project, sprint string, revision int64, unit api.BurndownUnit) {
	t.Helper()
	want := api.BurndownTotals{StartingScope: 9000, InitialRemaining: 9000, ScopeChange: 1000, Completed: 3000, Remaining: 7000}
	original, reopened := int64(1), int64(1)
	if unit == api.BurnPoints {
		want = api.BurndownTotals{StartingScope: 27000, InitialRemaining: 27000, ScopeChange: 11000, Completed: 15000, Remaining: 23000}
		original, reopened = 3, 5
	}
	if r.ProjectId != project || r.Sprint.Id != sprint || r.Revision != revision || r.Unit != unit || r.State != api.BurnReady ||
		r.Sprint.State != api.SprintCompleted || r.AsOf != "2020-01-14" || r.Totals != want || len(r.Days) != 14 ||
		r.EventCount != 10000 || len(r.Events) != 100 || r.NextBefore == nil || *r.NextBefore != 9901 {
		t.Fatalf("wrong %s report: state=%s totals=%+v days=%d events=%d page=%d", unit, r.State, r.Totals, len(r.Days), r.EventCount, len(r.Events))
	}
	for i, day := range r.Days {
		remaining := want.InitialRemaining
		if i >= 1 {
			remaining = (10000 - 400*int64(min(i-1, 10))) * original
		}
		if i >= 12 {
			remaining += 1000 * reopened
		}
		if day.Date != fmt.Sprintf("2020-01-%02d", i+1) || day.Remaining == nil || *day.Remaining != remaining {
			t.Fatalf("%s day %d: want %d remaining", unit, i+1, remaining)
		}
	}
	for i, e := range r.Events {
		if e.Seq != 10000-int64(i) || e.Action != api.BurnReopen || e.Source != "bulk.edit" || !e.Available ||
			e.Key != fmt.Sprintf("LB-%d", 1000-i) || e.Title != fmt.Sprintf("Card %d", 1000-i) || e.Date != "2020-01-13" ||
			e.RemainingDelta != reopened || e.Remaining != want.Remaining-int64(i)*reopened {
			t.Fatalf("wrong %s change at index %d: %+v", unit, i, e)
		}
	}
}

// pgx ends a query when its rows close. These spans include PostgreSQL,
// transfer, scanning and the Go fold, not just server-side execution time.
type reportLoadTrace struct {
	start            time.Time
	sql              string
	baseline, events time.Duration
}

func (tr *reportLoadTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	tr.start, tr.sql = time.Now(), data.SQL
	return ctx
}

func (tr *reportLoadTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	switch {
	case strings.Contains(tr.sql, "FROM sprint_baseline"):
		tr.baseline += time.Since(tr.start)
	case strings.Contains(tr.sql, "FROM sprint_events"):
		tr.events += time.Since(tr.start)
	}
}
