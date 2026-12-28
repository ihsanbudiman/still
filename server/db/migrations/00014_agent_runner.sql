-- +goose Up
-- One worker at a time owns a session, or the deletion of its machine.
ALTER TABLE agent_sessions
    ADD COLUMN leased_until timestamptz,
    -- leases fences a worker that lost its claim. failures counts consecutive errors for the back-off.
    ADD COLUMN leases bigint NOT NULL DEFAULT 0 CHECK (leases >= 0),
    ADD COLUMN failures integer NOT NULL DEFAULT 0 CHECK (failures >= 0),
    ADD COLUMN due_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    -- The time limit counts from here. started_at keeps the first attempt.
    ADD COLUMN attempt_started_at timestamptz,
    -- How much of the tool's log is already shown as progress.
    ADD COLUMN log_offset bigint NOT NULL DEFAULT 0 CHECK (log_offset >= 0),
    -- The code this attempt started from. The pull request goes back to the
    -- same repository, on top of the same commit.
    ADD COLUMN repository_id bigint CHECK (repository_id > 0),
    ADD COLUMN base_branch text CHECK (length(base_branch) BETWEEN 1 AND 255),
    ADD COLUMN base_commit text CHECK (base_commit ~ '^[0-9a-f]{40,64}$'),
    ADD CONSTRAINT agent_sessions_source CHECK (
        (repository_id IS NULL) = (base_branch IS NULL) AND (repository_id IS NULL) = (base_commit IS NULL));

-- +goose Down
ALTER TABLE agent_sessions
    DROP CONSTRAINT agent_sessions_source,
    DROP COLUMN base_commit,
    DROP COLUMN base_branch,
    DROP COLUMN repository_id,
    DROP COLUMN log_offset,
    DROP COLUMN attempt_started_at,
    DROP COLUMN due_at,
    DROP COLUMN failures,
    DROP COLUMN leases,
    DROP COLUMN leased_until;
