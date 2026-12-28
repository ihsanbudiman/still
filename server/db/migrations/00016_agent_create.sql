-- +goose Up
-- Since when InstaBox may have a machine of this session whose ID is not saved:
-- Still asked for one and does not know yet how that ended, or it lost one and
-- could not delete it.
ALTER TABLE agent_sessions ADD COLUMN create_requested_at timestamptz;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN create_requested_at;
