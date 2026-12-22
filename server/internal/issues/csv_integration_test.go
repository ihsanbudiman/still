package issues_test

import (
	"encoding/csv"
	"fmt"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/issues"
)

func csvSite(t *testing.T) *site {
	t.Helper()
	s := setup(t)
	issues.RegisterCSV(s.mux, s.db)
	return s
}

func csvFile(raw string) api.CsvImportInput {
	return api.CsvImportInput{Csv: raw, Fields: []string{}, Statuses: []api.CsvStatus{}}
}

func (s *site) csvConfirm(t *testing.T, project string, file api.CsvImportInput) api.CsvApplyInput {
	t.Helper()
	p := decode[api.CsvPreview](t, s.request(s.admin, "/projects/"+project+"/csv/preview", "", file), 200)
	if p.Errors != 0 || p.PreviewId == "" {
		t.Fatalf("invalid preview: %+v", p.Diagnostics)
	}
	// Clients may post the normalized mappings returned by auto-detection.
	file.Fields = []string{}
	for _, c := range p.Columns {
		file.Fields = append(file.Fields, c.Field)
	}
	file.Statuses = p.Statuses
	return api.CsvApplyInput{File: file, ExpectedRevision: p.Revision, PreviewId: p.PreviewId}
}

func (s *site) csvDownload(t *testing.T, person account, project string, selection api.CsvSelection) api.CsvDownload {
	t.Helper()
	path := "/projects/" + project + "/csv/"
	p := decode[api.CsvExportPreview](t, s.request(person, path+"export-preview", "", selection), 200)
	in := api.CsvExportInput{Selection: selection, ExpectedRevision: p.Revision, PreviewId: p.PreviewId}
	return decode[api.CsvDownload](t, s.request(person, path+"export", "", in), 200)
}

func TestCSVCurrentGrantsAndReceipts(t *testing.T) {
	s := csvSite(t)
	a := s.admin
	viewer := s.person(t, a.workspace, "viewer")
	member := s.person(t, a.workspace, "member")
	hidden := s.person(t, a.workspace, "admin")
	b := s.project(t, "PR", viewer, api.Private)
	const path = "/projects/PR/csv/"
	file := csvFile("Issue Key,Summary\nPR-12,Imported")
	all := api.CsvSelection{Scope: "all"}
	for _, person := range []account{member, hidden} {
		expect(t, s.request(person, path+"preview", "", file), 404)
		expect(t, s.request(person, path+"export-preview", "", all), 404)
	}
	s.exec(t, `INSERT INTO project_access VALUES ($1,$2,$3)`, member.workspace, b.Project.Id, member.id)
	in := s.csvConfirm(t, "PR", file)
	for _, person := range []account{member, viewer} {
		expect(t, s.request(person, path+"preview", "", fields{}), 403)
		expect(t, s.request(person, path+"apply", "import", in), 403)
	}
	expect(t, s.request(viewer, path+"export-preview", "", all), 403)
	expect(t, s.request(a, path+"apply", "", in), 400)
	apply := func() response { return s.request(a, path+"apply", "import", in) }
	results := concurrent(3, func(int) response { return apply() })
	for _, r := range results {
		expect(t, r, 200)
		if r != results[0] {
			t.Fatal("retry responses diverged")
		}
	}
	changed := in
	changed.File.Csv += "!"
	expect(t, s.request(a, path+"apply", "import", changed), 409)
	if got := s.csvDownload(t, member, "PR", all); got.Count != 1 {
		t.Fatal("member export failed")
	}
	preview := decode[api.CsvExportPreview](t, s.request(member, path+"export-preview", "", all), 200)
	download := api.CsvExportInput{Selection: all, PreviewId: preview.PreviewId, ExpectedRevision: preview.Revision}
	expect(t, s.request(viewer, path+"export", "", download), 403)
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, b.Project.Id, member.id)
	expect(t, s.request(member, path+"export", "", download), 404)
	s.exec(t, `INSERT INTO project_access VALUES($1,$2,$3)`, hidden.workspace, b.Project.Id, hidden.id)
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, b.Project.Id, a.id)
	expect(t, apply(), 404)
	s.assertWorkflow(t, `SELECT next_issue_no=13 AND revision=2 AND (SELECT count(*) FROM issues)=1
		AND (SELECT count(*) FROM audit_log WHERE action='csv.import')=1 FROM projects WHERE id=$1`, b.Project.Id)
}

func TestCSVMappingValidationAndCollisions(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "VA", s.admin, api.Private)
	outside := s.person(t, s.admin.workspace, "member")
	const path = "/projects/VA/csv/"
	preview := func(file api.CsvImportInput) api.CsvPreview {
		return decode[api.CsvPreview](t, s.request(s.admin, path+"preview", "", file), 200)
	}
	existing := s.card(t, b, "Taken", 0)
	collision := csvFile("Issue Key,Summary\nVA-1,Conflict")
	if p := preview(collision); p.Errors != 1 || p.Diagnostics[0].Row != 2 {
		t.Fatal("missed live collision", p.Diagnostics)
	}
	expect(t, s.send(s.admin, "DELETE", issuePath(existing), "delete", fields{}), 200)
	if p := preview(collision); p.Errors != 1 {
		t.Fatal("missed tombstone collision")
	}
	for _, raw := range []string{
		"Key,Summary\nVA-2,A\nVA-2,B", "Key,Summary\nXX-2,A", "Key,Summary\nVA-02,A",
		"Key,Summary,Parent\nVA-2,A,VA-1", "Key,Summary,Parent\nVA-2,A,VA-99", "Key,Summary,Type\nVA-2,A,Sub-task",
		"Key,Summary,Type,Parent\nVA-2,A,Epic,VA-3\nVA-3,B,Task,VA-2", "Key,Summary,Assignee\nVA-2,A," + outside.id,
		"Key,Summary,Type\nVA-2,A,Feature", "Key,Summary,Priority\nVA-2,A,Unknown", "Key,Summary,Points\nVA-2,A,0.5",
		"Key,Summary,Start date,Due date\nVA-2,A,2026-05-21,2026-05-20", "Key,Summary,Due date\nVA-2,A,2025-02-29",
		"Key,Summary,Labels\nVA-2,A," + strings.Repeat("x", 61), "Key,Summary,Fix Version/s\nVA-2,A," + strings.Repeat("v", 101),
		"Key,Summary,Sprint,Sprint State\nVA-2,A,Old,closed", "Key,Summary,Sprint,Sprint Timezone\nVA-2,A,Soon,Bad/Zone",
		"Key,Summary,Sprint,Sprint State\nVA-2,A,Late,planned\nVA-3,B,Late,closed",
	} {
		p := preview(csvFile(raw))
		if p.Errors == 0 || len(p.Diagnostics) == 0 || p.Diagnostics[0].Column == "" {
			t.Fatalf("missing validation for %.50s", raw)
		}
	}
	file := csvFile("Ticket,Summary,Status,Custom\nVA-4,New,Accepted,ignored")
	p := preview(file)
	if p.Errors == 0 || p.Warnings == 0 || len(p.Statuses) != 1 || p.Statuses[0].ColumnId != "" {
		t.Fatal("unknown mapping not surfaced")
	}
	file.Fields = []string{"key", "title", "status", ""}
	file.Statuses = []api.CsvStatus{{Status: "Accepted", ColumnId: b.Columns[3].Id}}
	in := s.csvConfirm(t, "VA", file)
	modified := in
	modified.File.Statuses = []api.CsvStatus{{Status: "Accepted", ColumnId: b.Columns[0].Id}}
	expect(t, s.request(s.admin, path+"apply", "changed-status", modified), 409)
	modified = in
	modified.File.Fields = []string{"key", "title", "status", "description"}
	expect(t, s.request(s.admin, path+"apply", "changed-field", modified), 409)
	modified = in
	modified.File.Csv += " "
	expect(t, s.request(s.admin, path+"apply", "changed-file", modified), 409)
	s.card(t, b, "Intervening", 0)
	expect(t, s.request(s.admin, path+"apply", "stale", in), 409)
	in = s.csvConfirm(t, "VA", file)
	results := concurrent(2, func(i int) response { return s.request(s.admin, path+"apply", fmt.Sprintf("import-%d", i), in) })
	if results[0].status == 409 {
		results[0], results[1] = results[1], results[0]
	}
	expect(t, results[0], 200)
	expect(t, results[1], 409)
	s.assertWorkflow(t, `SELECT column_id=$1 AND done_at IS NOT NULL FROM issues WHERE number=4`, b.Columns[3].Id)
}

func TestCSVAtomicImportAndSprintHistory(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "IM", s.admin, api.Workspace)
	plan := s.lifecyclePlan(t, b, "Current")
	s.lifecycleCard(t, b, plan, "Baseline", 0)
	expect(t, s.request(s.admin, "/sprints/"+plan.Id+"/start", "start", lifecycleStart(plan, s.lifecycleOptions(t, b).Project.Revision)), 200)
	const path = "/projects/IM/csv/"
	file := csvFile("Issue key,Summary,Status,Sprint,Sprint State,Sprint Start,Sprint End,Story Points,Original estimate,Labels,Fix Version/s,Assignee\n" +
		"IM-90,Private summary,Done,Old,closed,2022-01-01,2022-01-04,0,0,urgent,R1,admin\n" +
		"IM-3,Added,To do,Current,,,,5,120,urgent,R1,admin\n" +
		"IM-4,Later,To do,Next,,,,,,,,")
	in := s.csvConfirm(t, "IM", file)
	apply := func() response { return s.request(s.admin, path+"apply", "batch", in) }
	s.exec(t, `ALTER TABLE audit_log ADD CONSTRAINT fail_import CHECK(action<>'csv.import')`)
	expect(t, apply(), 500)
	s.assertWorkflow(t, `SELECT revision=$2 AND next_issue_no=2 AND (SELECT count(*) FROM issues)=1 AND (SELECT count(*) FROM issue_history)=1
		AND (SELECT count(*) FROM sprints)=1 AND NOT EXISTS(SELECT FROM sprint_events) AND NOT EXISTS(SELECT FROM issue_estimates)
		AND NOT EXISTS(SELECT FROM idempotency_keys WHERE key='batch') AND NOT EXISTS(SELECT FROM labels) AND NOT EXISTS(SELECT FROM releases)
		FROM projects WHERE id=$1`, b.Project.Id, in.ExpectedRevision)
	s.exec(t, `ALTER TABLE audit_log DROP CONSTRAINT fail_import`)
	result := decode[api.CsvApplied](t, apply(), 200)
	if result.Counts.Issues != 3 || result.Counts.People != 1 || result.Counts.Sprints != 3 {
		t.Fatal("incorrect result", result)
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM issue_history WHERE source='import' AND action='create')=3
		AND (SELECT count(*) FROM sprint_events WHERE source='import.create' AND action='add' AND after_state->>'points'='5')=1
		AND (SELECT count(*) FROM sprint_baseline)=1 AND (SELECT count(*) FROM issue_estimates WHERE minutes IN (0,2))=2
		AND NOT EXISTS(SELECT FROM notifications) AND NOT EXISTS(SELECT FROM issue_watchers w JOIN issues i ON i.id=w.issue_id WHERE i.number>1)
		AND EXISTS(SELECT FROM issues WHERE number=90 AND points=0 AND done_at IS NOT NULL)
		AND EXISTS(SELECT FROM issues WHERE number=4 AND points IS NULL)
		AND EXISTS(SELECT FROM idempotency_keys WHERE key='batch' AND response::text NOT LIKE '%Private summary%')
		AND EXISTS(SELECT FROM audit_log WHERE category='transfer' AND after_state->>'issues'='3' AND after_state::text NOT LIKE '%Private summary%')`)
	var old string
	if err := s.db.QueryRow(t.Context(), `SELECT id FROM sprints WHERE name='Old' AND tracking='untracked' AND state='completed'`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	report := decode[api.BurndownReport](t, s.request(s.admin, "/sprints/"+old+"/burndown", "", nil), 200)
	if report.State != api.BurnUntracked || len(report.Events) != 0 {
		t.Fatal("invented history")
	}
	if created := s.card(t, b, "Next issue", 0); created.Key != "IM-91" {
		t.Fatal("allocator did not advance")
	}
}

func TestCSVParentFirstRoundTripAndSelection(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "RT", s.admin, api.Workspace)
	file := csvFile("Issue id,Issue key,Issue Type,Summary,Parent,Epic Link,Status,Description,Labels,Labels,Fix Version/s,Original estimate,Story Points,Flagged,Sprint,Sprint State,Sprint Start,Sprint End\n" +
		"130,RT-2,Sub-task,Child,120,,To do,,,,,,,,,,,\n" +
		"120,RT-1,Story,=1+1,,RT-8,Done,\" \t@formula,\nsecond \"\"line\"\"\",one,one;two,Release,0,0,true,Launch,active,2020-01-01,2020-01-15\n" +
		"110,RT-8,Epic,Root,,,To do,,,,,,,,,,,")
	expect(t, s.request(s.admin, "/projects/RT/csv/apply", "original", s.csvConfirm(t, "RT", file)), 200)
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM sprint_baseline)=1 AND NOT EXISTS(SELECT FROM sprint_events)`)
	all := api.CsvSelection{Scope: "all"}
	download := s.csvDownload(t, s.admin, "RT", all)
	data, err := csv.NewReader(strings.NewReader(download.Csv)).ReadAll()
	if err != nil || len(data) != 4 || data[1][1] != "RT-8" || data[2][1] != "RT-1" || data[2][2] != "8" || data[3][3] != "RT-1" ||
		data[2][5] != "'=1+1" || data[2][7] != "' \t@formula,\nsecond \"line\"" {
		t.Fatalf("unsafe or unstable export %v %v", err, data)
	}
	s.project(t, "CP", s.admin, api.Workspace)
	// A second project must use its own key; preserve every source number.
	copyCSV := strings.ReplaceAll(download.Csv, "RT-", "CP-")
	expect(t, s.request(s.admin, "/projects/CP/csv/apply", "copy", s.csvConfirm(t, "CP", csvFile(copyCSV))), 200)
	if got := s.csvDownload(t, s.admin, "CP", all); got.Csv != copyCSV {
		t.Fatal("CSV round trip changed issue data")
	}
	story := decode[api.Issue](t, s.request(s.admin, "/projects/CP/issues/1", "", nil), 200)
	if story.Title != "=1+1" || story.Description != " \t@formula,\nsecond \"line\"" || len(story.Labels) != 2 || story.Parent == nil || story.Parent.Key != "CP-8" || story.Points == nil || *story.Points != 0 {
		t.Fatal("issue projection did not round trip")
	}
	const path = "/projects/CP/csv/"
	ids := []string{story.Id}
	sel := api.CsvSelection{Scope: "selected", Ids: &ids}
	p := decode[api.CsvExportPreview](t, s.request(s.admin, path+"export-preview", "", sel), 200)
	if p.Count != 1 || !strings.Contains(strings.Join(p.Warnings, " "), "outside") {
		t.Fatal("missing external parent warning")
	}
	in := api.CsvExportInput{Selection: all, ExpectedRevision: p.Revision, PreviewId: p.PreviewId}
	expect(t, s.request(s.admin, path+"export", "", in), 409)
	filters := "type=subtask&sprint=active&q=child&page=2&limit=1"
	filtered := s.csvDownload(t, s.admin, "CP", api.CsvSelection{Scope: "filtered", Filters: &filters})
	if filtered.Count != 1 || !strings.Contains(filtered.Csv, "CP-2") {
		t.Fatal("filter included context or used pagination")
	}
	foreign := s.card(t, b, "Foreign", 0)
	other := []string{story.Id, foreign.Id}
	expect(t, s.request(s.admin, path+"export-preview", "", api.CsvSelection{Scope: "selected", Ids: &other}), 404)
	s.exec(t, `UPDATE projects SET revision=revision+1 WHERE key='CP'`)
	in.Selection = sel
	expect(t, s.request(s.admin, path+"export", "", in), 409)
}
