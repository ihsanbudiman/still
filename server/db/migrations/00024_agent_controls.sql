-- +goose Up
-- Safety controls, scope filters, budget caps and fair scheduling for agents.
ALTER TABLE project_agent_auto_pickup
    ADD COLUMN paused_at timestamptz,
    ADD COLUMN paused_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN paused_reason text CHECK (paused_reason IS NULL OR paused_reason IN ('manual','failures','budget')),
    ADD COLUMN failure_limit integer NOT NULL DEFAULT 3 CHECK (failure_limit BETWEEN 1 AND 10),
    ADD COLUMN failures_since timestamptz NOT NULL DEFAULT statement_timestamp(),
    ADD COLUMN last_error text NOT NULL DEFAULT '',
    ADD COLUMN last_error_at timestamptz,
    ADD COLUMN daily_budget_cents integer CHECK (daily_budget_cents IS NULL OR daily_budget_cents BETWEEN 1 AND 10000000),
    ADD COLUMN pickup_delay_seconds integer NOT NULL DEFAULT 0 CHECK (pickup_delay_seconds BETWEEN 0 AND 86400),
    ADD COLUMN scope_kind text NOT NULL DEFAULT 'all' CHECK (scope_kind IN ('all','type','epic','assignee','label')),
    ADD COLUMN scope_type text CHECK (scope_type IS NULL OR scope_type IN ('story','task','bug')),
    -- Deliberately no foreign keys for scope targets: deleting an epic, label or
    -- person must never break auto-pickup. A missing reference evaluates to
    -- out_of_scope at runtime rather than widening the filter to every issue.
    ADD COLUMN scope_epic_id uuid,
    ADD COLUMN scope_assignee_id uuid,
    ADD COLUMN scope_label_id uuid,
    ADD COLUMN active_sprint_only boolean NOT NULL DEFAULT false;

ALTER TABLE agent_sessions
    ADD COLUMN origin text NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual','comment','auto')),
    ADD COLUMN cycle integer NOT NULL DEFAULT 1 CHECK (cycle >= 1),
    ADD COLUMN cancelled_before_start boolean NOT NULL DEFAULT false;

-- Backfill how existing sessions came about from their first activity entry.
UPDATE agent_sessions s
SET origin = 'auto'
WHERE EXISTS (
    SELECT 1 FROM agent_activities a
    WHERE a.project_id = s.project_id AND a.session_id = s.id AND a.seq = 1
      AND a.body LIKE 'Auto-picked %'
);
UPDATE agent_sessions s
SET origin = 'comment'
WHERE s.origin = 'manual'
  AND EXISTS (
    SELECT 1 FROM agent_activities a
    WHERE a.project_id = s.project_id AND a.session_id = s.id AND a.seq = 1
      AND a.body LIKE 'Delegated to % from a comment.'
);

CREATE INDEX agent_sessions_project_created ON agent_sessions (project_id, created_at DESC, id DESC);

CREATE TABLE agent_issue_holds (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    held_by uuid REFERENCES users(id) ON DELETE SET NULL,
    held_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (project_id, issue_id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id) ON DELETE CASCADE
);

ALTER TABLE agent_settings
    ADD COLUMN starts_paused_at timestamptz,
    ADD COLUMN starts_paused_by uuid REFERENCES users(id) ON DELETE SET NULL;

-- +goose Down
-- A paused project must not silently become active after a downgrade.
UPDATE project_agent_auto_pickup SET enabled = false WHERE paused_at IS NOT NULL;

DROP TABLE agent_issue_holds;
DROP INDEX agent_sessions_project_created;

ALTER TABLE agent_settings
    DROP COLUMN starts_paused_by,
    DROP COLUMN starts_paused_at;

ALTER TABLE agent_sessions
    DROP COLUMN cancelled_before_start,
    DROP COLUMN cycle,
    DROP COLUMN origin;

ALTER TABLE project_agent_auto_pickup
    DROP COLUMN active_sprint_only,
    DROP COLUMN scope_label_id,
    DROP COLUMN scope_assignee_id,
    DROP COLUMN scope_epic_id,
    DROP COLUMN scope_type,
    DROP COLUMN scope_kind,
    DROP COLUMN pickup_delay_seconds,
    DROP COLUMN daily_budget_cents,
    DROP COLUMN last_error_at,
    DROP COLUMN last_error,
    DROP COLUMN failures_since,
    DROP COLUMN failure_limit,
    DROP COLUMN paused_reason,
    DROP COLUMN paused_by,
    DROP COLUMN paused_at;
