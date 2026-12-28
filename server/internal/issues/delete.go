package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

// No ordinary request can resolve a tombstone. A committed delete may
// resolve just its own target, subject to fresh authorization in Write.
func resolveTombstone(ctx context.Context, tx *change.Tx, project string) error {
	ok, err := tx.DeleteReplay(ctx, project)
	if err != nil {
		return err
	}
	if !ok {
		return change.NotFound
	}
	return nil
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusOK, Permission: "issue.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			var project string
			var deleted bool
			err := tx.DB().QueryRow(ctx, `SELECT project_id,deleted_at IS NOT NULL FROM issues WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id).Scan(&project, &deleted)
			if err == nil && deleted {
				err = resolveTombstone(ctx, tx, project)
			}
			return project, err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			return deleteIssues(ctx, tx, []string{id}, "api")
		},
	})
}

func deleteIssues(ctx context.Context, tx *change.Tx, roots []string, source string) (any, error) {
	if err := requireLive(ctx, tx, roots); err != nil {
		return nil, err
	}
	var batch string
	err := tx.DB().QueryRow(ctx, `INSERT INTO delete_batches(workspace_id,project_id,actor_id) VALUES ($1,$2,$3) RETURNING id`, tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID).Scan(&batch)
	if err != nil {
		return nil, err
	}
	// UNION, not UNION ALL: a child can be selected alongside an ancestor.
	var ids []string
	err = tx.DB().QueryRow(ctx, `WITH RECURSIVE tree(id) AS (
		SELECT id FROM issues WHERE project_id=$1 AND id=ANY($2::text[]::uuid[]) AND deleted_at IS NULL
		UNION
		SELECT c.id FROM tree t JOIN issues c ON c.project_id=$1 AND c.parent_id=t.id WHERE c.deleted_at IS NULL
	), members AS (
		INSERT INTO delete_batch_issues(project_id,batch_id,issue_id) SELECT $1,$3,id FROM tree RETURNING issue_id
	) SELECT array_agg(issue_id::text) FROM members`, tx.ProjectID, roots, batch).Scan(&ids)
	if err != nil {
		return nil, err
	}
	if err := setDeletion(ctx, tx, ids, &batch, source, "delete"); err != nil {
		return nil, err
	}
	// Nobody could see or stop an agent that keeps working on a deleted issue.
	if err := agents.StopIssues(ctx, tx, ids); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: len(ids), BatchId: &batch}, nil
}

func (h handler) restore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusOK, Permission: "issue.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			var project string
			err := tx.DB().QueryRow(ctx, `SELECT project_id FROM delete_batches WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id).Scan(&project)
			return project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			var present bool
			err := tx.DB().QueryRow(ctx, `SELECT bool_and(i.deleted_at IS NULL) FROM delete_batch_issues m
				JOIN issues i ON i.project_id=m.project_id AND i.id=m.issue_id WHERE m.project_id=$1 AND m.batch_id=$2`, tx.ProjectID, id).Scan(&present)
			if err == nil && !present {
				return change.NotFound
			}
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) { return restore(ctx, tx, id) },
	})
}

func restore(ctx context.Context, tx *change.Tx, batch string) (any, error) {
	tag, err := tx.DB().Exec(ctx, `UPDATE delete_batches SET restored_by=$3,restored_at=statement_timestamp()
		WHERE project_id=$1 AND id=$2 AND restored_at IS NULL`, tx.ProjectID, batch, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, change.Conflict("already_restored", "This deletion has already been undone.")
	}
	var ids []string
	var intact bool
	err = tx.DB().QueryRow(ctx, `SELECT array_agg(i.id::text),bool_and(i.deleted_at IS NOT NULL AND i.deletion_batch_id IS NOT DISTINCT FROM m.batch_id)
		FROM delete_batch_issues m JOIN issues i ON i.project_id=m.project_id AND i.id=m.issue_id
		WHERE m.project_id=$1 AND m.batch_id=$2`, tx.ProjectID, batch).Scan(&ids, &intact)
	if err != nil {
		return nil, err
	}
	if !intact {
		return nil, change.Conflict("batch_changed", "The deleted issues have changed. Refresh and try again.")
	}
	var blocked bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM issues i JOIN issues p ON p.project_id=i.project_id AND p.id=i.parent_id
		WHERE i.project_id=$1 AND i.id=ANY($2::text[]::uuid[]) AND p.deleted_at IS NOT NULL AND NOT p.id=ANY($2::text[]::uuid[]))`, tx.ProjectID, ids).Scan(&blocked)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, change.Conflict("parent_unavailable", "Restore the deleted parent first, then try again.")
	}
	if err := setDeletion(ctx, tx, ids, nil, "api", "restore"); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: len(ids), BatchId: &batch}, nil
}

// Keep the working set bounded even when a single epic contains thousands of
// documents. All chunks share the same lock, transaction and revision.
func setDeletion(ctx context.Context, tx *change.Tx, ids []string, batch *string, source, action string) error {
	for group := range slices.Chunk(ids, 64) {
		old, err := tx.Q.IssuesByID(ctx, store.IssuesByIDParams{ProjectID: tx.ProjectID, Ids: group})
		if err != nil {
			return err
		}
		before := make(map[string]*store.Issue, len(old))
		for j := range old {
			before[old[j].ID] = (*store.Issue)(&old[j])
		}
		rows, err := tx.Q.SetDeletion(ctx, store.SetDeletionParams{ProjectID: tx.ProjectID, Ids: group, BatchID: batch})
		if err != nil {
			return err
		}
		if len(rows) != len(group) || len(rows) != len(old) {
			return change.NotFound
		}
		events := make([]change.Transition, len(rows))
		for j, i := range rows {
			events[j] = change.Transition{Before: before[i.ID], After: store.Issue(i)}
		}
		if err := tx.Record(ctx, source, action, events...); err != nil {
			return err
		}
	}
	return nil
}
