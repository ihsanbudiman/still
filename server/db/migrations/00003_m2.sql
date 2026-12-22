-- +goose Up
INSERT INTO role_permissions (role,permission) VALUES
    ('admin','comment.write'), ('member','comment.write'), ('viewer','comment.write');

CREATE TABLE labels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    name text NOT NULL CHECK (name = btrim(name) AND length(name) BETWEEN 1 AND 60),
    color text NOT NULL DEFAULT '#465BC9' CHECK (color ~ '^#[0-9a-fA-F]{6}$'),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE (project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (workspace_id, created_by) REFERENCES memberships
);
CREATE UNIQUE INDEX labels_name ON labels (project_id, lower(name));

CREATE TABLE releases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    name text NOT NULL CHECK (name = btrim(name) AND length(name) BETWEEN 1 AND 100),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE (project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (workspace_id, created_by) REFERENCES memberships
);
CREATE UNIQUE INDEX releases_name ON releases (project_id, lower(name));

CREATE TABLE delete_batches (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    deleted_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    restored_at timestamptz,
    restored_by uuid,
    UNIQUE (project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (workspace_id, actor_id) REFERENCES memberships,
    FOREIGN KEY (workspace_id, restored_by) REFERENCES memberships,
    CHECK ((restored_at IS NULL) = (restored_by IS NULL))
);

ALTER TABLE issues
    DROP CONSTRAINT issues_type_check,
    ADD CONSTRAINT issues_type_check CHECK (type IN ('epic','story','task','bug','subtask')),
    ADD COLUMN parent_id uuid,
    ADD COLUMN body jsonb NOT NULL DEFAULT '{"type":"doc","content":[{"type":"paragraph"}]}'::jsonb,
    ADD COLUMN body_version bigint NOT NULL DEFAULT 1 CHECK (body_version > 0),
    ADD COLUMN start_date date,
    ADD COLUMN due_date date,
    ADD COLUMN points integer CHECK (points BETWEEN 0 AND 1000000),
    ADD COLUMN release_id uuid,
    ADD COLUMN flagged boolean NOT NULL DEFAULT false,
    ADD COLUMN deletion_batch_id uuid,
    ADD CONSTRAINT issues_tree CHECK (parent_id IS DISTINCT FROM id
        AND (type <> 'epic' OR parent_id IS NULL)
        AND (type <> 'subtask' OR parent_id IS NOT NULL)),
    ADD CONSTRAINT issues_dates CHECK (start_date <= due_date),
    ADD FOREIGN KEY (project_id, parent_id) REFERENCES issues (project_id, id),
    ADD FOREIGN KEY (project_id, release_id) REFERENCES releases (project_id, id),
    ADD FOREIGN KEY (project_id, deletion_batch_id) REFERENCES delete_batches (project_id, id);

-- Keep the original plain description, including blank lines, on upgrade.
UPDATE issues i SET body = jsonb_build_object('type', 'doc', 'content', (
    SELECT jsonb_agg(CASE WHEN line = '' THEN jsonb_build_object('type', 'paragraph')
        ELSE jsonb_build_object('type', 'paragraph', 'content',
            jsonb_build_array(jsonb_build_object('type', 'text', 'text', line))) END ORDER BY n)
    FROM regexp_split_to_table(i.description, E'\\r\\n?|\\n') WITH ORDINALITY AS lines(line,n)
)) WHERE i.description <> '';

CREATE INDEX issues_parent ON issues (project_id, parent_id, rank) WHERE deleted_at IS NULL;
CREATE INDEX issues_restore ON issues (project_id, deletion_batch_id) WHERE deletion_batch_id IS NOT NULL;
CREATE INDEX issues_release ON issues (project_id, release_id) WHERE deleted_at IS NULL;
CREATE INDEX issues_updated ON issues (project_id, updated_at DESC, id) WHERE deleted_at IS NULL;

CREATE TABLE delete_batch_issues (
    project_id uuid NOT NULL,
    batch_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    PRIMARY KEY (project_id, batch_id, issue_id),
    FOREIGN KEY (project_id, batch_id) REFERENCES delete_batches (project_id, id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id)
);

CREATE TABLE issue_labels (
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    label_id uuid NOT NULL,
    PRIMARY KEY (project_id, issue_id, label_id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id),
    FOREIGN KEY (project_id, label_id) REFERENCES labels (project_id, id)
);
CREATE INDEX issue_labels_lookup ON issue_labels (project_id, label_id, issue_id);

CREATE TABLE comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    author_id uuid NOT NULL,
    body jsonb NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    edited_at timestamptz,
    deleted_at timestamptz,
    UNIQUE (project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id),
    FOREIGN KEY (workspace_id, author_id) REFERENCES memberships
);
CREATE INDEX comments_issue ON comments (project_id, issue_id, created_at DESC, id) WHERE deleted_at IS NULL;
CREATE INDEX issue_history_timeline ON issue_history (project_id, issue_id, created_at DESC, id);

-- +goose Down
-- Downgrading with new issue kinds is deliberately refused by the original check.
DROP INDEX issue_history_timeline;
DROP TABLE comments, issue_labels, delete_batch_issues;
ALTER TABLE issues
    DROP CONSTRAINT issues_tree,
    DROP CONSTRAINT issues_dates,
    DROP CONSTRAINT issues_type_check,
    ADD CONSTRAINT issues_type_check CHECK (type IN ('story','task','bug')),
    DROP COLUMN parent_id,
    DROP COLUMN body,
    DROP COLUMN body_version,
    DROP COLUMN start_date,
    DROP COLUMN due_date,
    DROP COLUMN points,
    DROP COLUMN release_id,
    DROP COLUMN flagged,
    DROP COLUMN deletion_batch_id;
DROP TABLE delete_batches, releases, labels;
DELETE FROM role_permissions WHERE permission='comment.write';
