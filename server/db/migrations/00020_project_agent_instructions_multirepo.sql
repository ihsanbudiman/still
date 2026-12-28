-- +goose Up
-- What people on a project tell its agents. It has its own version, because
-- every other change in the project moves projects.revision.
ALTER TABLE projects
    ADD COLUMN agent_instructions text NOT NULL DEFAULT '' CHECK (char_length(agent_instructions) <= 10000),
    ADD COLUMN agent_instructions_version bigint NOT NULL DEFAULT 1 CHECK (agent_instructions_version > 0);
-- What this repository is for, in this project.
ALTER TABLE github_project_repositories
    ADD COLUMN agent_notes text NOT NULL DEFAULT '' CHECK (char_length(agent_notes) <= 500);

-- The code an attempt started from: one row for each repository on its machine.
-- agent_sessions keeps the first repository and the first pull request.
CREATE TABLE agent_session_repositories (
    project_id uuid NOT NULL,
    session_id uuid NOT NULL,
    position integer NOT NULL CHECK (position >= 0),
    -- GitHub's ID, like agent_sessions.repository_id. The link may be gone by now.
    repository_id bigint NOT NULL CHECK (repository_id > 0),
    full_name text NOT NULL CHECK (char_length(full_name) BETWEEN 1 AND 200),
    -- The folder on the machine. A dot means that the repository is alone there.
    dir_name text NOT NULL CHECK (dir_name = '.' OR dir_name ~ '^[A-Za-z0-9._][A-Za-z0-9._-]*$' AND dir_name <> '..'),
    base_branch text NOT NULL CHECK (char_length(base_branch) BETWEEN 1 AND 255),
    base_commit text NOT NULL CHECK (base_commit ~ '^[0-9a-f]{40,64}$'),
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 500),
    pull_url text CHECK (char_length(pull_url) <= 500 AND pull_url ~ '^https://'),
    PRIMARY KEY (project_id, session_id, repository_id),
    UNIQUE (project_id, session_id, dir_name),
    UNIQUE (project_id, session_id, position),
    FOREIGN KEY (project_id, session_id) REFERENCES agent_sessions (project_id, id) ON DELETE CASCADE
);

-- A repository that GitHub no longer offers is named by its pull request.
INSERT INTO agent_session_repositories (project_id, session_id, position, repository_id, full_name, dir_name, base_branch, base_commit, pull_url)
SELECT s.project_id, s.id, 0, s.repository_id,
    coalesce(r.full_name, left(substring(s.pull_url FROM '^https://[^/]+/([^/]+/[^/]+)/pull/'), 200), 'repository ' || s.repository_id),
    '.', s.base_branch, s.base_commit, s.pull_url
FROM agent_sessions s
LEFT JOIN github_repositories r ON r.workspace_id = s.workspace_id AND r.external_id = s.repository_id
WHERE s.repository_id IS NOT NULL;

-- +goose Down
-- The version before this one has no place for instructions, and it knows one
-- repository and one pull request in a session.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM projects WHERE agent_instructions <> '')
        OR EXISTS (SELECT FROM github_project_repositories WHERE agent_notes <> '')
        OR EXISTS (SELECT FROM agent_session_repositories WHERE position > 0) THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade projects with agent instructions or agent sessions in several repositories';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE agent_session_repositories;
ALTER TABLE github_project_repositories DROP COLUMN agent_notes;
ALTER TABLE projects
    DROP COLUMN agent_instructions_version,
    DROP COLUMN agent_instructions;
