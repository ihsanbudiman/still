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

// Even confirming the exact preview ID of an invalid file must not import it.
func (s *site) csvReject(t *testing.T, project string, file api.CsvImportInput, message string, status int) {
	t.Helper()
	path := "/projects/" + project + "/csv/"
	p := decode[api.CsvPreview](t, s.request(s.admin, path+"preview", "", file), 200)
	for _, d := range p.Diagnostics {
		if p.Errors == 1 && d.Level == "error" && d.Row == 2 && strings.Contains(d.Message, message) {
			in := api.CsvApplyInput{File: file, ExpectedRevision: p.Revision, PreviewId: p.PreviewId}
			expect(t, s.request(s.admin, path+"apply", "reject", in), status)
			return
		}
	}
	t.Fatalf("expected a single row 2 error containing %q, got %+v", message, p.Diagnostics)
}

func TestCSVDefaultStatusInWorkflowOrder(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "DF", s.admin, api.Workspace)
	c := b.Columns
	order := api.OrderColumnsInput{ColumnIds: []string{c[3].Id, c[1].Id, c[0].Id, c[2].Id}, ExpectedWorkflowVersion: 1}
	expect(t, s.send(s.admin, "PUT", "/projects/DF/columns/order", "order", order), 200)
	const path = "/projects/DF/csv/"
	file := csvFile("Key,Summary,Status\nDF-1,First,\nDF-2,Second,  \nDF-3,Finished,Done\nDF-4,Explicit,To do")
	for _, f := range []api.CsvImportInput{file, csvFile("Key,Summary\nDF-1,First\nDF-2,Second")} {
		p := decode[api.CsvPreview](t, s.request(s.admin, path+"preview", "", f), 200)
		if p.Errors != 0 || p.Warnings != 1 || len(p.Diagnostics) != 1 || p.Diagnostics[0].Column != "Status" ||
			!strings.Contains(p.Diagnostics[0].Message, c[1].Name) || len(p.Sample) < 2 || p.Sample[0].Status != c[1].Name || p.Sample[1].Status != c[1].Name {
			t.Fatalf("incorrect default or warning: %+v, %+v", p.Sample, p.Diagnostics)
		}
	}
	in := s.csvConfirm(t, "DF", file)
	if len(in.File.Statuses) != 2 {
		t.Fatal("inferred status became an explicit mapping")
	}
	expect(t, s.request(s.admin, path+"apply", "defaults", in), 200)
	s.assertWorkflow(t, `SELECT count(*)=4 AND bool_and(CASE number
		WHEN 3 THEN column_id=$1 AND done_at IS NOT NULL WHEN 4 THEN column_id=$2 AND done_at IS NULL
		ELSE column_id=$3 AND done_at IS NULL END) FROM issues`, c[3].Id, c[0].Id, c[1].Id)

	// Defensive fallback for a workflow with no eligible column.
	other := s.project(t, "ND", s.admin, api.Workspace)
	s.exec(t, `UPDATE columns SET category='done' WHERE project_id=$1`, other.Project.Id)
	s.csvReject(t, "ND", csvFile("Key,Summary\nND-1,Missing"), "Provide a status", 409)
	s.counts(t, other.Project.Id, 0, 0)
	p := decode[api.CsvPreview](t, s.request(s.admin, "/projects/ND/csv/preview", "", csvFile("Key,Summary,Status\nND-1,Finished,Done")), 200)
	if p.Errors != 0 || p.Warnings != 0 {
		t.Fatal("explicit status should not need a default", p.Diagnostics)
	}
}

func TestCSVCompletedSprintRequiresDone(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "HS", s.admin, api.Workspace)
	const path = "/projects/HS/csv/"
	const header = "Key,Summary,Status,Sprint,Sprint State,Sprint Start,Sprint End\n"
	const finished = "HS-1,Finished,Done,Old,closed,2022-01-01,2022-01-04"
	// The first row defaults to unfinished; only the later row supplies the sprint state.
	s.csvReject(t, "HS", csvFile(header+"HS-2,Pending,,Old,,,\n"+finished), "remove the sprint assignment", 409)
	s.counts(t, b.Project.Id, 0, 0)
	s.assertWorkflow(t, `SELECT NOT EXISTS(SELECT FROM sprints) AND NOT EXISTS(SELECT FROM audit_log WHERE action='csv.import')`)
	expect(t, s.request(s.admin, path+"apply", "historical", s.csvConfirm(t, "HS", csvFile(header+finished))), 200)

	// Resolve both the existing sprint and the mapped status, not just the file's literal names.
	file := csvFile("Key,Summary,Status,Sprint\nHS-2,More,Accepted,old")
	file.Statuses = []api.CsvStatus{{Status: "Accepted", ColumnId: b.Columns[1].Id}}
	s.csvReject(t, "HS", file, "done column", 409)
	s.counts(t, b.Project.Id, 1, 0)
	file.Statuses[0].ColumnId = b.Columns[3].Id
	expect(t, s.request(s.admin, path+"apply", "more", s.csvConfirm(t, "HS", file)), 200)
	card := decode[api.Issue](t, s.request(s.admin, "/projects/HS/issues/2", "", nil), 200)
	if card.SprintId == nil || card.ColumnId != b.Columns[3].Id || card.DoneAt == nil {
		t.Fatal("historical issue lost sprint or completion")
	}
	batch := decode[api.BatchResult](t, s.send(s.admin, "DELETE", issuePath(card), "delete", fields{}), 200)
	expect(t, s.request(s.admin, "/delete-batches/"+*batch.BatchId+"/restore", "restore", fields{}), 200)
	got := s.detail(t, card)
	if got.SprintId == nil || *got.SprintId != *card.SprintId || got.ColumnId != card.ColumnId || got.DoneAt == nil || !got.DoneAt.Equal(*card.DoneAt) {
		t.Fatal("restore changed historical sprint membership or completion")
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM sprints)=1 AND NOT EXISTS(SELECT FROM sprint_events)
		AND NOT EXISTS(SELECT FROM sprint_baseline) AND count(*)=4
		AND count(*) FILTER (WHERE after_state->>'sprint_name'='Old' AND after_state->>'column_category'='done')=4 FROM issue_history`)
}

func TestCSVImportedNumberLimitAndExistingParent(t *testing.T) {
	s := csvSite(t)
	b := s.project(t, "KN", s.admin, api.Workspace)
	const path = "/projects/KN/csv/apply"
	for _, number := range []string{"2147483648", "9007199254740990", "9007199254740992"} {
		s.csvReject(t, "KN", csvFile("Key,Summary\nKN-"+number+",Too high\nKN-1,Otherwise valid"), "2,147,483,647", 400)
	}
	s.counts(t, b.Project.Id, 0, 0)
	file := csvFile("Key,Summary\nKN-2147483647,At limit")
	expect(t, s.request(s.admin, path, "limit", s.csvConfirm(t, "KN", file)), 200)
	parent := s.card(t, b, "Above import limit", 0)
	if parent.Key != "KN-2147483648" {
		t.Fatal("incorrect next key", parent.Key)
	}
	file = csvFile("Key,Summary,Type,Parent key\nKN-2,Child,Sub-task," + parent.Key)
	expect(t, s.request(s.admin, path, "child", s.csvConfirm(t, "KN", file)), 200)
	s.assertWorkflow(t, `SELECT i.parent_id=$1 AND p.next_issue_no=2147483649 FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.number=2`, parent.Id)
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
		AND (SELECT count(*) FROM issue_documents)=1
		AND (SELECT count(*) FROM sprints)=1 AND NOT EXISTS(SELECT FROM sprint_events) AND NOT EXISTS(SELECT FROM issue_estimates)
		AND NOT EXISTS(SELECT FROM idempotency_keys WHERE key='batch') AND NOT EXISTS(SELECT FROM labels) AND NOT EXISTS(SELECT FROM releases)
		FROM projects WHERE id=$1`, b.Project.Id, in.ExpectedRevision)
	s.exec(t, `ALTER TABLE audit_log DROP CONSTRAINT fail_import`)
	result := decode[api.CsvApplied](t, apply(), 200)
	if result.Counts.Issues != 3 || result.Counts.People != 1 || result.Counts.Sprints != 3 {
		t.Fatal("incorrect result", result)
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM issue_history_full h JOIN issues i ON i.id=h.issue_id
		WHERE h.source='import' AND h.action='create' AND h.before_state IS NULL AND h.after_state->'body'=i.body)=3
		AND (SELECT count(*) FROM issue_documents)=4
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
	// Grouping changes presentation, not the across-pages filter scope.
	filters = "group=assignee&page=2&limit=1"
	grouped := s.csvDownload(t, s.admin, "CP", api.CsvSelection{Scope: "filtered", Filters: &filters})
	if grouped.Count != 3 || grouped.Csv != copyCSV {
		t.Fatal("a presentation-only grouping excluded a matching epic")
	}
	foreign := s.card(t, b, "Foreign", 0)
	other := []string{story.Id, foreign.Id}
	expect(t, s.request(s.admin, path+"export-preview", "", api.CsvSelection{Scope: "selected", Ids: &other}), 404)
	s.exec(t, `UPDATE projects SET revision=revision+1 WHERE key='CP'`)
	in.Selection = sel
	expect(t, s.request(s.admin, path+"export", "", in), 409)
}

func TestCSVLabelIdentityMatchesDatabaseOnRoundTrip(t *testing.T) {
	s := csvSite(t)
	s.project(t, "GR", s.admin, api.Private)
	s.project(t, "CP", s.admin, api.Private)
	apply := func(key, csv string) {
		t.Helper()
		input := s.csvConfirm(t, key, csvFile(csv))
		r := s.request(s.admin, "/projects/"+key+"/csv/apply", "labels-"+key, input)
		expect(t, r, 200)
		s.assertWorkflow(t, `SELECT count(*)=3 AND count(*) FILTER (WHERE l.name IN ('σ','ς'))=2
			AND count(*) FILTER (WHERE lower(l.name)='alpha')=1
			FROM issue_labels a JOIN labels l ON l.id=a.label_id JOIN projects p ON p.id=a.project_id WHERE p.key=$1`, key)
	}
	// Go EqualFold conflates the two sigmas, while lower(name) retains both.
	apply("GR", "Issue key,Summary,Labels,Labels\nGR-1,Review,σ;ALPHA,ς;alpha;σ\n")
	all := api.CsvSelection{Scope: "all"}
	native := s.csvDownload(t, s.admin, "GR", all)
	copyCSV := strings.ReplaceAll(native.Csv, "GR-", "CP-")
	apply("CP", copyCSV)
	if s.csvDownload(t, s.admin, "CP", all).Csv != copyCSV {
		t.Fatal("native CSV round trip changed label identity")
	}
}
