package issues

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
	"still/internal/richtext"
	"still/internal/store"
)

const (
	csvMaxBytes       = 5 << 20
	csvMaxRows        = 5000
	csvMaxColumns     = 128
	csvMaxCell        = 96 << 10
	csvMaxDiagnostics = 100
	csvMaxSample      = 5
	csvMaxStatuses    = 128
	csvMaxLabels      = 100
	// Imported keys advance the project allocator. Limit new numbers to the
	// positive 32-bit range; existing parent keys may be larger.
	csvMaxImportNumber = 2_147_483_647
)

// The labels are also the canonical export headings. Jira may repeat Labels
// columns; other scalar fields must have one unambiguous source.
var csvFields = []api.CsvField{
	{Field: "id", Label: "Issue id"}, {Field: "key", Label: "Issue key"},
	{Field: "parent", Label: "Parent id"}, {Field: "parentKey", Label: "Parent key"},
	{Field: "type", Label: "Issue Type"}, {Field: "title", Label: "Summary"},
	{Field: "status", Label: "Status"}, {Field: "description", Label: "Description"},
	{Field: "priority", Label: "Priority"}, {Field: "assignee", Label: "Assignee"},
	{Field: "reporter", Label: "Reporter"}, {Field: "labels", Label: "Labels"},
	{Field: "release", Label: "Fix Version/s"}, {Field: "startDate", Label: "Start date"},
	{Field: "dueDate", Label: "Due date"}, {Field: "points", Label: "Story Points"},
	{Field: "estimate", Label: "Original estimate"}, {Field: "flagged", Label: "Flagged"},
	{Field: "sprint", Label: "Sprint"}, {Field: "sprintState", Label: "Sprint State"},
	{Field: "sprintStart", Label: "Sprint Start"}, {Field: "sprintEnd", Label: "Sprint End"},
	{Field: "sprintTimezone", Label: "Sprint Timezone"}, {Field: "sprintDays", Label: "Sprint Non-working Days"},
	{Field: "epic", Label: "Epic Link"}, {Field: "estimateMinutes", Label: "Estimate minutes"},
}

func csvAuto(header string) string {
	name := strings.ToLower(strings.TrimSpace(header))
	if strings.HasPrefix(name, "custom field (") && strings.HasSuffix(name, ")") {
		name = name[len("custom field (") : len(name)-1]
	}
	for _, f := range csvFields {
		if name == strings.ToLower(f.Label) || name == strings.ToLower(f.Field) {
			return f.Field
		}
	}
	switch name {
	case "parent issue id", "parent issue":
		return "parent"
	case "parent issue key":
		return "parentKey"
	case "story point estimate", "story points estimate":
		return "points"
	case "fix version", "fix versions", "version":
		return "release"
	case "label":
		return "labels"
	case "assignee id":
		return "assignee"
	case "reporter id":
		return "reporter"
	case "original estimate (seconds)":
		return "estimate"
	case "estimate (minutes)", "original estimate (minutes)":
		return "estimateMinutes"
	case "sprint start date":
		return "sprintStart"
	case "sprint end date":
		return "sprintEnd"
	case "sprint name":
		return "sprint"
	}
	return ""
}

type csvPlan struct {
	api.CsvPreview
	key              string
	fileHash         [sha256.Size]byte
	rows             []*csvItem
	labels, releases map[string]string // canonical name -> id (empty if new)
	sprints          map[string]api.Sprint
	maxNumber        int64
}

type csvItem struct {
	line    int
	values  map[string]string
	issue   store.Issue
	labels  []string
	minutes *int
	parent  string
	done    bool
}

func (p *csvPlan) diagnostic(level string, row int, column, message string) {
	d := api.CsvDiagnostic{Level: level, Row: row, Column: column, Message: message}
	if level == "error" {
		p.Errors++
	} else {
		p.Warnings++
	}
	if len(p.Diagnostics) < csvMaxDiagnostics {
		p.Diagnostics = append(p.Diagnostics, d)
	} else if p.Errors <= csvMaxDiagnostics {
		// Errors take priority. Keep row warnings (such as a default status)
		// visible even when ignored columns fill the preview.
		for j := len(p.Diagnostics) - 1; j >= 0; j-- {
			prev := p.Diagnostics[j]
			if prev.Level == "warning" && (level == "error" || prev.Row == 1 && row > 1) {
				p.Diagnostics[j] = d
				break
			}
		}
	}
}

func (p *csvPlan) invalid(row int, field, message string) {
	for _, c := range p.Columns {
		if c.Field == field && c.Header != "" {
			field = c.Header
			break
		}
	}
	p.diagnostic("error", row, field, message)
}

// encoding/csv allocates a field index and position for every separator
// before checking FieldsPerRecord. Reject comma bombs before that allocation.
func csvWidthOK(raw string) bool {
	quoted, width := false, 1
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			quoted = !quoted
		case '\n':
			if !quoted {
				width = 1
			}
		case ',':
			if !quoted {
				width++
				if width > csvMaxColumns {
					return false
				}
			}
		}
	}
	return true
}

func csvShort(s string) string {
	for i, n := 0, 0; i < len(s); n++ {
		if n == 120 {
			return s[:i] + "…"
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s
}

func parseCSV(key string, in api.CsvImportInput, apply bool) (*csvPlan, error) {
	if len(in.Csv) > csvMaxBytes || !utf8.ValidString(in.Csv) || strings.ContainsRune(in.Csv, 0) {
		return nil, change.Invalid("Choose UTF-8 CSV without NUL characters, up to 5 MiB.")
	}
	if len(in.Fields) > csvMaxColumns || len(in.Statuses) > csvMaxStatuses || !csvWidthOK(in.Csv) {
		return nil, change.Invalid("Use at most 128 CSV columns and 128 status mappings.")
	}
	for _, f := range in.Fields {
		if f != "" && !slices.ContainsFunc(csvFields, func(opt api.CsvField) bool { return f == opt.Field }) {
			return nil, change.Invalid("Choose a supported field or ignore the column.")
		}
	}
	for _, s := range in.Statuses {
		if !validName(s.Status, 100) || len(s.ColumnId) > 36 {
			return nil, change.Invalid("Use a status of 1–100 characters and a column ID.")
		}
	}
	p := &csvPlan{key: key, fileHash: sha256.Sum256([]byte(in.Csv)), CsvPreview: api.CsvPreview{
		Fields: csvFields, Columns: []api.CsvColumn{}, Sample: []api.CsvSample{}, Statuses: []api.CsvStatus{}, Diagnostics: []api.CsvDiagnostic{},
	}}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(in.Csv, "\ufeff")))
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil || len(header) == 0 {
		return nil, change.Invalid("Provide a valid comma-separated CSV header.")
	}
	if len(in.Fields) != 0 && len(in.Fields) != len(header) {
		return nil, change.Invalid("Map each uploaded column, using an empty field to ignore it.")
	}
	native := slices.Equal(header, csvExportHeader())
	seen := make(map[string]bool)
	for j, heading := range header {
		heading = strings.TrimSpace(heading)
		if utf8.RuneCountInString(heading) > 128 {
			return nil, change.Invalid("Limit column headings to 128 characters.")
		}
		field := csvAuto(heading)
		if len(in.Fields) > 0 {
			field = in.Fields[j]
		}
		if heading == "" {
			heading = fmt.Sprintf("Column %d", j+1)
		}
		p.Columns = append(p.Columns, api.CsvColumn{Header: heading, Field: field})
		if field == "" {
			p.diagnostic("warning", 1, heading, "This column will not be imported. Choose a field to include it.")
		} else if seen[field] && field != "labels" {
			p.invalid(1, field, "Map only one column to this field.")
		}
		seen[field] = true
	}
	if seen["estimate"] && seen["estimateMinutes"] {
		p.invalid(1, "estimate", "Map only one original estimate column.")
	}
	if !seen["key"] {
		p.invalid(1, "Issue key", "Map the issue key column.")
	}
	if !seen["title"] {
		p.invalid(1, "Summary", "Map the issue summary column.")
	}
	var paragraphs int
	for count := 0; ; count++ {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if count >= csvMaxRows {
			return nil, change.Invalid("Import at most 5,000 issues at once.")
		}
		if err != nil {
			var pos *csv.ParseError
			if !errors.As(err, &pos) {
				return nil, change.Invalid("Cannot read this CSV file.")
			}
			p.invalid(pos.StartLine, "CSV", fmt.Sprintf("Check quoting and column count near line %d, character %d.", pos.Line, pos.Column))
			if errors.Is(err, csv.ErrFieldCount) {
				continue
			}
			break
		}
		line, _ := r.FieldPos(0)
		row := &csvItem{line: line, values: make(map[string]string)}
		for j, cell := range record {
			c := &p.Columns[j]
			if len(cell) > csvMaxCell {
				p.invalid(line, c.Field, "Limit each cell to 96 KiB.")
				continue
			}
			if native {
				cell = csvUnprotect(cell)
			}
			if c.Example == "" {
				c.Example = csvShort(cell)
			}
			if c.Field != "description" {
				cell = strings.TrimSpace(cell)
			}
			if cell == "" || c.Field == "" {
				continue
			}
			if c.Field == "labels" {
				p.parseLabels(row, cell)
			} else {
				row.values[c.Field] = cell
			}
		}
		p.parseIssue(row)
		paragraphs += 1 + strings.Count(row.issue.Description, "\n")
		if paragraphs > 100000 {
			return nil, change.Invalid("Split the file into batches of at most 100,000 description lines.")
		}
		if apply && p.Errors == 0 {
			row.issue.Body, err = json.Marshal(richtext.Plain(row.issue.Description))
			if err != nil {
				return nil, err
			}
		}
		p.rows = append(p.rows, row)
	}
	p.Counts.Issues = len(p.rows)
	if len(p.rows) == 0 {
		p.invalid(1, "CSV", "Provide at least one issue below the header.")
	}
	return p, nil
}

func (p *csvPlan) parseLabels(r *csvItem, cell string) {
	var labels []string
	if strings.HasPrefix(cell, `["`) {
		if json.Unmarshal([]byte(cell), &labels) != nil {
			p.invalid(r.line, "labels", "Use a valid label list.")
			return
		}
	} else {
		labels = strings.FieldsFunc(cell, func(c rune) bool { return c == ';' || c == ',' })
	}
	if len(labels) == 0 || len(labels)+len(r.labels) > csvMaxLabels {
		p.invalid(r.line, "labels", "Use 1–100 labels per issue.")
		return
	}
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if !validName(label, 60) {
			p.invalid(r.line, "labels", "Use label names of 1–60 characters.")
			continue
		}
		// PostgreSQL lower(name) decides identity. EqualFold can collapse
		// distinct labels such as Greek final sigma before resolution.
		if !slices.Contains(r.labels, label) {
			r.labels = append(r.labels, label)
		}
	}
}

func csvNumber(key, project string) int64 {
	s, ok := strings.CutPrefix(key, project+"-")
	n, err := strconv.ParseInt(s, 10, 64)
	// References must be exactly representable in JavaScript.
	if !ok || err != nil || n < 1 || n > 1<<53-1 || strconv.FormatInt(n, 10) != s {
		return 0
	}
	return n
}

func (p *csvPlan) parseIssue(r *csvItem) {
	v, i := r.values, &r.issue
	bad := func(f, msg string) { p.invalid(r.line, f, msg) }
	i.Number = csvNumber(v["key"], p.key)
	if i.Number == 0 || i.Number > csvMaxImportNumber {
		i.Number = 0
		bad("key", "Use a key such as "+p.key+"-123 from this project, with a number from 1 to 2,147,483,647.")
	}
	if utf8.RuneCountInString(v["id"]) > 128 {
		bad("id", "Limit the source issue ID to 128 characters.")
	}
	i.Title = v["title"]
	if !validName(i.Title, 255) {
		bad("title", "Use a summary of 1–255 characters.")
	}
	i.Description = strings.ReplaceAll(v["description"], "\r", "\n")
	if utf8.RuneCountInString(i.Description) > descriptionLimit {
		bad("description", "Limit descriptions to 20,000 characters.")
	}
	i.Type = strings.ToLower(v["type"])
	switch i.Type {
	case "":
		i.Type = "task"
	case "sub-task", "sub task":
		i.Type = "subtask"
	case "epic":
		p.Counts.Epics++
	}
	if !api.IssueType(i.Type).Valid() {
		bad("type", "Choose Epic, Story, Task, Bug or Sub-task.")
	}
	i.Priority = strings.ToLower(v["priority"])
	if i.Priority == "" {
		i.Priority = "medium"
	}
	if !api.Priority(i.Priority).Valid() {
		bad("priority", "Choose Lowest, Low, Medium, High or Highest.")
	}
	switch strings.ToLower(v["flagged"]) {
	case "true", "yes", "1", "impediment":
		i.Flagged = true
	case "", "false", "no", "0":
	default:
		bad("flagged", "Use true or false for Flagged.")
	}
	if s := v["release"]; s != "" && !validName(s, 100) {
		bad("release", "Use one release of at most 100 characters.")
	}
	if s := v["points"]; s != "" {
		whole, frac, _ := strings.Cut(s, ".")
		n, err := strconv.Atoi(whole)
		if err != nil || !validPoints(n) || strings.HasSuffix(s, ".") || strings.Trim(frac, "0") != "" {
			bad("points", "Use whole points from 0 to 1,000,000.")
		} else {
			i.Points, _ = points(&n)
		}
	}
	for _, field := range []string{"estimate", "estimateMinutes"} {
		if s := v[field]; s != "" {
			n, err := strconv.Atoi(s)
			if field == "estimate" {
				if n%60 != 0 {
					bad(field, "Original estimate is in seconds and must be a whole number of minutes.")
					continue
				}
				n /= 60
			}
			if err != nil || n < 0 || n > 5256000 {
				bad(field, "Use an estimate of 0–5,256,000 minutes.")
			} else {
				r.minutes = &n
			}
		}
	}
	var err error
	if s := v["startDate"]; s != "" {
		if i.StartDate, err = date(&s); err != nil {
			bad("startDate", err.Error())
		}
	}
	if s := v["dueDate"]; s != "" {
		if i.DueDate, err = date(&s); err != nil {
			bad("dueDate", err.Error())
		}
	}
	if i.StartDate.Valid && i.DueDate.Valid && i.StartDate.Time.After(i.DueDate.Time) {
		bad("dueDate", "Due date cannot precede start date.")
	}
}
