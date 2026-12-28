-- +goose Up
CREATE TABLE github_connections (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces,
    app_id bigint UNIQUE CHECK (app_id > 0),
    app_name text NOT NULL DEFAULT '' CHECK (length(app_name) <= 200),
    app_url text NOT NULL DEFAULT '' CHECK (length(app_url) <= 500),
    private_key_ciphertext bytea,
    webhook_secret_ciphertext bytea,
    connected_by uuid,
    connected_at timestamptz,
    -- Repository discovery uses the same request, lease and fence as a repository sync.
    synced_at timestamptz,
    sync_due_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    requested_at timestamptz,
    leased_until timestamptz,
    -- attempts fences stale workers. failures counts consecutive errors for the back-off.
    attempts bigint NOT NULL DEFAULT 0,
    failures integer NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '' CHECK (length(error_code) <= 40),
    last_delivery_at timestamptz,
    -- The row outlives a disconnect so an old form can never save over a newer connection.
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    FOREIGN KEY (workspace_id, connected_by) REFERENCES memberships,
    CHECK ((app_id IS NULL) = (private_key_ciphertext IS NULL)),
    CHECK ((app_id IS NULL) = (connected_by IS NULL)),
    CHECK ((app_id IS NULL) = (connected_at IS NULL)),
    CHECK (app_id IS NOT NULL OR webhook_secret_ciphertext IS NULL)
);

CREATE TABLE github_repositories (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES github_connections ON DELETE CASCADE,
    external_id bigint NOT NULL CHECK (external_id > 0),
    installation_id bigint NOT NULL CHECK (installation_id > 0),
    full_name text NOT NULL CHECK (length(full_name) BETWEEN 3 AND 200),
    url text NOT NULL CHECK (length(url) <= 500),
    default_branch text NOT NULL CHECK (length(default_branch) BETWEEN 1 AND 255),
    -- False when the App can no longer read this repository.
    available boolean NOT NULL DEFAULT true,
    project_id uuid,
    base_branch text CHECK (length(base_branch) BETWEEN 1 AND 255),
    -- Code that already existed when the repository was linked never moves an issue.
    baselined_at timestamptz,
    synced_at timestamptz,
    sync_due_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    requested_at timestamptz,
    leased_until timestamptz,
    -- attempts fences stale workers. failures counts consecutive errors for the back-off.
    attempts bigint NOT NULL DEFAULT 0,
    failures integer NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '' CHECK (length(error_code) <= 40),
    branches_etag text NOT NULL DEFAULT '' CHECK (length(branches_etag) <= 200),
    pulls_etag text NOT NULL DEFAULT '' CHECK (length(pulls_etag) <= 200),
    -- Issues in the project at the last sync. New ones may match code seen before.
    known_issues bigint NOT NULL DEFAULT 0,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (workspace_id, external_id),
    UNIQUE (project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    CHECK ((project_id IS NULL) = (base_branch IS NULL))
);
CREATE INDEX github_repositories_due ON github_repositories (sync_due_at, id) WHERE project_id IS NOT NULL AND available;

CREATE TABLE github_branches (
    project_id uuid NOT NULL,
    repository_id uuid NOT NULL,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
    url text NOT NULL CHECK (length(url) <= 4000),
    first_seen_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (repository_id, name),
    UNIQUE (project_id, repository_id, name),
    FOREIGN KEY (project_id, repository_id) REFERENCES github_repositories (project_id, id) ON DELETE CASCADE
);
CREATE TABLE github_branch_issues (
    project_id uuid NOT NULL,
    repository_id uuid NOT NULL,
    name text NOT NULL,
    issue_id uuid NOT NULL,
    PRIMARY KEY (repository_id, name, issue_id),
    FOREIGN KEY (project_id, repository_id, name) REFERENCES github_branches (project_id, repository_id, name) ON DELETE CASCADE,
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id)
);
CREATE INDEX github_branch_issues_issue ON github_branch_issues (project_id, issue_id);

CREATE TABLE github_pulls (
    project_id uuid NOT NULL,
    repository_id uuid NOT NULL,
    number bigint NOT NULL CHECK (number > 0),
    title text NOT NULL CHECK (length(title) <= 1000),
    url text NOT NULL CHECK (length(url) <= 500),
    head_branch text NOT NULL CHECK (length(head_branch) <= 255),
    base_branch text NOT NULL CHECK (length(base_branch) <= 255),
    head_sha text NOT NULL CHECK (length(head_sha) <= 64),
    state text NOT NULL CHECK (state IN ('open','closed','merged')),
    draft boolean NOT NULL,
    -- A pull request from a fork is shown but never moves an issue.
    fork boolean NOT NULL,
    checks text NOT NULL DEFAULT 'none' CHECK (checks IN ('none','running','passed','failed')),
    checked_sha text NOT NULL DEFAULT '' CHECK (length(checked_sha) <= 64),
    checked_at timestamptz,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (repository_id, number),
    UNIQUE (project_id, repository_id, number),
    FOREIGN KEY (project_id, repository_id) REFERENCES github_repositories (project_id, id) ON DELETE CASCADE
);
-- state is the last pull request state already offered to the rules for this
-- issue. A rule runs only when it differs, so repeated syncs never repeat a move.
CREATE TABLE github_pull_issues (
    project_id uuid NOT NULL,
    repository_id uuid NOT NULL,
    number bigint NOT NULL,
    issue_id uuid NOT NULL,
    state text NOT NULL CHECK (state IN ('open','closed','merged')),
    PRIMARY KEY (repository_id, number, issue_id),
    FOREIGN KEY (project_id, repository_id, number) REFERENCES github_pulls (project_id, repository_id, number) ON DELETE CASCADE,
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id)
);
CREATE INDEX github_pull_issues_issue ON github_pull_issues (project_id, issue_id);

-- updated_by is the member recorded for automatic moves.
CREATE TABLE github_rule_settings (
    project_id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    updated_by uuid NOT NULL,
    version bigint NOT NULL DEFAULT 2 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (workspace_id, updated_by) REFERENCES memberships
);
-- Deleting a column removes its rules, which turns them off.
CREATE TABLE github_rules (
    project_id uuid NOT NULL REFERENCES github_rule_settings ON DELETE CASCADE,
    event text NOT NULL CHECK (event IN ('branch_created','pull_opened','pull_merged','pull_closed')),
    column_id uuid NOT NULL,
    enabled boolean NOT NULL,
    PRIMARY KEY (project_id, event),
    FOREIGN KEY (project_id, column_id) REFERENCES columns (project_id, id) ON DELETE CASCADE
);
CREATE INDEX github_rules_column ON github_rules (project_id, column_id);

CREATE TABLE github_deliveries (
    workspace_id uuid NOT NULL REFERENCES github_connections ON DELETE CASCADE,
    delivery_id text NOT NULL CHECK (length(delivery_id) BETWEEN 1 AND 100),
    received_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (workspace_id, delivery_id)
);
CREATE INDEX github_deliveries_received ON github_deliveries (received_at);

-- +goose Down
DROP TABLE github_deliveries, github_rules, github_rule_settings, github_pull_issues, github_pulls,
    github_branch_issues, github_branches, github_repositories, github_connections;
