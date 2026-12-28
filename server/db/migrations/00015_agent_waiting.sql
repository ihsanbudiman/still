-- +goose Up
-- Since when a queued session waits because InstaBox has no room for another
-- machine. That is not a failure, but it must not last forever.
ALTER TABLE agent_sessions ADD COLUMN waiting_since timestamptz;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN waiting_since;
