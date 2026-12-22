package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"still/internal/api"
	"still/internal/change"
)

const worklogProjection = `SELECT w.id,w.issue_id,u.id,u.name,w.version,w.minutes,to_char(w.worked_on,'YYYY-MM-DD'),w.note,w.created_at
	FROM worklogs w JOIN users u ON u.id=w.author_id WHERE w.project_id=$1 AND w.deleted_at IS NULL `

func scanWorklog(row pgx.Row) (api.Worklog, error) {
	var w api.Worklog
	err := row.Scan(&w.Id, &w.IssueId, &w.Author.Id, &w.Author.Name, &w.Version, &w.Minutes, &w.WorkedOn, &w.Note, &w.CreatedAt)
	return w, err
}

func (h handler) worklogs(w http.ResponseWriter, r *http.Request) {
	h.readCollaboration(w, r, func(ctx context.Context, tx *change.Tx, id string) (any, error) {
		page, _, err := collaborationPage(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		out := api.WorklogPage{Page: page.number}
		err = tx.DB().QueryRow(ctx, `SELECT count(*),coalesce(sum(minutes),0),
			(SELECT minutes FROM issue_estimates WHERE project_id=$1 AND issue_id=$2)
			FROM worklogs WHERE project_id=$1 AND issue_id=$2 AND deleted_at IS NULL`, tx.ProjectID, id).
			Scan(&out.Total, &out.TotalMinutes, &out.EstimateMinutes)
		if err != nil {
			return nil, err
		}
		out.PageCount = page.count(out.Total)
		rows, err := tx.DB().Query(ctx, worklogProjection+`AND w.issue_id=$2
			ORDER BY w.worked_on DESC,w.created_at DESC,w.id LIMIT $3 OFFSET $4`, tx.ProjectID, id, page.limit, page.offset)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Worklog, error) { return scanWorklog(row) })
		return out, err
	})
}

func validateWorklog(minutes int, workedOn, note string) (pgtype.Date, error) {
	if minutes < 1 || minutes > 525600 || strings.ContainsRune(note, 0) || utf8.RuneCountInString(note) > 2000 {
		return pgtype.Date{}, change.Invalid("Log 1–525600 minutes and a note of up to 2000 characters.")
	}
	return date(&workedOn)
}

type worklogState struct {
	project, issue string
	version        int64
}

func managedWorklog(ctx context.Context, tx *change.Tx, id string, deletion bool) (worklogState, error) {
	var state worklogState
	if !change.ValidID(id) {
		return state, change.NotFound
	}
	var author string
	var deleted bool
	err := tx.DB().QueryRow(ctx, `SELECT w.project_id,w.issue_id,w.version,w.author_id,w.deleted_at IS NOT NULL
		FROM worklogs w JOIN issues i ON i.project_id=w.project_id AND i.id=w.issue_id AND i.deleted_at IS NULL
		WHERE w.workspace_id=$1 AND w.id=$2`, tx.Actor.WorkspaceID, id).
		Scan(&state.project, &state.issue, &state.version, &author, &deleted)
	if err != nil {
		return state, err
	}
	if tx.ProjectID != "" && state.project != tx.ProjectID {
		return state, change.NotFound
	}
	if deleted {
		if !deletion {
			return state, change.NotFound
		}
		if err := resolveTombstone(ctx, tx, state.project); err != nil {
			return state, err
		}
	}
	if author != tx.Actor.UserID {
		err = tx.Check(ctx, state.project, "workspace.admin")
	}
	return state, err
}

func saveWorklogActivity(ctx context.Context, tx *change.Tx, issue, id, action string) (api.Worklog, error) {
	if err := notifyWatchers(ctx, tx, issue, action, "worklog"); err != nil {
		return api.Worklog{}, err
	}
	return scanWorklog(tx.DB().QueryRow(ctx, worklogProjection+`AND w.id=$2`, tx.ProjectID, id))
}

func (h handler) createWorklog(w http.ResponseWriter, r *http.Request) {
	var in api.CreateWorklogInput
	issue := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusCreated, Permission: "worklog.write", Resolve: resolveIssue(issue),
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			var saved api.Worklog
			if err := json.Unmarshal(data, &saved); err != nil {
				return err
			}
			_, err := managedWorklog(ctx, tx, saved.Id, false)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := requireLive(ctx, tx, []string{issue}); err != nil {
				return nil, err
			}
			day, err := validateWorklog(in.Minutes, in.WorkedOn, in.Note)
			if err != nil {
				return nil, err
			}
			var id string
			err = tx.DB().QueryRow(ctx, `INSERT INTO worklogs(workspace_id,project_id,issue_id,author_id,minutes,worked_on,note)
				VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, tx.Actor.WorkspaceID, tx.ProjectID, issue, tx.Actor.UserID, in.Minutes, day, in.Note).Scan(&id)
			if err != nil {
				return nil, err
			}
			return saveWorklogActivity(ctx, tx, issue, id, "worklog.create")
		},
	})
}

func (h handler) editWorklog(w http.ResponseWriter, r *http.Request) {
	var in api.EditWorklogInput
	h.changeWorklog(w, r, &in, &in.ExpectedVersion, &in)
}

func (h handler) removeWorklog(w http.ResponseWriter, r *http.Request) {
	var in api.ExpectedVersion
	h.changeWorklog(w, r, &in, &in.ExpectedVersion, nil)
}

func (h handler) changeWorklog(w http.ResponseWriter, r *http.Request, input any, expected *int64, edit *api.EditWorklogInput) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: input, Status: http.StatusOK, Permission: "worklog.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			state, err := managedWorklog(ctx, tx, id, edit == nil)
			return state.project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := managedWorklog(ctx, tx, id, edit == nil)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			state, err := managedWorklog(ctx, tx, id, false)
			if err != nil {
				return nil, err
			}
			if *expected < 1 {
				return nil, change.Invalid("Provide the current worklog version.")
			}
			if *expected != state.version {
				return nil, change.Conflict("stale_worklog", "This worklog has changed. Refresh and try again.")
			}
			if edit == nil {
				_, err := tx.DB().Exec(ctx, `UPDATE worklogs SET deleted_at=statement_timestamp(),version=version+1 WHERE project_id=$1 AND id=$2`, tx.ProjectID, id)
				if err != nil {
					return nil, err
				}
				return api.BatchResult{AffectedCount: 1}, notifyWatchers(ctx, tx, state.issue, "worklog.delete", "worklog")
			}
			day, err := validateWorklog(edit.Minutes, edit.WorkedOn, edit.Note)
			if err != nil {
				return nil, err
			}
			_, err = tx.DB().Exec(ctx, `UPDATE worklogs SET minutes=$3,worked_on=$4,note=$5,version=version+1 WHERE project_id=$1 AND id=$2`,
				tx.ProjectID, id, edit.Minutes, day, edit.Note)
			if err != nil {
				return nil, err
			}
			return saveWorklogActivity(ctx, tx, state.issue, id, "worklog.edit")
		},
	})
}

func (h handler) setEstimate(w http.ResponseWriter, r *http.Request) {
	var in api.EstimateInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Nullable: []string{"expected", "minutes"}, Status: http.StatusOK, Permission: "worklog.write", Resolve: resolveIssue(id),
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			return requireLive(ctx, tx, []string{id})
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return nil, err
			}
			for _, n := range []*int{in.Expected, in.Minutes} {
				if n != nil && (*n < 0 || *n > 5256000) {
					return nil, change.Invalid("Estimate 0–5256000 minutes or clear the estimate.")
				}
			}
			// Absence is distinct from zero. Compare under the same project lock
			// used for all changes, including the initial insert and a clear.
			var current *int
			err := tx.DB().QueryRow(ctx, `SELECT (SELECT minutes FROM issue_estimates WHERE project_id=$1 AND issue_id=$2)`, tx.ProjectID, id).Scan(&current)
			if err != nil {
				return nil, err
			}
			if valueOr(current, -1) != valueOr(in.Expected, -1) {
				return nil, change.Conflict("stale_estimate", "This estimate has changed. Refresh and try again.")
			}
			if valueOr(current, -1) == valueOr(in.Minutes, -1) {
				return api.BatchResult{}, nil
			}
			if in.Minutes == nil {
				_, err = tx.DB().Exec(ctx, `DELETE FROM issue_estimates WHERE project_id=$1 AND issue_id=$2`, tx.ProjectID, id)
			} else {
				_, err = tx.DB().Exec(ctx, `INSERT INTO issue_estimates(project_id,issue_id,minutes) VALUES ($1,$2,$3)
					ON CONFLICT (project_id,issue_id) DO UPDATE SET minutes=excluded.minutes`, tx.ProjectID, id, *in.Minutes)
			}
			if err != nil {
				return nil, err
			}
			return api.BatchResult{AffectedCount: 1}, notifyWatchers(ctx, tx, id, "estimate.set", "estimate")
		},
	})
}
