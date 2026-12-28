-- +goose Up
-- An agent is an account that cannot sign in. Only people have an email and
-- password, and an account never changes from one kind to the other.
ALTER TABLE users
    ADD COLUMN kind text NOT NULL DEFAULT 'person' CHECK (kind IN ('person','agent')),
    ADD COLUMN avatar_color text CHECK (avatar_color ~ '^#[0-9a-fA-F]{6}$'),
    ALTER COLUMN email DROP NOT NULL,
    ALTER COLUMN password_hash DROP NOT NULL,
    ADD CONSTRAINT users_credentials CHECK ((kind='person')=(email IS NOT NULL) AND (kind='person')=(password_hash IS NOT NULL)),
    ADD CONSTRAINT users_agent_avatar CHECK ((kind='agent')=(avatar_color IS NOT NULL));

-- The profile shares its account's ID. The projects an agent may work in are
-- its project_access rows, for workspace-visible projects too.
CREATE TABLE agent_profiles (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    tool text NOT NULL CHECK (tool IN ('claude-code','pi','opencode')),
    provider text NOT NULL CHECK (provider ~ '^[a-z0-9][a-z0-9-]{0,39}$'),
    model text NOT NULL CHECK (length(model) BETWEEN 1 AND 200),
    -- The name of a key saved in InstaBox. Still never receives the key.
    key_name text NOT NULL CHECK (length(key_name) BETWEEN 1 AND 100),
    instructions text NOT NULL DEFAULT '' CHECK (length(instructions) <= 10000),
    max_minutes integer NOT NULL CHECK (max_minutes BETWEEN 1 AND 1440),
    max_cost_cents integer NOT NULL CHECK (max_cost_cents BETWEEN 1 AND 100000),
    paused boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    -- Sessions, history and audit entries keep pointing at a deleted agent.
    deleted_at timestamptz,
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, id) REFERENCES memberships (workspace_id, user_id),
    FOREIGN KEY (workspace_id, created_by) REFERENCES memberships (workspace_id, user_id)
);

ALTER TABLE issues ADD COLUMN delegate_id uuid,
    ADD CONSTRAINT issues_delegate FOREIGN KEY (workspace_id, delegate_id) REFERENCES agent_profiles (workspace_id, id);

CREATE TABLE agent_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    delegated_by uuid NOT NULL,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','working','needs_reply','done','stopped','failed')),
    -- The profile as it was at delegation. Later edits never reach it.
    settings jsonb NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
    -- attempt fences reports from a machine that was given up on.
    attempt integer NOT NULL DEFAULT 1 CHECK (attempt > 0),
    machine_id text CHECK (length(machine_id) BETWEEN 1 AND 200),
    machine_deleted_at timestamptz,
    input_tokens bigint NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cost_cents integer NOT NULL DEFAULT 0 CHECK (cost_cents >= 0),
    active_seconds integer NOT NULL DEFAULT 0 CHECK (active_seconds >= 0),
    pull_url text CHECK (length(pull_url) <= 500 AND pull_url ~ '^https://'),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    started_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    finished_at timestamptz,
    UNIQUE (project_id, id),
    CHECK ((finished_at IS NOT NULL) = (state IN ('done','stopped','failed'))),
    CHECK (machine_deleted_at IS NULL OR machine_id IS NOT NULL),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id),
    FOREIGN KEY (workspace_id, agent_id) REFERENCES agent_profiles (workspace_id, id),
    FOREIGN KEY (workspace_id, delegated_by) REFERENCES memberships (workspace_id, user_id)
);
CREATE UNIQUE INDEX agent_sessions_unfinished ON agent_sessions (issue_id) WHERE state IN ('queued','working','needs_reply');
CREATE INDEX agent_sessions_issue ON agent_sessions (project_id, issue_id, created_at DESC, id DESC);
CREATE INDEX agent_sessions_agent ON agent_sessions (agent_id) WHERE state IN ('queued','working','needs_reply');
CREATE INDEX agent_sessions_machine ON agent_sessions (finished_at) WHERE machine_id IS NOT NULL AND machine_deleted_at IS NULL;

CREATE TABLE agent_activities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    session_id uuid NOT NULL,
    seq integer NOT NULL CHECK (seq > 0),
    kind text NOT NULL CHECK (kind IN ('note','action','question','reply','result','error')),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 10000),
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE (session_id, seq),
    FOREIGN KEY (project_id, session_id) REFERENCES agent_sessions (project_id, id),
    FOREIGN KEY (workspace_id, author_id) REFERENCES memberships (workspace_id, user_id)
);

CREATE TABLE agent_settings (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces,
    api_key_ciphertext bytea,
    connected_by uuid,
    connected_at timestamptz,
    -- The row outlives a disconnect so an old form can never save over a newer key.
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    FOREIGN KEY (workspace_id, connected_by) REFERENCES memberships (workspace_id, user_id),
    CHECK ((api_key_ciphertext IS NULL) = (connected_by IS NULL)),
    CHECK ((api_key_ciphertext IS NULL) = (connected_at IS NULL))
);

-- The API already limits these places to people. Enforce it here too, because
-- a missed check would let an agent account own work or gain a sign-in.
-- +goose StatementBegin
CREATE FUNCTION reject_agent_account() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    account uuid;
BEGIN
    IF TG_TABLE_NAME = 'users' THEN
        RAISE EXCEPTION 'An account cannot change its kind' USING ERRCODE = 'check_violation';
    ELSIF TG_TABLE_NAME = 'projects' THEN
        account := NEW.lead_id;
    ELSIF TG_TABLE_NAME = 'issues' THEN
        account := NEW.assignee_id;
    ELSE
        account := NEW.user_id;
    END IF;
    IF EXISTS (SELECT FROM users WHERE id = account AND kind = 'agent') THEN
        RAISE EXCEPTION 'An agent account is not allowed here' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER fixed_account_kind BEFORE UPDATE OF kind ON users
    FOR EACH ROW WHEN (NEW.kind <> OLD.kind) EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER agent_role BEFORE INSERT OR UPDATE ON memberships
    FOR EACH ROW WHEN (NEW.role <> 'member') EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER person_lead BEFORE INSERT OR UPDATE OF lead_id ON projects
    FOR EACH ROW EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER person_assignee_new BEFORE INSERT ON issues
    FOR EACH ROW WHEN (NEW.assignee_id IS NOT NULL) EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER person_assignee BEFORE UPDATE OF assignee_id ON issues
    FOR EACH ROW WHEN (NEW.assignee_id IS NOT NULL AND NEW.assignee_id IS DISTINCT FROM OLD.assignee_id)
    EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER person_session BEFORE INSERT ON sessions
    FOR EACH ROW EXECUTE FUNCTION reject_agent_account();
CREATE TRIGGER person_token BEFORE INSERT ON personal_tokens
    FOR EACH ROW EXECUTE FUNCTION reject_agent_account();

-- +goose Down
-- Agent accounts have no email or password to fall back on, and issue history
-- and audit entries refer to them.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM users WHERE kind = 'agent') OR EXISTS (SELECT FROM agent_settings) THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade a workspace with agents';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER person_token ON personal_tokens;
DROP TRIGGER person_session ON sessions;
DROP TRIGGER person_assignee ON issues;
DROP TRIGGER person_assignee_new ON issues;
DROP TRIGGER person_lead ON projects;
DROP TRIGGER agent_role ON memberships;
DROP TRIGGER fixed_account_kind ON users;
DROP FUNCTION reject_agent_account();
DROP TABLE agent_settings, agent_activities, agent_sessions;
ALTER TABLE issues DROP COLUMN delegate_id;
DROP TABLE agent_profiles;
ALTER TABLE users
    DROP CONSTRAINT users_agent_avatar,
    DROP CONSTRAINT users_credentials,
    ALTER COLUMN password_hash SET NOT NULL,
    ALTER COLUMN email SET NOT NULL,
    DROP COLUMN avatar_color,
    DROP COLUMN kind;
