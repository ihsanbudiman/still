-- name: LiveIssue :one
SELECT * FROM issues WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL;

-- Distinguish a deleted in-project anchor from an unknown reference.
-- name: MoveAnchor :one
SELECT * FROM issues WHERE project_id = $1 AND id = $2;

-- name: ColumnCategory :one
SELECT category FROM columns WHERE project_id = $1 AND id = $2;

-- name: AllocateNumber :one
UPDATE projects SET next_issue_no = next_issue_no + 1 WHERE id = $1 AND next_issue_no <= 9007199254740991
RETURNING (next_issue_no - 1)::bigint AS number;

-- name: InsertIssue :one
INSERT INTO issues (workspace_id, project_id, number, title, description, type, priority,
                    column_id, assignee_id, reporter_id, rank, body, parent_id, start_date, due_date,
                    points, release_id, flagged, done_at, created_at, updated_at, sprint_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
        CASE WHEN sqlc.arg(done)::boolean THEN statement_timestamp() END,
        statement_timestamp(), statement_timestamp(), sqlc.narg(sprint_id)::uuid)
RETURNING *;

-- Scalar changes only need the document version. Preserve the schema
-- order for conversion to Issue without copying either document field.
-- name: UpdateIssue :batchone
UPDATE issues SET column_id = $3, rank = CASE WHEN sqlc.arg(moving)::boolean THEN $4 ELSE rank END,
    title = $5, type = $6, priority = $7,
    assignee_id = $8, reporter_id = $9, parent_id = $10, start_date = $11,
    due_date = $12, points = $13, release_id = $14, flagged = $15,
    sprint_id = sqlc.narg(sprint_id)::uuid,
    position_version = position_version + CASE WHEN sqlc.arg(moving)::boolean OR sqlc.arg(eligibility_changed)::boolean
        OR column_id IS DISTINCT FROM $3 OR sprint_id IS DISTINCT FROM sqlc.narg(sprint_id)::uuid THEN 1 ELSE 0 END,
    updated_at = statement_timestamp(),
    done_at = CASE WHEN column_id = $3 THEN done_at
                   WHEN sqlc.arg(done)::boolean THEN coalesce(done_at, statement_timestamp()) END
WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL
RETURNING id, workspace_id, project_id, number, title, ''::text AS description, type, priority,
          column_id, assignee_id, reporter_id, rank, position_version, done_at, deleted_at,
          created_at, updated_at, parent_id, NULL::jsonb AS body, body_version, start_date,
          due_date, points, release_id, flagged, deletion_batch_id, sprint_id, delegate_id, agent_rearmed_at;

-- name: UpdateBody :one
UPDATE issues SET body = $3, description = $4, body_version = body_version + 1,
    updated_at = statement_timestamp()
WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL
RETURNING *;

-- Physical ranks cover all columns and soft-deleted issues. Gap
-- maintenance alone does not change position_version.
-- name: LastRank :one
SELECT coalesce(max(rank), 0)::bigint FROM issues WHERE project_id = $1;

-- name: RankBefore :one
SELECT coalesce(max(rank), 0)::bigint FROM issues WHERE project_id = $1 AND rank < $2;

-- name: RebalanceRanks :exec
WITH ordered AS (
    SELECT id, row_number() OVER (ORDER BY rank) * sqlc.arg(gap)::bigint AS new_rank
    FROM issues src WHERE src.project_id = sqlc.arg(project_id)
)
UPDATE issues i SET rank = ordered.new_rank FROM ordered WHERE i.id = ordered.id;

-- name: SetDeletion :many
UPDATE issues SET deletion_batch_id = sqlc.narg(batch_id)::uuid,
    deleted_at = CASE WHEN sqlc.narg(batch_id)::uuid IS NOT NULL THEN statement_timestamp() END,
    updated_at = statement_timestamp(), position_version = position_version + 1
WHERE project_id = sqlc.arg(project_id) AND id = ANY(sqlc.arg(ids)::text[]::uuid[])
RETURNING id, workspace_id, project_id, number, title, ''::text AS description, type, priority,
          column_id, assignee_id, reporter_id, rank, position_version, done_at, deleted_at,
          created_at, updated_at, parent_id, NULL::jsonb AS body, body_version, start_date,
          due_date, points, release_id, flagged, deletion_batch_id, sprint_id, delegate_id, agent_rearmed_at;

-- name: IssuesByID :many
SELECT id, workspace_id, project_id, number, title, ''::text AS description, type, priority,
          column_id, assignee_id, reporter_id, rank, position_version, done_at, deleted_at,
          created_at, updated_at, parent_id, NULL::jsonb AS body, body_version, start_date,
          due_date, points, release_id, flagged, deletion_batch_id, sprint_id, delegate_id, agent_rearmed_at
FROM issues WHERE project_id = sqlc.arg(project_id) AND id = ANY(sqlc.arg(ids)::text[]::uuid[]);
