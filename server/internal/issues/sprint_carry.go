package issues

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

// Snapshot only IDs upfront under the lock. Deleting a plan releases all
// references; closing retains live done cards. Tombstones always detach
// without changing their original deletion batch, rank or completion time.
func transferSprint(ctx context.Context, tx *change.Tx, before api.Sprint, destination *string, now time.Time) (int, error) {
	deleting := before.State == api.SprintPlanned
	action := "sprint.complete"
	if deleting {
		action = "sprint.delete"
	}
	var ids []string
	err := tx.DB().QueryRow(ctx, `SELECT array_agg(i.id::text) FROM issues i
        JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
        WHERE i.project_id=$1 AND i.sprint_id=$2 AND ($3 OR i.deleted_at IS NOT NULL OR c.category<>'done')`,
		tx.ProjectID, before.Id, deleting).Scan(&ids)
	if err != nil {
		return 0, err
	}
	for group := range slices.Chunk(ids, 64) {
		old, err := tx.Q.IssuesByID(ctx, store.IssuesByIDParams{ProjectID: tx.ProjectID, Ids: group})
		if err != nil {
			return 0, err
		}
		tag, err := tx.DB().Exec(ctx, `UPDATE issues SET sprint_id=CASE WHEN deleted_at IS NULL THEN $3::uuid END,
            position_version=position_version+1,updated_at=$4
            WHERE project_id=$1 AND sprint_id=$2 AND id=ANY($5::text[]::uuid[])`, tx.ProjectID, before.Id, destination, now, group)
		if err != nil {
			return 0, err
		}
		if len(old) != len(group) || tag.RowsAffected() != int64(len(group)) {
			return 0, errors.New("incomplete sprint transfer")
		}
		events := make([]change.Transition, len(group))
		for j := range old {
			prior := (*store.Issue)(&old[j])
			next := *prior
			next.SprintID = destination
			if next.DeletedAt.Valid {
				next.SprintID = nil
			}
			next.PositionVersion++
			next.UpdatedAt = pgtype.Timestamptz{Time: now, Valid: true}
			events[j] = change.Transition{Before: prior, After: next}
		}
		if err := tx.Record(ctx, "api", action, events...); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
