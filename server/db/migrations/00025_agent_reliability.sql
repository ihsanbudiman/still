-- +goose Up
-- Reliability fields for agent auto-pickup: distinguish blocked/merge-failed
-- outcomes from real failures, remember prerequisite keys, and re-arm a ticket
-- when a person moves it into pickup or review.
ALTER TABLE agent_sessions
    ADD COLUMN outcome text CHECK (outcome IS NULL OR outcome IN ('blocked','merge_failed')),
    ADD COLUMN blocked_on uuid[] NOT NULL DEFAULT '{}';

ALTER TABLE issues
    ADD COLUMN agent_rearmed_at timestamptz;

-- Backfill blocked outcomes from the latest error activity of failed sessions.
UPDATE agent_sessions s
SET outcome = 'blocked'
WHERE s.state = 'failed'
  AND EXISTS (
      SELECT 1 FROM agent_activities a
      WHERE a.project_id = s.project_id
        AND a.session_id = s.id
        AND a.kind = 'error'
        AND a.body LIKE 'Blocked: %'
        AND a.seq = (
            SELECT max(a2.seq) FROM agent_activities a2
            WHERE a2.project_id = s.project_id AND a2.session_id = s.id AND a2.kind = 'error'
        )
  );

-- +goose Down
ALTER TABLE issues DROP COLUMN agent_rearmed_at;
ALTER TABLE agent_sessions DROP COLUMN blocked_on, DROP COLUMN outcome;
