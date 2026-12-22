package issues

import (
	"slices"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/store"
)

func TestCSVParsingAndLimits(t *testing.T) {
	in := api.CsvImportInput{Csv: "\ufeffIssue key,Summary,Description,Custom field (Story Points),Original estimate,Labels,Labels,Ignored\r\nQA-3,\"Quoted, \"\"title\"\"\",\"one\r\ntwo\",0.0,0,blue,Blue;green,x\r\nQA-4,Second,,,,,,\r\n"}
	p, err := parseCSV("QA", in, true)
	if err != nil || p.Errors != 0 || p.Warnings != 1 || len(p.rows) != 2 {
		t.Fatal("valid file rejected", err, p)
	}
	r := p.rows[0]
	if r.issue.Title != `Quoted, "title"` || r.issue.Description != "one\ntwo" || r.issue.Number != 3 || len(r.issue.Body) == 0 ||
		!r.issue.Points.Valid || r.issue.Points.Int32 != 0 || r.minutes == nil || *r.minutes != 0 || !slices.Equal(r.labels, []string{"blue", "Blue", "green"}) ||
		p.rows[1].issue.Points.Valid || p.rows[1].minutes != nil || p.rows[1].line != 4 {
		t.Fatal("multiline or nullable fields lost")
	}
	for _, raw := range []string{"\xff", "x\x00", strings.Repeat("x", csvMaxBytes+1), strings.Repeat(",", csvMaxColumns),
		"Key,Summary\n" + strings.Repeat("QA-1,T\n", csvMaxRows+1), "Key,Summary\n" + strings.Repeat("broken\n", csvMaxRows+1)} {
		if _, err := parseCSV("QA", api.CsvImportInput{Csv: raw}, false); err == nil {
			t.Fatalf("unbounded file (%d bytes)", len(raw))
		}
	}
	for _, raw := range []string{"Key,Summary\nQA-1,\"unfinished", "Key,Summary\nQA-1," + strings.Repeat("a", csvMaxCell+1), "Key,Summary\nQA-1,x,extra",
		"Key,Summary,Status,Status\nQA-1,x,To do,Done", "Key,Summary,Original estimate\nQA-1,x,61"} {
		if p, err := parseCSV("QA", api.CsvImportInput{Csv: raw}, false); err != nil || p.Errors == 0 || len(p.Diagnostics) == 0 {
			t.Fatal("missing diagnostic", err)
		}
	}
	p, err = parseCSV("QA", api.CsvImportInput{Csv: "Key,Summary,Points\n" + strings.Repeat("QA-1,x,-1\n", 150)}, false)
	if err != nil || p.Errors != 150 || len(p.Diagnostics) != 100 || p.Diagnostics[0].Row != 2 || p.Diagnostics[0].Column != "Points" {
		t.Fatal("unbounded or inaccurate error reporting")
	}
}

func TestCSVDefaultVisibleWithIgnoredColumns(t *testing.T) {
	raw := "Key,Summary" + strings.Repeat(",Ignored", csvMaxDiagnostics) + "\nQA-1,First" + strings.Repeat(",", csvMaxDiagnostics)
	p, err := parseCSV("QA", api.CsvImportInput{Csv: raw}, false)
	if err != nil {
		t.Fatal(err)
	}
	p.resolveStatus([]store.Column{{ID: "ready", Name: "Ready", Category: "todo"}}, nil)
	if p.Errors != 0 || p.Warnings != csvMaxDiagnostics+1 || len(p.Diagnostics) != csvMaxDiagnostics ||
		!slices.ContainsFunc(p.Diagnostics, func(d api.CsvDiagnostic) bool { return d.Column == "Status" && strings.Contains(d.Message, "Ready") }) {
		t.Fatal("ignored headers obscured the default status warning")
	}
}

func TestCSVFormulaProtection(t *testing.T) {
	for _, value := range []string{"=1+2", " \t\r\n@run", "\uFEFF\u200B\u00a0-1", "\x01+2", "\u200e＝SUM(1)", "'literal", "'=1"} {
		if got := csvProtect(value); got != "'"+value || csvUnprotect(got) != value {
			t.Errorf("unsafe or lossy %q -> %q", value, got)
		}
	}
	for _, value := range []string{"ordinary", "a,b\n\"quoted\"", "foo@example.test", ""} {
		if csvProtect(value) != value {
			t.Errorf("changed safe cell %q", value)
		}
	}
}

func TestCSVExplicitMappingAndSelection(t *testing.T) {
	in := api.CsvImportInput{Csv: "Number,Caption,Custom,Amount\nQA-1,One,unused,45", Fields: []string{"key", "title", "", "estimateMinutes"}}
	p, err := parseCSV("QA", in, false)
	if err != nil || p.Errors != 0 || p.Warnings != 1 || *p.rows[0].minutes != 45 || p.Columns[1].Example != "One" {
		t.Fatal("explicit mapping rejected", err)
	}
	for _, fields := range [][]string{{"key"}, {"key", "title", "unknown", ""}, make([]string, csvMaxColumns+1)} {
		in.Fields = fields
		if _, err := parseCSV("QA", in, false); err == nil {
			t.Fatal("invalid mapping accepted")
		}
	}
	filters := "unknown=x"
	ids := []string{"not-an-id"}
	for _, sel := range []api.CsvSelection{{Scope: "all", Ids: &ids}, {Scope: "selected"}, {Scope: "selected", Ids: &ids}, {Scope: "filtered", Filters: &filters}, {Scope: "everything"}} {
		if _, err := csvSelection(sel, "actor"); err == nil {
			t.Fatal("invalid scope accepted", sel.Scope)
		}
	}
}
