package issues

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/httpx"
)

func (h handler) csvExport(download bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in api.CsvExportInput
		if download {
			if !httpx.Decode(w, r, &in) {
				return
			}
		} else if !httpx.Decode(w, r, &in.Selection) {
			return
		}
		key := strings.ToUpper(r.PathValue("key"))
		change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := csvAccess(ctx, tx, key, "csv.export"); err != nil {
				return nil, err
			}
			preview, file, err := exportCSV(ctx, tx, key, in.Selection)
			if err != nil {
				return nil, err
			}
			if !download {
				return preview, nil
			}
			if preview.Revision != in.ExpectedRevision || preview.PreviewId != in.PreviewId {
				return nil, staleCSV
			}
			if preview.Count == 0 {
				return nil, change.Invalid("Select at least one issue to export.")
			}
			return api.CsvDownload{Count: preview.Count, Csv: file, FileName: key + "-issues.csv"}, nil
		})
	}
}

func csvSelection(selection api.CsvSelection, actor string) (viewQuery, error) {
	invalid := change.Invalid("Choose all issues, selected issue IDs or the current issue filters.")
	q := viewQuery{predicate: "TRUE", args: pgx.NamedArgs{}}
	switch selection.Scope {
	case "all":
		if selection.Ids != nil || selection.Filters != nil {
			return q, invalid
		}
	case "selected":
		if selection.Filters != nil || selection.Ids == nil || len(*selection.Ids) == 0 || len(*selection.Ids) > csvMaxRows {
			return q, invalid
		}
		seen := make(map[string]bool)
		for _, id := range *selection.Ids {
			id = strings.ToLower(id)
			if !change.ValidID(id) || seen[id] {
				return q, invalid
			}
			seen[id] = true
		}
		q.predicate = "i.id=ANY(@ids::text[]::uuid[])"
		q.args["ids"] = *selection.Ids
	case "filtered":
		if selection.Ids != nil || selection.Filters == nil || len(*selection.Filters) > 65536 {
			return q, invalid
		}
		v, err := discoveryParams(strings.TrimPrefix(*selection.Filters, "?"))
		if err != nil {
			return q, err
		}
		for k := range v {
			switch k {
			case "q", "type", "status", "assignee", "reporter", "priority", "release", "label", "sprint", "flagged", "group", "sort", "direction", "page", "limit":
			default:
				return q, change.Invalid("Use supported All Issues filters.")
			}
		}
		return viewParameters(v, actor)
	default:
		return q, invalid
	}
	return q, nil
}

func csvExportHeader() []string {
	var headings []string
	for _, field := range csvFields {
		if field.Field != "epic" && field.Field != "estimateMinutes" {
			headings = append(headings, field.Label)
		}
	}
	return headings
}

// CSV quoting prevents new cells but does not prevent a spreadsheet from
// evaluating a single cell. Also protect Unicode format marks (including
// BOM), whitespace and controls that readers may discard before evaluation.
func csvProtect(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	for _, r := range trimmed {
		if strings.ContainsRune("=+-@＝＋－＠", r) {
			return "'" + s
		}
		break
	}
	if strings.HasPrefix(s, "'") {
		return "'" + s
	}
	return s
}

// Undo our own prefix only for a file with the complete export signature.
func csvUnprotect(s string) string {
	if strings.HasPrefix(s, "'") && csvProtect(s[1:]) == s {
		return s[1:]
	}
	return s
}

func csvLabelCell(names []string) string {
	for _, name := range names {
		if strings.ContainsAny(name, ",;") || strings.HasPrefix(name, "[") {
			data, _ := json.Marshal(names)
			return string(data)
		}
	}
	return strings.Join(names, ";")
}

func exportCSV(ctx context.Context, tx *change.Tx, key string, selection api.CsvSelection) (api.CsvExportPreview, string, error) {
	out := api.CsvExportPreview{Sample: []api.CsvSample{}, Warnings: []string{}}
	q, err := csvSelection(selection, tx.Actor.UserID)
	if err != nil {
		return out, "", err
	}
	if err := tx.DB().QueryRow(ctx, `SELECT revision FROM projects WHERE id=$1`, tx.ProjectID).Scan(&out.Revision); err != nil {
		return out, "", err
	}
	q.args["project"] = tx.ProjectID
	q.args["maxRows"] = csvMaxRows + 1
	// Match the list predicate, not its page or nonmatching context rows.
	// Independent identifiers and parent references are stable issue numbers.
	rows, err := tx.DB().Query(ctx, `SELECT i.number,coalesce(parent.number,0),i.type,i.title,c.name,i.description,i.priority,
		coalesce(i.assignee_id::text,''),i.reporter_id,ARRAY(SELECT l.name FROM issue_labels il
			JOIN labels l ON l.project_id=il.project_id AND l.id=il.label_id WHERE il.project_id=i.project_id AND il.issue_id=i.id
			ORDER BY lower(l.name),l.id LIMIT 101),coalesce(rel.name,''),coalesce(to_char(i.start_date,'YYYY-MM-DD'),''),
		coalesce(to_char(i.due_date,'YYYY-MM-DD'),''),coalesce(i.points::text,''),coalesce((est.minutes*60)::text,''),i.flagged,
		coalesce(s.name,''),coalesce(s.state,''),coalesce(to_char(s.start_date,'YYYY-MM-DD'),''),coalesce(to_char(s.end_date,'YYYY-MM-DD'),''),
		coalesce(s.timezone,''),CASE WHEN s.id IS NULL THEN '' ELSE coalesce(nullif(array_to_string(s.non_working_days,','),''),'none') END
		FROM issues i JOIN projects p ON p.id=i.project_id JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
		LEFT JOIN issues parent ON parent.project_id=i.project_id AND parent.id=i.parent_id AND parent.deleted_at IS NULL
		LEFT JOIN users u ON u.id=i.assignee_id LEFT JOIN releases rel ON rel.project_id=i.project_id AND rel.id=i.release_id
		LEFT JOIN issue_estimates est ON est.project_id=i.project_id AND est.issue_id=i.id
		LEFT JOIN sprints s ON s.project_id=i.project_id AND s.id=i.sprint_id
		WHERE i.project_id=@project AND i.deleted_at IS NULL AND (`+q.predicate+`)
		ORDER BY CASE i.type WHEN 'epic' THEN 0 WHEN 'subtask' THEN 2 ELSE 1 END,i.number LIMIT @maxRows`, q.args)
	if err != nil {
		return out, "", err
	}
	defer rows.Close()
	var data strings.Builder
	writer := csv.NewWriter(&data)
	if err := writer.Write(csvExportHeader()); err != nil {
		return out, "", err
	}
	included := make(map[int64]bool)
	var external, protected bool
	for rows.Next() {
		var number, parent int64
		var kind, title, status, description, priority, assignee, reporter, release, start, due, points, estimate string
		var sprint, state, sprintStart, sprintEnd, zone, days string
		var labels []string
		var flagged bool
		if err := rows.Scan(&number, &parent, &kind, &title, &status, &description, &priority, &assignee, &reporter, &labels, &release, &start, &due,
			&points, &estimate, &flagged, &sprint, &state, &sprintStart, &sprintEnd, &zone, &days); err != nil {
			return out, "", err
		}
		if len(labels) > csvMaxLabels {
			return out, "", change.Invalid("An issue has more than 100 labels. Reduce its labels before exporting.")
		}
		id := strconv.FormatInt(number, 10)
		issueKey := key + "-" + id
		parentID, parentKey := "", ""
		if parent != 0 {
			parentKey = key + "-" + strconv.FormatInt(parent, 10)
			if included[parent] {
				parentID = strconv.FormatInt(parent, 10)
			} else {
				external = true
			}
		}
		included[number] = true
		if len(out.Sample) < csvMaxSample {
			out.Sample = append(out.Sample, api.CsvSample{Key: issueKey, Parent: parentKey, Type: kind, Summary: csvShort(title), Status: status})
		}
		cells := []string{id, issueKey, parentID, parentKey, kind, title, status, description, priority, assignee, reporter, csvLabelCell(labels), release,
			start, due, points, estimate, strconv.FormatBool(flagged), sprint, state, sprintStart, sprintEnd, zone, days}
		for j, value := range cells {
			cells[j] = csvProtect(value)
			protected = protected || cells[j] != value
		}
		if err := writer.Write(cells); err != nil {
			return out, "", err
		}
		out.Count++
		if out.Count > csvMaxRows || data.Len() > csvMaxBytes {
			return out, "", change.Invalid("Narrow the selection to 5,000 issues and 5 MiB of CSV or less.")
		}
	}
	if err := rows.Err(); err != nil {
		return out, "", err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return out, "", err
	}
	if data.Len() > csvMaxBytes {
		return out, "", change.Invalid("Narrow the selection to 5 MiB of CSV or less.")
	}
	if selection.Ids != nil && out.Count != len(*selection.Ids) {
		return out, "", change.NotFound
	}
	if external {
		out.Warnings = append(out.Warnings, "Some parents are outside this selection. Their keys are included; import the parents first.")
	}
	if protected {
		out.Warnings = append(out.Warnings, "A leading apostrophe protects spreadsheet cells. Keep the original headers for re-import.")
	}
	out.Warnings = append(out.Warnings, "Descriptions are plain text. Comments, attachments, worklogs and sprint history are not exported. People use workspace IDs. Original estimates are in seconds.")
	file := data.String()
	out.PreviewId = csvDigest("export", tx.ProjectID, tx.Actor.UserID, out.Revision, selection, sha256.Sum256([]byte(file)))
	return out, file, nil
}
