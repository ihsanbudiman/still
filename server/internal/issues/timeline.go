package issues

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
)

// Timeline is project-wide. A board filter, list page or open panel never
// changes the date range or the set of children included in epic progress.
func (h handler) timeline(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		if r.URL.RawQuery != "" {
			return nil, change.Invalid("Timeline does not accept query parameters.")
		}
		result := api.Timeline{ProjectId: project}
		err = tx.DB().QueryRow(ctx, "SELECT revision FROM projects WHERE workspace_id=$1 AND id=$2", tx.Actor.WorkspaceID, project).Scan(&result.Revision)
		if err != nil {
			return nil, err
		}
		result.Issues, err = timelineIssues(ctx, tx, project)
		if err != nil {
			return nil, err
		}
		rows, err := tx.DB().Query(ctx, `SELECT id,name,state,to_char(start_date,'YYYY-MM-DD'),to_char(end_date,'YYYY-MM-DD'),timezone
     FROM sprints WHERE workspace_id=$1 AND project_id=$2
     ORDER BY start_date NULLS LAST,end_date,lower(name),id`, tx.Actor.WorkspaceID, project)
		if err != nil {
			return nil, err
		}
		result.Sprints, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.TimelineSprint, error) {
			var s api.TimelineSprint
			err := row.Scan(&s.Id, &s.Name, &s.State, &s.StartDate, &s.EndDate, &s.Timezone)
			return s, err
		})
		return result, err
	})
}

func timelineIssues(ctx context.Context, tx *change.Tx, project string) ([]api.TimelineIssue, error) {
	rows, err := tx.DB().Query(ctx, `SELECT i.id,p.key||'-'||i.number,i.title,i.type,i.parent_id,i.column_id,c.category,
     to_char(i.start_date,'YYYY-MM-DD'),to_char(i.due_date,'YYYY-MM-DD'),coalesce(a.id::text,''),coalesce(a.name,'')
   FROM issues i
   JOIN projects p ON p.workspace_id=i.workspace_id AND p.id=i.project_id
   JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
   LEFT JOIN users a ON a.id=i.assignee_id
   WHERE i.workspace_id=$1 AND i.project_id=$2 AND i.deleted_at IS NULL AND i.type IN ('epic','task','bug','story')
   ORDER BY i.rank`, tx.Actor.WorkspaceID, project)
	if err != nil {
		return nil, err
	}
	type progress struct{ count, done int }
	totals := make(map[string]progress)
	issues, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.TimelineIssue, error) {
		var i api.TimelineIssue
		var person api.Person
		if err := row.Scan(&i.Id, &i.Key, &i.Title, &i.Type, &i.ParentId, &i.ColumnId, &i.Category, &i.StartDate, &i.DueDate, &person.Id, &person.Name); err != nil {
			return i, err
		}
		if person.Id != "" {
			i.Assignee = &person
		}
		if i.ParentId != nil {
			total := totals[*i.ParentId]
			total.count++
			if i.Category == api.Done {
				total.done++
			}
			totals[*i.ParentId] = total
		}
		return i, nil
	})
	if err != nil {
		return nil, err
	}
	for j := range issues {
		total := totals[issues[j].Id]
		issues[j].ChildCount, issues[j].ChildDone = total.count, total.done
	}
	return issues, nil
}
