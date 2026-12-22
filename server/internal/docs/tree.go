package docs

import (
	"context"
	"net/http"
	"strings"

	"still/internal/api"
	"still/internal/change"
)

const maxLevels = 16

// The project lock serializes changes to both sides of the move. Count the
// entire moving subtree, not just its root, against the available depth.
func checkParent(ctx context.Context, tx *change.Tx, id string, parent *string) error {
	if parent == nil {
		return nil
	}
	if !change.ValidID(*parent) {
		return change.NotFound
	}
	var levels, height int
	var cycle bool
	err := tx.DB().QueryRow(ctx, `WITH RECURSIVE ancestors AS (
		SELECT id,parent_id,1 AS level FROM docs WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL
		UNION ALL
		SELECT d.id,d.parent_id,a.level+1 FROM ancestors a JOIN docs d ON d.project_id=$1 AND d.id=a.parent_id
		WHERE d.deleted_at IS NULL AND a.level<$4
	), subtree AS (
		SELECT nullif($3::text,'')::uuid AS id,1 AS level
		UNION ALL
		SELECT d.id,s.level+1 FROM subtree s JOIN docs d ON d.project_id=$1 AND d.parent_id=s.id
		WHERE d.deleted_at IS NULL AND s.level<$4
	)
	SELECT count(*),EXISTS(SELECT FROM ancestors WHERE id=nullif($3::text,'')::uuid),
		(SELECT max(level) FROM subtree) FROM ancestors`, tx.ProjectID, *parent, id, maxLevels).Scan(&levels, &cycle, &height)
	if err != nil {
		return err
	}
	if levels == 0 {
		return change.NotFound
	}
	if cycle {
		return change.Invalid("A page cannot be placed under itself or one of its children.")
	}
	if levels+height > maxLevels {
		return change.Invalid("Pages can be nested up to 16 levels deep.")
	}
	return nil
}

func (h handler) move(w http.ResponseWriter, r *http.Request) {
	var in api.MoveDocInput
	m := change.Mutation{Input: &in, Status: http.StatusOK, Nullable: []string{"expectedParentId", "parentId"}, CheckReplay: replaySummary}
	h.mutate(w, r, m, nil, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		if in.ExpectedParentId != nil && !change.ValidID(*in.ExpectedParentId) {
			return nil, change.Invalid("Provide a valid previous parent.")
		}
		if (d.ParentId == nil) != (in.ExpectedParentId == nil) || d.ParentId != nil && !strings.EqualFold(*d.ParentId, *in.ExpectedParentId) {
			return nil, change.Conflict("stale_parent", "This page has moved. Refresh and try again.")
		}
		if err := checkParent(ctx, tx, d.Id, in.ParentId); err != nil {
			return nil, err
		}
		_, err := tx.DB().Exec(ctx, `UPDATE docs SET parent_id=$3 WHERE project_id=$1 AND id=$2`, tx.ProjectID, d.Id, in.ParentId)
		if err != nil {
			return nil, err
		}
		return live(ctx, tx, d.Id)
	})
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	var in api.ExpectedVersion
	// resolveDoc permits a tombstone only for the matching committed DELETE.
	m := change.Mutation{Input: &in, Status: http.StatusOK}
	h.mutate(w, r, m, &in.ExpectedVersion, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		_, err := tx.DB().Exec(ctx, `UPDATE docs SET parent_id=$3 WHERE project_id=$1 AND parent_id=$2 AND deleted_at IS NULL`,
			tx.ProjectID, d.Id, d.ParentId)
		if err != nil {
			return nil, err
		}
		// Reclaim loose uploads. Images retained by page history, comments
		// or a duplicate still have durable bindings and remain private.
		_, err = tx.DB().Exec(ctx, `UPDATE attachments a SET state='deleting',cleanup_at=statement_timestamp()
           WHERE project_id=$1 AND doc_id=$2 AND state='ready' AND NOT EXISTS(
              SELECT FROM attachment_refs f WHERE f.project_id=a.project_id AND f.attachment_id=a.id)`, tx.ProjectID, d.Id)
		if err != nil {
			return nil, err
		}
		_, err = tx.DB().Exec(ctx, `UPDATE docs SET deleted_at=statement_timestamp() WHERE project_id=$1 AND id=$2`, tx.ProjectID, d.Id)
		return api.BatchResult{AffectedCount: 1}, err
	})
}
