-- name: ListIssues :many
SELECT sqlc.embed(i), p.key AS project_key, coalesce(u.name, '')::text AS assignee_name
FROM issues i
JOIN projects p ON p.id = i.project_id
LEFT JOIN users u ON u.id = i.assignee_id
WHERE i.project_id = sqlc.arg(project_id) AND i.deleted_at IS NULL
  AND (sqlc.narg(number)::bigint IS NULL OR i.number = sqlc.narg(number))
ORDER BY i.rank;

-- name: LiveIssue :one
SELECT * FROM issues WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL;

-- A displaced/deleted anchor is a retryable conflict, but a reference to
-- a different project is not. Never fetch another project's card data.
-- name: ForeignAnchor :one
SELECT EXISTS (SELECT FROM issues WHERE id = $1 AND project_id <> $2);

-- name: ColumnCategory :one
SELECT category FROM columns WHERE project_id = $1 AND id = $2;

-- name: AllocateNumber :one
UPDATE projects SET next_issue_no = next_issue_no + 1 WHERE id = $1
RETURNING (next_issue_no - 1)::bigint AS number;

-- name: InsertIssue :one
INSERT INTO issues (workspace_id, project_id, number, title, description, type, priority,
                    column_id, assignee_id, reporter_id, rank, done_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
        CASE WHEN sqlc.arg(done)::boolean THEN statement_timestamp() END,
        statement_timestamp(), statement_timestamp())
RETURNING *;

-- name: MoveIssue :one
UPDATE issues SET column_id = $3, rank = $4,
    position_version = position_version + 1, updated_at = statement_timestamp(),
    done_at = CASE WHEN sqlc.arg(done)::boolean THEN coalesce(done_at, statement_timestamp()) END
WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL
RETURNING *;

-- Physical ranks cover all columns and soft-deleted issues. Only a
-- logical move (not gap maintenance) changes position_version.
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

-- name: RecordIssueChange :one
INSERT INTO issue_history (workspace_id, project_id, issue_id, actor_id, source, action,
                           issue_key, title, before_state, after_state, created_at)
SELECT p.workspace_id, p.id, i.id, sqlc.arg(actor_id), sqlc.arg(source), sqlc.arg(action),
       p.key || '-' || i.number, i.title, sqlc.narg(before_state)::jsonb, sqlc.arg(after_state)::jsonb,
       statement_timestamp()
FROM projects p JOIN issues i ON i.project_id = p.id
WHERE p.id = sqlc.arg(project_id) AND i.id = sqlc.arg(issue_id)
RETURNING id;
