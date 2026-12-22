-- name: ColumnImpact :one
SELECT p.workflow_version, p.revision,
    count(i.id) FILTER (WHERE i.deleted_at IS NULL) AS live_count,
    count(i.id) FILTER (WHERE i.deleted_at IS NOT NULL) AS deleted_count
FROM columns c JOIN projects p ON p.id=c.project_id
LEFT JOIN issues i ON i.project_id=c.project_id AND i.column_id=c.id
WHERE c.project_id=$1 AND c.id=$2 GROUP BY p.id;

-- name: WorkflowVersions :one
SELECT workflow_version,revision FROM projects WHERE id=$1;

-- name: AdvanceWorkflow :exec
UPDATE projects SET workflow_version=workflow_version+1 WHERE id=$1;

-- name: OrderColumns :exec
UPDATE columns c SET position=src.pos-1
FROM unnest(sqlc.arg(ids)::text[]) WITH ORDINALITY AS src(id,pos)
WHERE c.project_id=sqlc.arg(project_id) AND c.id=src.id::uuid AND c.position<>src.pos-1;

-- Include tombstones. Only placement metadata changes; the project-wide
-- rank, document, hierarchy and deletion batch are left alone.
-- name: TransitionColumn :many
UPDATE issues SET column_id=sqlc.arg(destination)::uuid,
    position_version=position_version+1, updated_at=sqlc.arg(changed_at),
    sprint_id=CASE WHEN NOT sqlc.arg(done)::boolean AND EXISTS (
        SELECT 1 FROM sprints s WHERE s.project_id=issues.project_id AND s.id=issues.sprint_id AND s.state='completed'
    ) THEN NULL ELSE sprint_id END,
    done_at=CASE WHEN sqlc.arg(done)::boolean THEN coalesce(done_at,sqlc.arg(changed_at)) END
WHERE issues.project_id=sqlc.arg(project_id) AND issues.column_id=sqlc.arg(source)::uuid
    AND issues.id=ANY(sqlc.arg(ids)::text[]::uuid[])
RETURNING issues.id,position_version,updated_at,done_at,sprint_id;
