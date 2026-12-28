-- +goose Up
-- One optional row for each project: an agent that takes tickets from one column
-- by itself, once everything that blocks them is resolved.
CREATE TABLE project_agent_auto_pickup (
    project_id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    agent_id uuid,
    column_id uuid,
    -- Counts every unfinished session in the project, also those people started.
    max_concurrent integer NOT NULL DEFAULT 1 CHECK (max_concurrent BETWEEN 1 AND 5),
    -- done_column: a blocker is resolved in a done column. session_done: also once
    -- its latest agent session has opened its pull request.
    blocker_mode text NOT NULL DEFAULT 'done_column' CHECK (blocker_mode IN ('done_column','session_done')),
    -- The person whom every automatic session is recorded under.
    enabled_by uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK (NOT enabled OR (agent_id IS NOT NULL AND column_id IS NOT NULL)),
    -- Like other project settings, the row goes with its project. Agents and
    -- people are never deleted, and a trigger lets go of a deleted column.
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, agent_id) REFERENCES agent_profiles (workspace_id, id),
    FOREIGN KEY (project_id, column_id) REFERENCES columns (project_id, id),
    FOREIGN KEY (workspace_id, enabled_by) REFERENCES memberships (workspace_id, user_id)
);
CREATE INDEX project_agent_auto_pickup_enabled ON project_agent_auto_pickup (workspace_id, project_id) WHERE enabled;
CREATE INDEX agent_sessions_project_unfinished ON agent_sessions (project_id) WHERE state IN ('queued','working','needs_reply');

-- Automatic work always has a person behind it, so an agent cannot start others.
-- +goose StatementBegin
CREATE FUNCTION reject_agent_auto_pickup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM users WHERE id = NEW.enabled_by AND kind = 'agent') THEN
        RAISE EXCEPTION 'An agent account cannot turn on auto-pickup' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER person_auto_pickup_actor BEFORE INSERT OR UPDATE OF enabled_by ON project_agent_auto_pickup
    FOR EACH ROW EXECUTE FUNCTION reject_agent_auto_pickup();

-- A column that goes away, or now means done, is no longer one to pick up from.
-- +goose StatementBegin
CREATE FUNCTION release_auto_pickup_column() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE project_agent_auto_pickup SET enabled = false, column_id = NULL, updated_at = statement_timestamp()
    WHERE project_id = OLD.project_id AND column_id = OLD.id;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER auto_pickup_column_delete BEFORE DELETE ON columns
    FOR EACH ROW EXECUTE FUNCTION release_auto_pickup_column();
CREATE TRIGGER auto_pickup_column_done AFTER UPDATE OF category ON columns
    FOR EACH ROW WHEN (NEW.category = 'done' AND OLD.category <> 'done') EXECUTE FUNCTION release_auto_pickup_column();

-- +goose Down
DROP TRIGGER auto_pickup_column_done ON columns;
DROP TRIGGER auto_pickup_column_delete ON columns;
DROP INDEX agent_sessions_project_unfinished;
DROP TABLE project_agent_auto_pickup;
DROP FUNCTION release_auto_pickup_column();
DROP FUNCTION reject_agent_auto_pickup();
