package issues

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"still/internal/api"
	"still/internal/change"
)

const sprintSelect = `SELECT id,name,goal,state,version,start_date,end_date,timezone,non_working_days,
    tracking,started_at,baseline_at,completed_at FROM sprints WHERE workspace_id=$1 AND project_id=$2`

func scanSprint(row pgx.Row) (api.Sprint, error) {
	var s api.Sprint
	var start, end pgtype.Date
	err := row.Scan(&s.Id, &s.Name, &s.Goal, &s.State, &s.Version, &start, &end, &s.Timezone, &s.NonWorkingDays,
		&s.Tracking, &s.StartedAt, &s.BaselineAt, &s.CompletedAt)
	s.StartDate, s.EndDate = dateString(start), dateString(end)
	if s.NonWorkingDays == nil {
		s.NonWorkingDays = []int{}
	}
	for _, stamp := range []*time.Time{s.StartedAt, s.BaselineAt, s.CompletedAt} {
		if stamp != nil {
			*stamp = stamp.UTC()
		}
	}
	return s, err
}

// Read in the authorized issue-options snapshot, including closed sprints
// for historical selection. Undated plans follow the scheduled ones.
func sprintDirectory(ctx context.Context, tx *change.Tx, projectID string) ([]api.Sprint, error) {
	rows, err := tx.DB().Query(ctx, sprintSelect+`
        ORDER BY CASE state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END,
        CASE WHEN state='planned' THEN start_date END NULLS LAST,completed_at DESC,lower(name),id`,
		tx.Actor.WorkspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Sprint, error) { return scanSprint(row) })
}

func configuredSprint(ctx context.Context, tx *change.Tx, id string) (api.Sprint, error) {
	if !change.ValidID(id) {
		return api.Sprint{}, change.NotFound
	}
	return scanSprint(tx.DB().QueryRow(ctx, sprintSelect+" AND id=$3", tx.Actor.WorkspaceID, tx.ProjectID, id))
}

func checkSprintReplay(ctx context.Context, tx *change.Tx, body json.RawMessage) error {
	var saved api.Sprint
	if err := json.Unmarshal(body, &saved); err != nil {
		return err
	}
	_, err := configuredSprint(ctx, tx, saved.Id)
	return err
}
