-- +goose Up
INSERT INTO role_permissions (role,permission) VALUES ('admin','board.manage');

ALTER TABLE projects ADD COLUMN workflow_version bigint NOT NULL DEFAULT 1 CHECK (workflow_version > 0);

ALTER TABLE boards
    ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    ADD COLUMN scope_kind text NOT NULL DEFAULT 'all' CHECK (scope_kind IN ('all','type','epic','assignee','label')),
    ADD COLUMN scope_type text CHECK (scope_type IN ('story','task','bug')),
    ADD COLUMN scope_epic_id uuid,
    ADD COLUMN scope_workspace_id uuid,
    ADD COLUMN scope_assignee_id uuid,
    ADD COLUMN scope_label_id uuid,
    ADD CONSTRAINT boards_name_valid CHECK (name = btrim(name) AND length(name) <= 100 AND name !~ '[[:cntrl:]]'),
    ADD CONSTRAINT boards_scope CHECK (
        (NOT is_default OR scope_kind='all')
        AND (scope_kind='type') = (scope_type IS NOT NULL)
        AND (scope_kind='epic') = (scope_epic_id IS NOT NULL)
        AND (scope_kind='assignee') = (scope_assignee_id IS NOT NULL)
        AND (scope_kind='assignee') = (scope_workspace_id IS NOT NULL)
        AND (scope_kind='label') = (scope_label_id IS NOT NULL)),
    ADD FOREIGN KEY (project_id,scope_epic_id) REFERENCES issues (project_id,id),
    ADD FOREIGN KEY (project_id,scope_label_id) REFERENCES labels (project_id,id),
    ADD FOREIGN KEY (scope_workspace_id,project_id) REFERENCES projects (workspace_id,id),
    ADD FOREIGN KEY (scope_workspace_id,scope_assignee_id) REFERENCES memberships;
CREATE UNIQUE INDEX boards_name ON boards (project_id,lower(name));

ALTER TABLE columns
    ADD COLUMN wip_limit integer CHECK (wip_limit BETWEEN 1 AND 1000000),
    ADD CONSTRAINT columns_name_valid CHECK (name = btrim(name) AND length(name) <= 30 AND name !~ '[[:cntrl:]]'),
    DROP CONSTRAINT columns_project_id_position_key,
    ADD UNIQUE (project_id,position) DEFERRABLE INITIALLY DEFERRED;
CREATE UNIQUE INDEX columns_name ON columns (project_id,lower(name));

-- Status metadata was fixed in M1/M2. Freeze it once instead of updating
-- potentially large, append-only issue_history rows. No FK to live columns.
CREATE TABLE legacy_statuses (
    project_id uuid NOT NULL REFERENCES projects,
    column_id uuid NOT NULL,
    name text NOT NULL,
    category text NOT NULL,
    PRIMARY KEY (project_id,column_id)
);
INSERT INTO legacy_statuses SELECT project_id,id,name,category FROM columns;

CREATE TABLE audit_log (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    source text NOT NULL,
    action text NOT NULL,
    before_state jsonb,
    after_state jsonb,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK (before_state IS NOT NULL OR after_state IS NOT NULL),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (workspace_id,actor_id) REFERENCES memberships
);
CREATE INDEX audit_log_project ON audit_log (project_id,created_at DESC,id);

-- +goose Down
DROP TABLE audit_log, legacy_statuses;
DROP INDEX columns_name;
ALTER TABLE columns
    DROP COLUMN wip_limit,
    DROP CONSTRAINT columns_name_valid,
    DROP CONSTRAINT columns_project_id_position_key,
    ADD UNIQUE (project_id,position);
DROP INDEX boards_name;
ALTER TABLE boards
    DROP CONSTRAINT boards_name_valid,
    DROP CONSTRAINT boards_scope,
    DROP COLUMN version,
    DROP COLUMN scope_kind,
    DROP COLUMN scope_type,
    DROP COLUMN scope_epic_id,
    DROP COLUMN scope_workspace_id,
    DROP COLUMN scope_assignee_id,
    DROP COLUMN scope_label_id;
ALTER TABLE projects DROP COLUMN workflow_version;
DELETE FROM role_permissions WHERE permission='board.manage';
