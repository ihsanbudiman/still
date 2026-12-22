-- +goose Up
CREATE TABLE workspaces (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100)
);

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL CHECK (length(email) BETWEEN 3 AND 254 AND email = lower(btrim(email))),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
    password_hash text NOT NULL,
    UNIQUE (email)
);

CREATE TABLE memberships (
    workspace_id uuid NOT NULL REFERENCES workspaces,
    user_id uuid NOT NULL REFERENCES users,
    role text NOT NULL CHECK (role IN ('admin','member','viewer')),
    active boolean NOT NULL DEFAULT true,
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX memberships_user ON memberships (user_id);

CREATE TABLE role_permissions (
    role text NOT NULL CHECK (role IN ('admin','member','viewer')),
    permission text NOT NULL,
    PRIMARY KEY (role, permission)
);
INSERT INTO role_permissions (role, permission) VALUES
    ('admin','workspace.admin'), ('admin','project.create'),
    ('admin','project.read'), ('admin','issue.write'),
    ('member','project.read'), ('member','issue.write'),
    ('viewer','project.read');

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships
);
CREATE INDEX sessions_member ON sessions (workspace_id, user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE TABLE projects (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    key text NOT NULL CHECK (key ~ '^[A-Z][A-Z0-9]{1,9}$'),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
    lead_id uuid NOT NULL,
    color text NOT NULL DEFAULT '#465BC9' CHECK (color ~ '^#[0-9a-fA-F]{6}$'),
    visibility text NOT NULL DEFAULT 'workspace' CHECK (visibility IN ('workspace','private')),
    next_issue_no bigint NOT NULL DEFAULT 1 CHECK (next_issue_no > 0),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (workspace_id, key),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, lead_id) REFERENCES memberships
);

CREATE TABLE project_access (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    user_id uuid NOT NULL,
    PRIMARY KEY (project_id, user_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships
);
CREATE INDEX project_access_member ON project_access (workspace_id, user_id);

CREATE TABLE boards (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects,
    name text NOT NULL CHECK (btrim(name) <> ''),
    kind text NOT NULL DEFAULT 'flow' CHECK (kind IN ('flow','sprint')),
    is_default boolean NOT NULL DEFAULT false,
    UNIQUE (project_id, id)
);
CREATE UNIQUE INDEX boards_default ON boards (project_id) WHERE is_default;

CREATE TABLE columns (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects,
    name text NOT NULL CHECK (btrim(name) <> ''),
    category text NOT NULL CHECK (category IN ('todo','active','done')),
    color text NOT NULL CHECK (color ~ '^#[0-9a-fA-F]{6}$'),
    position integer NOT NULL CHECK (position >= 0),
    UNIQUE (project_id, id),
    UNIQUE (project_id, position)
);

CREATE TABLE issues (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    number bigint NOT NULL CHECK (number > 0),
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 255),
    description text NOT NULL DEFAULT '' CHECK (length(description) <= 20000),
    type text NOT NULL DEFAULT 'task' CHECK (type IN ('story','task','bug')),
    priority text NOT NULL DEFAULT 'medium' CHECK (priority IN ('lowest','low','medium','high','highest')),
    column_id uuid NOT NULL,
    assignee_id uuid,
    reporter_id uuid NOT NULL,
    rank bigint NOT NULL,
    position_version bigint NOT NULL DEFAULT 1 CHECK (position_version > 0),
    done_at timestamptz,
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, id),
    UNIQUE (project_id, number),
    UNIQUE (project_id, rank) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (project_id, column_id) REFERENCES columns (project_id, id),
    FOREIGN KEY (workspace_id, assignee_id) REFERENCES memberships,
    FOREIGN KEY (workspace_id, reporter_id) REFERENCES memberships
);
CREATE INDEX issues_column ON issues (project_id, column_id, rank) WHERE deleted_at IS NULL;
CREATE INDEX issues_assignee ON issues (workspace_id, assignee_id, project_id) WHERE deleted_at IS NULL;

CREATE TABLE issue_history (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    source text NOT NULL,
    action text NOT NULL,
    issue_key text NOT NULL,
    title text NOT NULL,
    before_state jsonb,
    after_state jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id),
    FOREIGN KEY (workspace_id, actor_id) REFERENCES memberships
);
CREATE INDEX issue_history_issue ON issue_history (project_id, issue_id, created_at);

CREATE TABLE idempotency_keys (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    key text NOT NULL CHECK (key <> ''),
    fingerprint bytea NOT NULL,
    status integer CHECK (status BETWEEN 100 AND 599),
    response jsonb,
    project_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, key),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships,
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    CHECK ((status IS NULL AND response IS NULL) OR
           (status IS NOT NULL AND response IS NOT NULL AND project_id IS NOT NULL))
);
CREATE INDEX idempotency_keys_created ON idempotency_keys (created_at);

-- +goose Down
DROP TABLE idempotency_keys, issue_history, issues, columns, boards, project_access,
    projects, sessions, role_permissions, memberships, users, workspaces;
