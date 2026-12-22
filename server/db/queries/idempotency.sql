-- A competing insert waits for the original transaction. On rollback it
-- takes over; on commit the next READ COMMITTED statement sees the result.
-- name: ClaimRetryKey :exec
INSERT INTO idempotency_keys (workspace_id, user_id, key, fingerprint)
VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING;

-- name: GetRetry :one
SELECT * FROM idempotency_keys WHERE workspace_id = $1 AND user_id = $2 AND key = $3;

-- name: CompleteRetry :one
UPDATE idempotency_keys SET project_id = $4, status = $5, response = $6
WHERE workspace_id = $1 AND user_id = $2 AND key = $3 AND status IS NULL
RETURNING response;
