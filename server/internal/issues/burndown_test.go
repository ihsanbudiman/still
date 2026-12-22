package issues_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

func TestBurndownFrozenAcrossCarryReopenDeleteRestore(t *testing.T) {
	s := setup(t)
	b := s.project(t, "BF", s.admin, api.Workspace)
	first, next := s.commandSprint(t, b, "Current"), s.commandSprint(t, b, "Next")
	open := s.commandCard(t, b, first, "Open", 0)
	done := s.commandCard(t, b, first, "Historical title", 0)
	patchCard := func(i api.Issue, key string, changes ...fields) {
		t.Helper()
		expect(t, s.send(s.admin, "PATCH", issuePath(i), key, edit(changes...)), 200)
	}
	read := func(sprint api.Sprint, query string) api.BurndownReport {
		t.Helper()
		return decode[api.BurndownReport](t, s.request(s.admin, "/sprints/"+sprint.Id+"/burndown"+query, "", nil), 200)
	}
	patchCard(open, "base", patch("points", nil, 5))
	if r := read(first, ""); r.State != api.BurnPlanned || r.PlannedIssues != 2 || r.PlannedPoints != 5 || r.Days == nil || r.Events == nil {
		t.Fatal(r)
	}
	active := s.commandStart(t, b, first)
	patchCard(done, "zero", patch("points", nil, 0))
	patchCard(done, "compound", patch("points", 0, 8), patch("columnId", done.ColumnId, b.Columns[3].Id))
	r := read(first, "")
	want := api.BurndownTotals{StartingScope: 5, InitialRemaining: 5, ScopeChange: 8, Completed: 8, Remaining: 5}
	if r.ProjectId != b.Project.Id || r.Revision != s.commandRevision(t, b) || r.Unit != api.BurnPoints || r.State != api.BurnReady || r.Totals != want || len(r.Events) != 3 || r.EventCount != 3 {
		t.Fatal(r.Totals, r.Events)
	}
	if r.Events[0].Action != api.BurnComplete || r.Events[0].Remaining != 5 || r.Events[0].RemainingDelta != -8 || *r.Events[0].AfterColumn != "Done" || *r.Events[0].BeforeColumn != "To do" || r.Events[1].Remaining != 13 || r.Events[2].BeforePoints != nil || *r.Events[2].AfterPoints != 0 {
		t.Fatal(r.Events)
	}
	if page := read(first, "?unit=issues&beforeSeq=3&from=2020-01-01"); page.Totals.Completed != 1 || page.Totals.Remaining != 1 || page.EventCount != 3 || len(page.Events) != 2 || page.Events[0].Seq != 2 || page.Events[0].Remaining != 2 || page.Days[0].Remaining != nil || page.NextFrom == nil {
		t.Fatal(page.Totals, page.Events)
	}
	closed := decode[api.Sprint](t, s.request(s.admin, "/sprints/"+active.Id+"/complete", "finish", api.SprintComplete{ExpectedVersion: active.Version, ExpectedProjectRevision: s.commandRevision(t, b), CarryToSprintId: &next.Id}), 200)
	frozen := read(first, "")
	if frozen.Totals != want || frozen.AsOf != closed.CompletedAt.UTC().Format(time.DateOnly) || !reflect.DeepEqual(r.Events, frozen.Events) || read(next, "").PlannedPoints != 5 {
		t.Fatal("carry changed the ledger", frozen.Totals)
	}
	patchCard(done, "reopen", patch("columnId", b.Columns[3].Id, b.Columns[1].Id), patch("title", done.Title, "Live title"), patch("points", 8, 2))
	patchCard(open, "after-carry", patch("points", 5, 13))
	check := func(available bool) {
		t.Helper()
		out := read(first, "")
		if !reflect.DeepEqual(frozen.Days, out.Days) || out.Totals != want || out.EventCount != 3 || len(out.Events) != 3 {
			t.Fatal("frozen report changed", out.Totals)
		}
		for _, e := range out.Events {
			if e.Available != available || e.IssueId != done.Id || e.Key != done.Key || e.Title != done.Title || e.Type != done.Type || e.Source != "api.edit" {
				t.Fatal("historical identity", e)
			}
		}
	}
	check(true)
	deleted := decode[api.BatchResult](t, s.send(s.admin, "DELETE", issuePath(done), "delete", fields{}), 200)
	check(false)
	expect(t, s.request(s.admin, "/delete-batches/"+*deleted.BatchId+"/restore", "restore", fields{}), 200)
	check(true)
}

func TestBurndownScheduledEmptyAndUntracked(t *testing.T) {
	s := setup(t)
	b := s.project(t, "BS", s.admin, api.Workspace)
	sp := s.commandSprint(t, b, "Future")
	i := s.commandCard(t, b, sp, "Scheduled", 0)
	path := "/sprints/" + sp.Id
	read := func() api.BurndownReport {
		return decode[api.BurndownReport](t, s.request(s.admin, path+"/burndown", "", nil), 200)
	}
	in := lifecycleStart(sp, s.commandRevision(t, b))
	in["startDate"], in["endDate"], in["timezone"] = "2099-01-01", "2099-01-10", "Asia/Jakarta"
	expect(t, s.request(s.admin, path+"/start", "scheduled", in), 200)
	expect(t, s.send(s.admin, "PATCH", issuePath(i), "estimate", edit(patch("points", nil, 3))), 200)
	if r := read(); r.State != api.BurnScheduled || r.PlannedPoints != 3 || r.PlannedIssues != 1 || r.EventCount != 0 || len(r.Days) != 0 || r.Events == nil {
		t.Fatal(r)
	}
	expect(t, s.send(s.admin, "DELETE", issuePath(i), "delete", fields{}), 200)
	if r := read(); r.PlannedIssues != 0 || r.PlannedPoints != 0 {
		t.Fatal(r)
	}
	// Advance this fixture past a scheduled midnight without sleeping.
	s.exec(t, `UPDATE sprints SET start_date='2025-01-01',end_date='2025-01-10',started_at='2024-12-20T00:00Z',baseline_at='2024-12-31T17:00Z' WHERE id=$1`, sp.Id)
	s.exec(t, `UPDATE sprint_events SET occurred_at='2024-12-31T16:59:59Z' WHERE sprint_id=$1`, sp.Id)
	if r := read(); r.State != api.BurnEmpty || r.EventCount != 0 || r.Days == nil || r.Events == nil {
		t.Fatal(r)
	}
	// Adding and deleting a completed card changes scope, never open work.
	added := decode[api.Issue](t, s.request(s.admin, "/projects/BS/issues", "finished", fields{
		"title": "Already done", "columnId": b.Columns[3].Id, "sprintId": sp.Id, "points": 5,
	}), 201)
	if r := read(); r.Totals.Completed != 5 || r.Totals.Remaining != 0 || r.EventCount != 1 || r.Events[0].Action != api.BurnAdd || r.Events[0].ScopeDelta != 5 {
		t.Fatal(r.Totals, r.Events)
	}
	batch := decode[api.BatchResult](t, s.send(s.admin, "DELETE", issuePath(added), "remove-done", fields{}), 200)
	if r := read(); r.State != api.BurnReady || r.EventCount != 2 || r.Totals.Completed != 0 || r.Events[0].Action != api.BurnRemove || r.Events[0].ScopeDelta != -5 || r.Events[1].Available {
		t.Fatal(r.Totals, r.Events)
	}
	expect(t, s.request(s.admin, "/delete-batches/"+*batch.BatchId+"/restore", "restore-done", fields{}), 200)
	if r := read(); r.EventCount != 3 || r.Totals.Completed != 5 || !r.Events[1].Available || !r.Events[2].Available {
		t.Fatal(r.Totals, r.Events)
	}
	s.exec(t, `UPDATE sprints SET tracking='untracked' WHERE id=$1`, sp.Id)
	if r := read(); r.State != api.BurnUntracked || len(r.Events) != 0 || len(r.Days) != 0 {
		t.Fatal(r)
	}
}

func TestBurndownAuthorizationParametersAndCache(t *testing.T) {
	s := setup(t)
	b := s.project(t, "BP", s.admin, api.Private)
	viewer := s.person(t, s.admin.workspace, "viewer")
	hidden := s.person(t, s.admin.workspace, "admin")
	outside := s.person(t, "", "admin")
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", s.admin.workspace, b.Project.Id, viewer.id)
	sp := s.commandSprint(t, b, "Private")
	card := s.commandCard(t, b, sp, "Secret title", 0)
	s.commandStart(t, b, sp)
	path := "/sprints/" + sp.Id + "/burndown"
	store := &configStore{}
	cached := optionsSite(s, store)
	read := func(a account, query string) response { return cached.request(a, path+query, "", nil) }
	for _, q := range []string{"unit=hours", "unit=", "unit=points&unit=issues", "project=x", "beforeSeq=", "beforeSeq=0", "beforeSeq=-5", "beforeSeq=%2B5", "beforeSeq=9223372036854775808", "beforeSeq=2&beforeSeq=3", "from=0000-01-01", "from=2024-02-30", "from=2026-1-2", "from=bad", "from=2026-01-01&from=2026-01-01", "from=%zz"} {
		expect(t, read(viewer, "?"+q), 400)
	}
	expect(t, cached.request(viewer, "/sprints/bad/burndown", "", nil), 404)
	expect(t, read(hidden, "?unit=unknown"), 404)
	if store.gets != 0 {
		t.Fatal("read cache on invalid request")
	}

	// Change the project after taking the read snapshot but before reading
	// history. A late fill must use the old revision and only its own rows.
	before := s.request(s.admin, path, "", nil)
	expect(t, before, 200)
	store.pauseFirst = func() {
		expect(t, s.send(s.admin, "PATCH", issuePath(card), "edit", edit(patch("points", nil, 13))), 200)
	}
	if read(viewer, "") != before {
		t.Fatal("mixed report snapshots")
	}
	after := s.request(s.admin, path, "", nil)
	if before == after || read(s.admin, "") != after || read(viewer, "") != after || store.sets != 2 {
		t.Fatal("cold or warm report differs", store.sets)
	}
	var key string
	for k, data := range store.values {
		var v api.BurndownReport
		if json.Unmarshal(data, &v) == nil && v.EventCount == 1 {
			key = k
		}
	}
	if key == "" || !strings.Contains(key, b.Project.Id) || !strings.Contains(key, sp.Id) || !strings.Contains(key, s.admin.workspace) {
		t.Fatal("unscoped cache entry")
	}
	for _, damage := range []func(*api.BurndownReport){
		func(r *api.BurndownReport) { r.ProjectId = "other" }, func(r *api.BurndownReport) { r.Revision++ },
		func(r *api.BurndownReport) { r.Sprint.NonWorkingDays = nil }, func(r *api.BurndownReport) { r.Days[0].Date = "bad" },
		func(r *api.BurndownReport) { r.Events = nil }, func(r *api.BurndownReport) { r.Events[0].Remaining++ },
	} {
		v := decode[api.BurndownReport](t, after, 200)
		damage(&v)
		store.Set(t.Context(), key, v)
		if read(viewer, "") != after {
			t.Fatal("accepted a malformed report hit")
		}
	}
	for _, query := range []string{"?unit=issues", "?from=0001-01-01", "?from=9999-12-31", "?beforeSeq=1", "?beforeSeq=9223372036854775807"} {
		want := s.request(s.admin, path+query, "", nil)
		expect(t, want, 200)
		if read(viewer, query) != want {
			t.Fatal("cache fill changed report dimensions", query)
		}
		if read(viewer, query) != want {
			t.Fatal("cache hit changed report dimensions", query)
		}
	}
	if len(store.values) != 7 {
		t.Fatal("cache key collision", len(store.values))
	}
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, viewer.id)
	gets, sets := store.gets, store.sets
	for a, want := range map[account]int{viewer: 404, hidden: 404, outside: 404, {}: 401} {
		expect(t, read(a, ""), want)
	}
	if gets != store.gets || sets != store.sets {
		t.Fatal("used cache after revocation or outside project")
	}
}
