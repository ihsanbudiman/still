-- +goose Up
INSERT INTO role_permissions (role,permission)
SELECT r.name,p.name FROM (VALUES ('admin'),('member')) r(name)
CROSS JOIN (VALUES ('doc.write'),('file.write'),('link.write'),('worklog.write')) p(name);

-- Personal actions such as marking notifications read do not belong to a single project.
ALTER TABLE idempotency_keys DROP CONSTRAINT idempotency_keys_check,
    ADD CONSTRAINT retry_completion CHECK ((status IS NULL) = (response IS NULL));

CREATE TABLE docs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    parent_id uuid,
    title text NOT NULL CHECK (title = btrim(title) AND length(title) BETWEEN 1 AND 200 AND title !~ '[[:cntrl:]]'),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by uuid NOT NULL,
    updated_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    deleted_at timestamptz,
    UNIQUE (project_id,id),
    CHECK (id <> parent_id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (workspace_id,created_by) REFERENCES memberships,
    FOREIGN KEY (workspace_id,updated_by) REFERENCES memberships,
    FOREIGN KEY (project_id,parent_id) REFERENCES docs (project_id,id)
);
CREATE INDEX docs_siblings ON docs (project_id,parent_id,lower(title),id) WHERE deleted_at IS NULL;

CREATE TABLE doc_versions (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    body jsonb NOT NULL CHECK (jsonb_typeof(body)='object'),
    plain_text text NOT NULL,
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    restored_from bigint CHECK (restored_from < version),
    PRIMARY KEY (project_id,doc_id,version),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,doc_id) REFERENCES docs (project_id,id),
    FOREIGN KEY (workspace_id,author_id) REFERENCES memberships,
    FOREIGN KEY (project_id,doc_id,restored_from) REFERENCES doc_versions
);
ALTER TABLE docs ADD CONSTRAINT docs_current FOREIGN KEY (project_id,id,version)
    REFERENCES doc_versions DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE doc_issue_refs (
    project_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    origin text NOT NULL CHECK (origin IN ('manual','embedded')),
    PRIMARY KEY (project_id,doc_id,issue_id,origin),
    FOREIGN KEY (project_id,doc_id) REFERENCES docs (project_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id)
);
CREATE INDEX refs_issue ON doc_issue_refs (project_id,issue_id,doc_id);

ALTER TABLE comments ALTER COLUMN issue_id DROP NOT NULL,
    ADD COLUMN doc_id uuid,
    ADD COLUMN parent_id uuid,
    ADD CONSTRAINT one_comment_target CHECK ((issue_id IS NULL) <> (doc_id IS NULL)),
    ADD CONSTRAINT comment_parent_other CHECK (parent_id <> id),
    ADD CONSTRAINT comment_doc FOREIGN KEY (project_id,doc_id) REFERENCES docs (project_id,id),
    ADD CONSTRAINT comment_issue_scope UNIQUE (project_id,id,issue_id),
    ADD CONSTRAINT comment_doc_scope UNIQUE (project_id,id,doc_id);
ALTER TABLE comments
    ADD CONSTRAINT reply_issue FOREIGN KEY (project_id,parent_id,issue_id) REFERENCES comments (project_id,id,issue_id),
    ADD CONSTRAINT reply_doc FOREIGN KEY (project_id,parent_id,doc_id) REFERENCES comments (project_id,id,doc_id);
CREATE INDEX comments_root_issue ON comments (project_id,issue_id,created_at DESC,id DESC) WHERE issue_id IS NOT NULL AND parent_id IS NULL;
CREATE INDEX comments_doc ON comments (project_id,doc_id,created_at DESC,id) WHERE parent_id IS NULL AND doc_id IS NOT NULL;
CREATE INDEX comments_reply ON comments (project_id,parent_id,created_at,id) WHERE parent_id IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE comment_anchors (
    project_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    comment_id uuid PRIMARY KEY,
    source_version bigint NOT NULL,
    start_offset integer NOT NULL CHECK (start_offset >= 0),
    end_offset integer NOT NULL CHECK (end_offset > start_offset),
    quote text NOT NULL CHECK (length(quote) BETWEEN 1 AND 2048 AND length(quote)=end_offset-start_offset),
    prefix text NOT NULL CHECK (length(prefix) <= 64),
    suffix text NOT NULL CHECK (length(suffix) <= 64),
    resolved_at timestamptz,
    resolved_by uuid,
    CHECK ((resolved_at IS NULL)=(resolved_by IS NULL)),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,comment_id,doc_id) REFERENCES comments (project_id,id,doc_id),
    FOREIGN KEY (project_id,doc_id,source_version) REFERENCES doc_versions,
    FOREIGN KEY (workspace_id,resolved_by) REFERENCES memberships
);
CREATE INDEX comment_anchors_doc ON comment_anchors (project_id,doc_id,resolved_at);

CREATE TABLE reactions (
    project_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    comment_id uuid NOT NULL,
    user_id uuid NOT NULL,
    emoji text NOT NULL CHECK (length(emoji) BETWEEN 1 AND 16),
    PRIMARY KEY (project_id,comment_id,user_id,emoji),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,comment_id) REFERENCES comments (project_id,id),
    FOREIGN KEY (workspace_id,user_id) REFERENCES memberships
);

CREATE TABLE issue_watchers (
    project_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    user_id uuid NOT NULL,
    PRIMARY KEY (project_id,issue_id,user_id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (workspace_id,user_id) REFERENCES memberships
);
CREATE INDEX watching_user ON issue_watchers (workspace_id,user_id,project_id);

CREATE TABLE worklogs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    author_id uuid NOT NULL,
    minutes integer NOT NULL CHECK (minutes BETWEEN 1 AND 525600),
    worked_on date NOT NULL CHECK (worked_on BETWEEN date '0001-01-01' AND date '9999-12-31'),
    note text NOT NULL DEFAULT '' CHECK (length(note)<=2000),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    deleted_at timestamptz,
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (workspace_id,author_id) REFERENCES memberships
);
CREATE INDEX worklogs_issue ON worklogs (project_id,issue_id,worked_on DESC,created_at DESC,id) WHERE deleted_at IS NULL;

CREATE TABLE issue_estimates (
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    minutes integer NOT NULL CHECK (minutes BETWEEN 0 AND 5256000),
    PRIMARY KEY (project_id,issue_id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id)
);

CREATE TABLE issue_links (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    source_id uuid NOT NULL,
    target_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('relates','blocks','duplicates','causes')),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK (source_id <> target_id),
    CHECK (kind <> 'relates' OR source_id < target_id),
    deleted_at timestamptz,
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,source_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (project_id,target_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (workspace_id,created_by) REFERENCES memberships
);
CREATE UNIQUE INDEX issue_links_live ON issue_links (project_id,source_id,target_id,kind) WHERE deleted_at IS NULL;
CREATE INDEX issue_links_target ON issue_links (project_id,target_id) WHERE deleted_at IS NULL;

CREATE TABLE attachments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid,
    doc_id uuid,
    author_id uuid NOT NULL,
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 240 AND name !~ '[[:cntrl:]]'),
    media_type text NOT NULL,
    size bigint NOT NULL CHECK (size BETWEEN 1 AND 26214400),
    image boolean NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest)=32),
    object_key text NOT NULL UNIQUE,
    state text NOT NULL DEFAULT 'staged' CHECK (state IN ('staged','ready','deleting','deleted')),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    cleanup_at timestamptz DEFAULT (statement_timestamp()+interval '1 hour'),
    attempts integer NOT NULL DEFAULT 0,
    UNIQUE (project_id,id),
    CHECK ((issue_id IS NULL) <> (doc_id IS NULL)),
    CHECK ((state IN ('ready','deleted')) = (cleanup_at IS NULL)),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (workspace_id,author_id) REFERENCES memberships,
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (project_id,doc_id) REFERENCES docs (project_id,id)
);
CREATE INDEX attachments_issue ON attachments (project_id,issue_id,created_at DESC,id) WHERE state='ready';
CREATE INDEX attachments_doc ON attachments (project_id,doc_id,created_at DESC,id) WHERE state='ready';
CREATE INDEX attachments_cleanup ON attachments (cleanup_at) WHERE state IN ('staged','deleting');

-- A reference retains an image for the current issue or comment, or one immutable page version.
CREATE TABLE attachment_refs (
    project_id uuid NOT NULL,
    attachment_id uuid NOT NULL,
    issue_id uuid,
    comment_id uuid,
    doc_id uuid,
    doc_version bigint,
    CHECK (num_nonnulls(issue_id,comment_id,doc_id)=1),
    CHECK ((doc_id IS NULL)=(doc_version IS NULL)),
    UNIQUE NULLS NOT DISTINCT (project_id,attachment_id,issue_id,comment_id,doc_id,doc_version),
    FOREIGN KEY (project_id,attachment_id) REFERENCES attachments (project_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (project_id,comment_id) REFERENCES comments (project_id,id),
    FOREIGN KEY (project_id,doc_id,doc_version) REFERENCES doc_versions
);
CREATE INDEX attachment_refs_issue ON attachment_refs (project_id,issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX attachment_refs_comment ON attachment_refs (project_id,comment_id) WHERE comment_id IS NOT NULL;
CREATE INDEX attachment_refs_doc ON attachment_refs (project_id,doc_id,doc_version) WHERE doc_id IS NOT NULL;

CREATE TABLE notifications (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    recipient_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    issue_id uuid,
    doc_id uuid,
    comment_id uuid,
    kind text NOT NULL CHECK (length(kind) BETWEEN 1 AND 40),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    read_at timestamptz,
    dismissed_at timestamptz,
    CHECK ((issue_id IS NULL) <> (doc_id IS NULL)),
    CHECK (recipient_id <> actor_id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (workspace_id,recipient_id) REFERENCES memberships,
    FOREIGN KEY (workspace_id,actor_id) REFERENCES memberships,
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (project_id,doc_id) REFERENCES docs (project_id,id),
    FOREIGN KEY (project_id,comment_id,issue_id) REFERENCES comments (project_id,id,issue_id),
    FOREIGN KEY (project_id,comment_id,doc_id) REFERENCES comments (project_id,id,doc_id)
);
CREATE INDEX inbox_recipient ON notifications (workspace_id,recipient_id,id DESC) WHERE dismissed_at IS NULL;
CREATE INDEX inbox_unread ON notifications (workspace_id,recipient_id,id DESC) WHERE dismissed_at IS NULL AND read_at IS NULL;

-- +goose Down
DROP TABLE notifications, attachment_refs, attachments, issue_links, issue_estimates, worklogs,
    issue_watchers, reactions, comment_anchors;
DELETE FROM comments WHERE doc_id IS NOT NULL;
ALTER TABLE comments DROP CONSTRAINT reply_doc, DROP CONSTRAINT reply_issue, DROP CONSTRAINT comment_issue_scope;
ALTER TABLE comments DROP COLUMN doc_id, DROP COLUMN parent_id, ALTER COLUMN issue_id SET NOT NULL;
ALTER TABLE docs DROP CONSTRAINT docs_current;
DROP TABLE doc_issue_refs,doc_versions,docs;
DELETE FROM idempotency_keys WHERE project_id IS NULL AND status IS NOT NULL;
ALTER TABLE idempotency_keys DROP CONSTRAINT retry_completion,
    ADD CONSTRAINT idempotency_keys_check CHECK ((status IS NULL AND response IS NULL) OR
      (status IS NOT NULL AND response IS NOT NULL AND project_id IS NOT NULL));
DELETE FROM role_permissions WHERE permission IN ('doc.write','file.write','link.write','worklog.write');
