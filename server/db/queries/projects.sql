-- name: VisibleProjects :many
SELECT p.id, p.key, p.name, p.color, p.lead_id, p.visibility, p.revision, u.name AS lead_name, b.id AS default_board_id
FROM projects p
JOIN users u ON u.id = p.lead_id
JOIN boards b ON b.project_id = p.id AND b.is_default
WHERE p.workspace_id = sqlc.arg(workspace_id)
  AND (sqlc.narg(project_id)::uuid IS NULL OR p.id = sqlc.narg(project_id))
  AND (p.visibility = 'workspace' OR EXISTS (
      SELECT 1 FROM project_access a WHERE a.project_id = p.id AND a.user_id = sqlc.arg(user_id)
  ))
ORDER BY p.name, p.key;

-- name: ProjectID :one
SELECT id FROM projects WHERE workspace_id = $1 AND key = $2;

-- name: LockProject :one
SELECT id FROM projects WHERE workspace_id = $1 AND id = $2 FOR NO KEY UPDATE;

-- Exclude removed resources during lookup. Recheck the live issue in
-- a fresh statement once the project lock is held.
-- name: IssueProject :one
SELECT p.id
FROM projects p JOIN issues i ON i.project_id = p.id
WHERE p.workspace_id = $1 AND i.id = $2 AND i.deleted_at IS NULL;

-- name: CreateProject :one
INSERT INTO projects (workspace_id, key, name, lead_id, visibility)
SELECT m.workspace_id, sqlc.arg(key), sqlc.arg(name), m.user_id, sqlc.arg(visibility)
FROM memberships m JOIN users u ON u.id = m.user_id AND u.kind = 'person'
WHERE m.workspace_id = sqlc.arg(workspace_id) AND m.user_id = sqlc.arg(lead_id) AND m.active
RETURNING id;

-- name: GrantProject :exec
INSERT INTO project_access (workspace_id, project_id, user_id) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: CreateDefaultBoard :exec
INSERT INTO boards (project_id, name, kind, is_default) VALUES ($1, 'Board', 'flow', true);

-- name: CreateInitialColumns :exec
INSERT INTO columns (project_id, name, category, color, position) VALUES
    ($1, 'To do',       'todo',   '#697586', 0),
    ($1, 'In progress', 'active', '#4079D4', 1),
    ($1, 'In review',   'active', '#8953C1', 2),
    ($1, 'Done',        'done',   '#258368', 3);

-- name: GetBoard :one
SELECT b.* FROM boards b JOIN projects p ON p.id = b.project_id
WHERE p.workspace_id = $1 AND b.id = $2;

-- name: Columns :many
SELECT * FROM columns WHERE project_id = $1 ORDER BY position;

-- The people who can be an assignee, reporter or lead. Agents never can.
-- name: ProjectPeople :many
SELECT u.id, u.name
FROM projects p
JOIN memberships m ON m.workspace_id = p.workspace_id AND m.active
JOIN role_permissions rp ON rp.role = m.role AND rp.permission = 'project.read'
JOIN users u ON u.id = m.user_id AND u.kind = 'person'
WHERE p.id = sqlc.arg(project_id)
  AND (sqlc.narg(user_id)::uuid IS NULL OR u.id = sqlc.narg(user_id))
  AND (p.visibility = 'workspace' OR EXISTS (
      SELECT 1 FROM project_access a WHERE a.project_id = p.id AND a.user_id = m.user_id
  ))
ORDER BY u.name, u.id;

-- name: AdvanceRevision :exec
UPDATE projects SET revision = revision + 1 WHERE id = $1;
