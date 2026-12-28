-- +goose Up
-- The exact head branch name used for each repository in an agent session,
-- enabling next-loop continuation across sessions on the same issue.
ALTER TABLE agent_session_repositories
    ADD COLUMN branch text CHECK (branch IS NULL OR char_length(branch) BETWEEN 1 AND 255);

-- Short-lived, session-scoped MCP credentials for coding agents. Kept separate
-- from personal_tokens so agent sessions do not count against a person's token
-- limit or appear in the personal token UI.
CREATE TABLE agent_session_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    session_id uuid NOT NULL,
    user_id uuid NOT NULL,
    hash bytea NOT NULL UNIQUE CHECK (octet_length(hash) = 32),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK (expires_at > created_at),
    FOREIGN KEY (project_id, session_id) REFERENCES agent_sessions (project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id)
);

CREATE INDEX agent_session_tokens_session ON agent_session_tokens (session_id);
CREATE INDEX agent_session_tokens_expiry ON agent_session_tokens (expires_at);

-- +goose Down
DROP TABLE agent_session_tokens;
ALTER TABLE agent_session_repositories DROP COLUMN branch;
