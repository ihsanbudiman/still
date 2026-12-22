package issues

import (
	"context"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// Callers authorize the project first. Resolve all labels in this snapshot;
// a saved target ID alone must never make a scope eligible for cards.
func boardDirectory(ctx context.Context, tx *change.Tx, projectID string) ([]api.BoardSummary, int64, error) {
	rows, err := tx.DB().Query(ctx, `SELECT b.id,b.name,b.kind,b.is_default,b.version,p.workflow_version,
		b.scope_kind,b.scope_type,b.scope_epic_id,b.scope_assignee_id,b.scope_label_id,
		coalesce(p.key||'-'||e.number||' '||e.title,a.name,l.name),
		CASE WHEN e.id IS NOT NULL THEN jsonb_build_object('id',e.id,'key',p.key||'-'||e.number,
			'title',e.title,'type',e.type,'columnId',e.column_id,'assignee',
			CASE WHEN ea.id IS NOT NULL THEN jsonb_build_object('id',ea.id,'name',ea.name) END) END
		FROM boards b JOIN projects p ON p.id=b.project_id
		LEFT JOIN issues e ON e.project_id=p.id AND e.id=b.scope_epic_id AND e.type='epic' AND e.deleted_at IS NULL
		LEFT JOIN users ea ON ea.id=e.assignee_id
		LEFT JOIN labels l ON l.project_id=p.id AND l.id=b.scope_label_id
		LEFT JOIN memberships m ON m.workspace_id=p.workspace_id AND m.user_id=b.scope_assignee_id AND m.active
		LEFT JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
		LEFT JOIN users a ON a.id=m.user_id AND rp.role IS NOT NULL AND (p.visibility='workspace' OR EXISTS (
			SELECT FROM project_access pa WHERE pa.project_id=p.id AND pa.user_id=m.user_id))
		WHERE p.id=$1 AND p.workspace_id=$2 ORDER BY b.is_default DESC,lower(b.name),b.id`, projectID, tx.Actor.WorkspaceID)
	if err != nil {
		return nil, 0, err
	}
	var version int64
	boards, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.BoardSummary, error) {
		var b api.BoardSummary
		s := &b.Scope
		err := row.Scan(&b.Id, &b.Name, &b.Kind, &b.IsDefault, &b.Version, &version,
			&s.Kind, &s.Type, &s.EpicId, &s.AssigneeId, &s.LabelId, &b.ScopeLabel, &b.ScopeEpic)
		b.ScopeAvailable = s.Kind == api.ScopeAll || s.Kind == api.ScopeType || b.ScopeLabel != nil
		return b, err
	})
	return boards, version, err
}
