package issues

import (
	"context"
	"errors"
	"slices"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

// Snapshot the affected IDs and one clock value after locking. Bound the
// metadata and history working sets regardless of subtree or document size.
func transitionColumn(ctx context.Context, tx *change.Tx, prior store.Column, destination string, category api.ColumnCategory) (int, error) {
	params := store.TransitionColumnParams{
		ProjectID: tx.ProjectID, Source: prior.ID, Destination: destination, Done: category == api.Done,
	}
	var ids []string
	err := tx.DB().QueryRow(ctx, `SELECT statement_timestamp(),array_agg(id::text)
		FROM issues WHERE project_id=$1 AND column_id=$2`, tx.ProjectID, prior.ID).Scan(&params.ChangedAt, &ids)
	if err != nil {
		return 0, err
	}
	if len(ids) != 0 && destination == "" {
		return 0, change.Invalid("Choose a destination for all issues, including deleted issues.")
	}
	action := "workflow.reassign"
	if destination == prior.ID {
		action = "workflow.recategorize"
	}
	for group := range slices.Chunk(ids, 64) {
		old, err := tx.Q.IssuesByID(ctx, store.IssuesByIDParams{ProjectID: tx.ProjectID, Ids: group})
		if err != nil {
			return 0, err
		}
		before := make(map[string]*store.Issue, len(old))
		for j := range old {
			before[old[j].ID] = (*store.Issue)(&old[j])
		}
		params.Ids = group
		moved, err := tx.Q.TransitionColumn(ctx, params)
		if err != nil {
			return 0, err
		}
		if len(moved) != len(group) || len(moved) != len(old) {
			return 0, errors.New("incomplete workflow transition")
		}
		events := make([]change.Transition, len(moved))
		for j, row := range moved {
			after := *before[row.ID]
			after.ColumnID, after.PositionVersion = destination, row.PositionVersion
			after.DoneAt, after.UpdatedAt, after.SprintID = row.DoneAt, row.UpdatedAt, row.SprintID
			events[j] = change.Transition{Before: before[row.ID], After: after, PreviousColumn: &prior}
		}
		if err := tx.Record(ctx, "api", action, events...); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
