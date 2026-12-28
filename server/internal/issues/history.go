package issues

import (
	"context"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

type timelinePage struct {
	issue, order          string
	number, limit, offset int
}

func (p timelinePage) count(total int) int { return (total + p.limit - 1) / p.limit }

func (h handler) issueActivity(w http.ResponseWriter, r *http.Request, read func(context.Context, *change.Tx, timelinePage) (any, error)) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		project, err := resolveIssue(id)(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "project.read"); err != nil {
			return nil, err
		}
		tx.ProjectID = project
		v, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(v["direction"]) > 1 || v.Has("direction") && !api.GetHistoryParamsDirection(v.Get("direction")).Valid() {
			return nil, change.Invalid("Use a valid page and direction.")
		}
		n, err := readPositive(v, "page", 1, 1000000)
		if err != nil {
			return nil, err
		}
		limit, err := readPositive(v, "limit", 50, 100)
		if err != nil {
			return nil, err
		}
		order := "ORDER BY c.created_at DESC,c.id DESC LIMIT $3 OFFSET $4"
		if v.Get("direction") == "asc" {
			order = "ORDER BY c.created_at ASC,c.id ASC LIMIT $3 OFFSET $4"
		}
		return read(ctx, tx, timelinePage{issue: id, number: n, limit: limit, offset: (n - 1) * limit, order: order})
	})
}

// Resolve human names from IDs in the event, never from the issue's current
// relationships. This also supports original M1 create and move snapshots.
// Whitelist display fields rather than serializing either internal document.
const historyProjection = `SELECT c.id,u.id,u.name,c.created_at,c.source,c.action,
	(SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
		'Title',s->>'title','Type',s->>'type','Priority',s->>'priority',
		'Status',coalesce(s->>'column_name',col.name),'StatusID',s->>'column_id',
		'Category',coalesce(s->>'column_category',col.category),'Assignee',a.name,'Reporter',r.name,'Release',rel.name,
		'AssigneeID',a.id::text,'Delegate',d.name,'DelegateID',d.id::text,'ReporterID',r.id::text,'Sprint',s->>'sprint_name',
		'Parent',p.key||'-'||par.number,'Start date',s->>'start_date','Due date',s->>'due_date',
		'Points',s->>'points','Flagged',CASE s->>'flagged' WHEN 'true' THEN 'Yes' WHEN 'false' THEN 'No' END,
		'LabelSet',s->>'labels',
		'Labels',(SELECT string_agg(CASE WHEN strpos(name,',')>0 OR strpos(name,'"')>0
			THEN to_json(name)::text ELSE name END,', ' ORDER BY n)
			FROM jsonb_array_elements_text(s->'labels') WITH ORDINALITY AS labels(name,n)),
		'Description','Version '||(s->>'body_version')
	)) ORDER BY ord)
	FROM (VALUES (1,c.before_state),(2,c.after_state)) states(ord,s)
	LEFT JOIN legacy_statuses col ON col.project_id=c.project_id AND col.column_id=(s->>'column_id')::uuid
	LEFT JOIN users a ON a.id=(s->>'assignee_id')::uuid
	LEFT JOIN users r ON r.id=(s->>'reporter_id')::uuid
	LEFT JOIN users d ON d.id=(s->>'delegate_id')::uuid
	LEFT JOIN releases rel ON rel.project_id=c.project_id AND rel.id=(s->>'release_id')::uuid
	LEFT JOIN issues par ON par.project_id=c.project_id AND par.id=(s->>'parent_id')::uuid)
	FROM issue_history c JOIN users u ON u.id=c.actor_id JOIN projects p ON p.id=c.project_id
	WHERE c.project_id=$1 AND c.issue_id=$2 `

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	h.issueActivity(w, r, func(ctx context.Context, tx *change.Tx, page timelinePage) (any, error) {
		out := api.HistoryPage{Page: page.number}
		err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM issue_history WHERE project_id=$1 AND issue_id=$2`, tx.ProjectID, page.issue).Scan(&out.Total)
		if err != nil {
			return nil, err
		}
		out.PageCount = page.count(out.Total)
		rows, err := tx.DB().Query(ctx, historyProjection+page.order, tx.ProjectID, page.issue, page.limit, page.offset)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.HistoryEntry, error) {
			entry := api.HistoryEntry{Changes: []api.HistoryChange{}}
			var states [2]map[string]*string
			err := row.Scan(&entry.Id, &entry.Actor.Id, &entry.Actor.Name, &entry.CreatedAt, &entry.Source, &entry.Action, &states)
			if err != nil {
				return entry, err
			}
			fields := []string{"Title", "Type", "Priority", "Status", "Category", "Assignee", "Delegate", "Reporter", "Parent", "Start date", "Due date", "Points", "Release", "Sprint", "Flagged", "Labels", "Description"}
			if entry.Action == "create" || entry.Action == "duplicate" {
				fields = []string{"Title", "Sprint"}
			}
			for _, field := range fields {
				before, after := states[0][field], states[1][field]
				// Do not hide identity changes between namesakes.
				if before != nil && after != nil && *before == *after && (field == "Assignee" || field == "Delegate" || field == "Reporter" || field == "Status") {
					from, to := states[0][field+"ID"], states[1][field+"ID"]
					if from != nil && to != nil && *from != *to {
						n := 8
						for (*from)[:n] == (*to)[:n] {
							n++
						}
						oldName, newName := *before+" · "+(*from)[:n], *after+" · "+(*to)[:n]
						before, after = &oldName, &newName
					}
				}
				changed := valueOr(before, "") != valueOr(after, "")
				if field == "Labels" {
					// Compare canonical arrays. A comma may be part of a label.
					changed = valueOr(states[0]["LabelSet"], "[]") != valueOr(states[1]["LabelSet"], "[]")
				}
				if changed {
					entry.Changes = append(entry.Changes, api.HistoryChange{Field: field, Before: before, After: after})
				}
			}
			return entry, nil
		})
		return out, err
	})
}
