-- stacked_base is set when that session's code started from the branch of
-- another issue's session, rather than from the project's base branch.
-- name: LatestIssueSessionBranches :many
SELECT DISTINCT ON (r.repository_id)
    r.repository_id,
    r.full_name,
    r.branch::text AS branch,
    (CASE WHEN EXISTS (
        SELECT 1 FROM agent_session_repositories b
        JOIN agent_sessions bs ON bs.project_id = b.project_id AND bs.id = b.session_id
        WHERE b.project_id = r.project_id AND b.repository_id = r.repository_id
          AND b.branch = r.base_branch AND bs.issue_id <> s.issue_id
    ) THEN r.base_branch ELSE '' END)::text AS stacked_base
FROM agent_session_repositories r
JOIN agent_sessions s ON s.project_id = r.project_id AND s.id = r.session_id
WHERE s.project_id = $1
  AND s.issue_id = $2
  AND s.id <> $3
  AND s.role = 'worker'
  AND r.branch IS NOT NULL
  AND r.branch <> ''
ORDER BY r.repository_id, s.created_at DESC, s.id DESC;

-- name: ListAgentSessionRepositories :many
SELECT repository_id, full_name, dir_name, base_branch, base_commit, notes,
       coalesce(pull_url, '')::text AS pull_url,
       coalesce(branch, '')::text AS branch
FROM agent_session_repositories
WHERE project_id = $1 AND session_id = $2
ORDER BY position;

-- name: SetAgentSessionRepositoryBranch :exec
UPDATE agent_session_repositories
SET branch = $4
WHERE project_id = $1 AND session_id = $2 AND repository_id = $3;

-- name: InsertAgentSessionToken :one
INSERT INTO agent_session_tokens (workspace_id, project_id, issue_id, session_id, user_id, hash, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, created_at, expires_at;

-- name: AuthenticateAgentSessionToken :one
SELECT t.id, t.workspace_id, t.project_id, t.issue_id, t.session_id, t.user_id,
       (p.key || '-' || i.number)::text AS issue_key,
       (t.revoked_at IS NULL AND t.expires_at > statement_timestamp())::boolean AS token_live,
       (s.finished_at IS NULL AND i.deleted_at IS NULL)::boolean AS session_live,
       m.role, m.active, w.require_totp,
       EXISTS(SELECT FROM totp_factors f WHERE f.workspace_id = m.workspace_id AND f.user_id = m.user_id)::boolean AS has_factor
FROM agent_session_tokens t
JOIN agent_sessions s ON s.project_id = t.project_id AND s.id = t.session_id
JOIN issues i ON i.project_id = t.project_id AND i.id = t.issue_id
JOIN projects p ON p.id = t.project_id
JOIN memberships m ON m.workspace_id = t.workspace_id AND m.user_id = t.user_id
JOIN workspaces w ON w.id = t.workspace_id
WHERE t.hash = $1;

-- name: CheckAgentSessionTokenLive :one
SELECT EXISTS (
    SELECT FROM agent_session_tokens t
    JOIN agent_sessions s ON s.project_id = t.project_id AND s.id = t.session_id
    JOIN issues i ON i.project_id = t.project_id AND i.id = t.issue_id
    WHERE t.workspace_id = $1
      AND t.user_id = $2
      AND t.id = $3
      AND t.revoked_at IS NULL
      AND t.expires_at > statement_timestamp()
      AND s.finished_at IS NULL
      AND i.deleted_at IS NULL
)::boolean;

-- name: RevokeAgentSessionTokens :exec
UPDATE agent_session_tokens
SET revoked_at = statement_timestamp()
WHERE session_id = $1 AND revoked_at IS NULL;

-- name: SweepExpiredAgentSessionTokens :exec
DELETE FROM agent_session_tokens
WHERE expires_at < statement_timestamp() - interval '7 days'
   OR (revoked_at IS NOT NULL AND revoked_at < statement_timestamp() - interval '7 days');

-- name: ListEnabledAutoPickupProjects :many
SELECT project_id, workspace_id, enabled_by, agent_id, column_id,
       in_progress_column_id, review_column_id, done_column_id,
       reviewer_agent_id, blocker_mode, max_review_rounds, merge_on_approve
FROM project_agent_auto_pickup
WHERE enabled
ORDER BY workspace_id, project_id;

-- A link is stored once, from the issue that blocks to the one it blocks. An issue
-- that ever had a session is left alone, so a failure is never repeated by itself.
-- name: ListEligibleAutoPickupIssues :many
SELECT i.id,
    (SELECT count(*) FROM issue_links l
        JOIN issues b ON b.project_id = l.project_id AND b.id = l.source_id AND b.deleted_at IS NULL
        WHERE l.project_id = i.project_id AND l.target_id = i.id AND l.kind = 'blocks' AND l.deleted_at IS NULL
    ) AS blockers
FROM issues i
WHERE i.project_id = sqlc.arg(project_id)
  AND i.deleted_at IS NULL
  AND i.column_id = sqlc.arg(column_id)::uuid
  AND i.type <> 'epic'
  AND NOT EXISTS (
      SELECT 1 FROM agent_sessions s
      WHERE s.project_id = i.project_id AND s.issue_id = i.id
  )
  AND NOT EXISTS (
      SELECT 1
      FROM issue_links l
      JOIN issues b ON b.project_id = l.project_id AND b.id = l.source_id AND b.deleted_at IS NULL
      JOIN columns bc ON bc.project_id = b.project_id AND bc.id = b.column_id
      WHERE l.project_id = i.project_id
        AND l.target_id = i.id
        AND l.kind = 'blocks'
        AND l.deleted_at IS NULL
        AND bc.category <> 'done'
        AND (
            sqlc.arg(blocker_mode)::text = 'done_column'
            OR NOT coalesce((
                SELECT ls.state = 'done' AND (ls.review_verdict IS NULL OR ls.review_verdict = 'approved')
                FROM agent_sessions ls
                WHERE ls.project_id = b.project_id AND ls.issue_id = b.id
                ORDER BY ls.created_at DESC, ls.id DESC
                LIMIT 1
            ), false)
        )
  )
ORDER BY i.rank, i.created_at, i.id
LIMIT sqlc.arg(slots)::integer;

-- Issues in the review column whose latest session is a finished worker session
-- and that have not exhausted max_review_rounds.
-- name: ListEligibleReviewPickupIssues :many
SELECT i.id,
    (SELECT count(*)::integer FROM agent_sessions rs
        WHERE rs.project_id = i.project_id AND rs.issue_id = i.id AND rs.role = 'review' AND rs.state = 'done'
    ) AS prior_reviews
FROM issues i
JOIN LATERAL (
    SELECT s.role, s.state FROM agent_sessions s
    WHERE s.project_id = i.project_id AND s.issue_id = i.id
    ORDER BY s.created_at DESC, s.id DESC
    LIMIT 1
) latest ON latest.role = 'worker' AND latest.state = 'done'
WHERE i.project_id = sqlc.arg(project_id)
  AND i.deleted_at IS NULL
  AND i.column_id = sqlc.arg(review_column_id)::uuid
  AND i.type <> 'epic'
  AND NOT EXISTS (
      SELECT 1 FROM agent_sessions u
      WHERE u.project_id = i.project_id AND u.issue_id = i.id AND u.state IN ('queued', 'working', 'needs_reply')
  )
  AND (
      SELECT count(*) FROM agent_sessions rs
      WHERE rs.project_id = i.project_id AND rs.issue_id = i.id AND rs.role = 'review' AND rs.state = 'done'
  ) < sqlc.arg(max_review_rounds)::integer
ORDER BY i.rank, i.created_at, i.id
LIMIT sqlc.arg(slots)::integer;

-- Issues sent back to in-progress by a reviewer that still have review rounds left.
-- name: ListEligibleReworkPickupIssues :many
SELECT i.id, latest.review_round::integer AS review_round
FROM issues i
JOIN LATERAL (
    SELECT s.role, s.state, s.review_verdict, s.review_round FROM agent_sessions s
    WHERE s.project_id = i.project_id AND s.issue_id = i.id
    ORDER BY s.created_at DESC, s.id DESC
    LIMIT 1
) latest ON latest.role = 'review' AND latest.state = 'done' AND latest.review_verdict = 'changes_requested'
WHERE i.project_id = sqlc.arg(project_id)
  AND i.deleted_at IS NULL
  AND i.column_id = sqlc.arg(in_progress_column_id)::uuid
  AND i.type <> 'epic'
  AND latest.review_round < sqlc.arg(max_review_rounds)::integer
  AND NOT EXISTS (
      SELECT 1 FROM agent_sessions u
      WHERE u.project_id = i.project_id AND u.issue_id = i.id AND u.state IN ('queued', 'working', 'needs_reply')
  )
ORDER BY i.rank, i.created_at, i.id
LIMIT sqlc.arg(slots)::integer;

-- Pages that people linked come before those that only mention the issue.
-- name: ListIssueLinkedDocs :many
SELECT d.id, d.title, v.body, v.plain_text
FROM docs d
JOIN doc_versions v ON v.project_id = d.project_id AND v.doc_id = d.id AND v.version = d.version
JOIN (
    SELECT r.doc_id, bool_or(r.origin = 'manual') AS manual FROM doc_issue_refs r
    WHERE r.project_id = sqlc.arg(project_id) AND r.issue_id = sqlc.arg(issue_id)
    GROUP BY r.doc_id
) refs ON refs.doc_id = d.id
WHERE d.project_id = sqlc.arg(project_id) AND d.deleted_at IS NULL
ORDER BY refs.manual DESC, lower(d.title), d.id
LIMIT sqlc.arg(max_docs)::integer;

-- name: ListIssueBlockers :many
SELECT b.id, (p.key || '-' || b.number)::text AS issue_key, b.title, c.name AS column_name, c.category,
    coalesce((
        SELECT s.state FROM agent_sessions s
        WHERE s.project_id = b.project_id AND s.issue_id = b.id
        ORDER BY s.created_at DESC, s.id DESC
        LIMIT 1
    ), '')::text AS session_state,
    coalesce((
        SELECT s.role = 'review' AND s.state = 'done' AND s.review_verdict = 'approved'
        FROM agent_sessions s
        WHERE s.project_id = b.project_id AND s.issue_id = b.id
        ORDER BY s.created_at DESC, s.id DESC
        LIMIT 1
    ), false)::boolean AS review_approved,
    coalesce((
        SELECT s.review_verdict FROM agent_sessions s
        WHERE s.project_id = b.project_id AND s.issue_id = b.id
        ORDER BY s.created_at DESC, s.id DESC
        LIMIT 1
    ), '')::text AS review_verdict
FROM issue_links l
JOIN issues b ON b.project_id = l.project_id AND b.id = l.source_id AND b.deleted_at IS NULL
JOIN columns c ON c.project_id = b.project_id AND c.id = b.column_id
JOIN projects p ON p.id = b.project_id
WHERE l.project_id = sqlc.arg(project_id)
  AND l.target_id = sqlc.arg(issue_id)
  AND l.kind = 'blocks'
  AND l.deleted_at IS NULL
ORDER BY b.number, b.id;

-- Only what the latest finished worker session of each blocker published. A repository
-- that it did not change has no pull request, so there is nothing to build on.
-- name: ListBlockerSessionBranches :many
SELECT b.id AS issue_id, r.repository_id, r.full_name, r.branch::text AS branch, r.pull_url::text AS pull_url
FROM issue_links l
JOIN issues b ON b.project_id = l.project_id AND b.id = l.source_id AND b.deleted_at IS NULL
JOIN LATERAL (
    SELECT s.id, s.state FROM agent_sessions s
    WHERE s.project_id = b.project_id AND s.issue_id = b.id AND s.role = 'worker'
    ORDER BY s.created_at DESC, s.id DESC
    LIMIT 1
) latest ON latest.state = 'done'
JOIN agent_session_repositories r ON r.project_id = b.project_id AND r.session_id = latest.id
WHERE l.project_id = sqlc.arg(project_id)
  AND l.target_id = sqlc.arg(issue_id)
  AND l.kind = 'blocks'
  AND l.deleted_at IS NULL
  AND r.branch IS NOT NULL
  AND r.pull_url IS NOT NULL
ORDER BY b.number, b.id, r.position;

-- Repositories and pull requests produced by the latest finished worker session on this issue.
-- name: LatestWorkerSessionRepos :many
SELECT r.repository_id, r.full_name, r.dir_name, r.base_branch, r.base_commit, r.notes,
       coalesce(r.branch, '')::text AS branch,
       coalesce(r.pull_url, '')::text AS pull_url,
       coalesce((
           SELECT a.body FROM agent_activities a
           WHERE a.project_id = s.project_id AND a.session_id = s.id AND a.kind = 'result'
           ORDER BY a.seq DESC LIMIT 1
       ), '')::text AS worker_summary
FROM agent_sessions s
JOIN agent_session_repositories r ON r.project_id = s.project_id AND r.session_id = s.id
WHERE s.id = (
    SELECT ws.id FROM agent_sessions ws
    WHERE ws.project_id = sqlc.arg(project_id)
      AND ws.issue_id = sqlc.arg(issue_id)
      AND ws.role = 'worker'
      AND ws.state = 'done'
    ORDER BY ws.created_at DESC, ws.id DESC
    LIMIT 1
)
ORDER BY r.position;

-- Latest finished review session's feedback on this issue, for worker rework.
-- name: LatestReviewFeedback :one
SELECT s.review_round,
       coalesce(s.review_verdict, '')::text AS review_verdict,
       coalesce((
           SELECT a.body FROM agent_activities a
           WHERE a.project_id = s.project_id AND a.session_id = s.id AND a.kind = 'result'
           ORDER BY a.seq DESC LIMIT 1
       ), '')::text AS feedback
FROM agent_sessions s
WHERE s.project_id = sqlc.arg(project_id)
  AND s.issue_id = sqlc.arg(issue_id)
  AND s.role = 'review'
  AND s.state = 'done'
ORDER BY s.created_at DESC, s.id DESC
LIMIT 1;
