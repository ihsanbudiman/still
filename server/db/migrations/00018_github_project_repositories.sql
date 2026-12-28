-- +goose Up
ALTER TABLE github_repositories
    ADD CONSTRAINT github_repositories_workspace_id_id_key UNIQUE (workspace_id, id);

CREATE TABLE github_project_repositories (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    repository_id uuid NOT NULL,
    base_branch text NOT NULL CHECK (length(base_branch) BETWEEN 1 AND 255),
    -- Code that already existed when the repository was linked to this project never moves an issue.
    baselined_at timestamptz,
    -- Issues in the project at the last sync. New ones may match code seen before.
    known_issues bigint NOT NULL DEFAULT 0 CHECK (known_issues >= 0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (project_id, repository_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, repository_id) REFERENCES github_repositories (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX github_project_repositories_repo ON github_project_repositories (repository_id, project_id);

INSERT INTO github_project_repositories (workspace_id, project_id, repository_id, base_branch, baselined_at, known_issues)
SELECT workspace_id, project_id, id, base_branch, baselined_at, known_issues
FROM github_repositories
WHERE project_id IS NOT NULL;

-- Re-point github_branches and github_pulls to github_project_repositories and
-- key them per project so two projects sharing a repository can match the same branch or PR.
ALTER TABLE github_branch_issues
    DROP CONSTRAINT github_branch_issues_project_id_repository_id_name_fkey,
    DROP CONSTRAINT github_branch_issues_pkey;
ALTER TABLE github_branches
    DROP CONSTRAINT github_branches_project_id_repository_id_fkey,
    DROP CONSTRAINT github_branches_pkey,
    DROP CONSTRAINT github_branches_project_id_repository_id_name_key,
    ADD PRIMARY KEY (project_id, repository_id, name),
    ADD CONSTRAINT github_branches_project_id_repository_id_fkey
        FOREIGN KEY (project_id, repository_id) REFERENCES github_project_repositories (project_id, repository_id) ON DELETE CASCADE;
ALTER TABLE github_branch_issues
    ADD PRIMARY KEY (project_id, repository_id, name, issue_id),
    ADD CONSTRAINT github_branch_issues_project_id_repository_id_name_fkey
        FOREIGN KEY (project_id, repository_id, name) REFERENCES github_branches (project_id, repository_id, name) ON DELETE CASCADE;

ALTER TABLE github_pull_issues
    DROP CONSTRAINT github_pull_issues_project_id_repository_id_number_fkey,
    DROP CONSTRAINT github_pull_issues_pkey;
ALTER TABLE github_pulls
    DROP CONSTRAINT github_pulls_project_id_repository_id_fkey,
    DROP CONSTRAINT github_pulls_pkey,
    DROP CONSTRAINT github_pulls_project_id_repository_id_number_key,
    ADD PRIMARY KEY (project_id, repository_id, number),
    ADD CONSTRAINT github_pulls_project_id_repository_id_fkey
        FOREIGN KEY (project_id, repository_id) REFERENCES github_project_repositories (project_id, repository_id) ON DELETE CASCADE;
ALTER TABLE github_pull_issues
    ADD PRIMARY KEY (project_id, repository_id, number, issue_id),
    ADD CONSTRAINT github_pull_issues_project_id_repository_id_number_fkey
        FOREIGN KEY (project_id, repository_id, number) REFERENCES github_pulls (project_id, repository_id, number) ON DELETE CASCADE;

DROP INDEX github_repositories_due;
ALTER TABLE github_repositories
    DROP CONSTRAINT github_repositories_workspace_id_project_id_fkey,
    DROP CONSTRAINT github_repositories_project_id_id_key,
    DROP COLUMN project_id,
    DROP COLUMN base_branch,
    DROP COLUMN baselined_at,
    DROP COLUMN known_issues;
CREATE INDEX github_repositories_due ON github_repositories (sync_due_at, id) WHERE available;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT repository_id FROM github_project_repositories
        GROUP BY repository_id HAVING count(*) > 1
    ) THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade a workspace where a GitHub repository is linked to multiple projects';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP INDEX github_repositories_due;
ALTER TABLE github_repositories
    ADD COLUMN project_id uuid,
    ADD COLUMN base_branch text CHECK (length(base_branch) BETWEEN 1 AND 255),
    ADD COLUMN baselined_at timestamptz,
    ADD COLUMN known_issues bigint NOT NULL DEFAULT 0,
    ADD CONSTRAINT github_repositories_project_id_id_key UNIQUE (project_id, id),
    ADD CONSTRAINT github_repositories_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
    ADD CHECK ((project_id IS NULL) = (base_branch IS NULL));

UPDATE github_repositories r
SET project_id = pr.project_id,
    base_branch = pr.base_branch,
    baselined_at = pr.baselined_at,
    known_issues = pr.known_issues
FROM github_project_repositories pr
WHERE pr.repository_id = r.id;

CREATE INDEX github_repositories_due ON github_repositories (sync_due_at, id) WHERE project_id IS NOT NULL AND available;

ALTER TABLE github_pull_issues
    DROP CONSTRAINT github_pull_issues_project_id_repository_id_number_fkey,
    DROP CONSTRAINT github_pull_issues_pkey;
ALTER TABLE github_pulls
    DROP CONSTRAINT github_pulls_project_id_repository_id_fkey,
    DROP CONSTRAINT github_pulls_pkey,
    ADD PRIMARY KEY (repository_id, number),
    ADD CONSTRAINT github_pulls_project_id_repository_id_number_key UNIQUE (project_id, repository_id, number),
    ADD CONSTRAINT github_pulls_project_id_repository_id_fkey
        FOREIGN KEY (project_id, repository_id) REFERENCES github_repositories (project_id, id) ON DELETE CASCADE;
ALTER TABLE github_pull_issues
    ADD PRIMARY KEY (repository_id, number, issue_id),
    ADD CONSTRAINT github_pull_issues_project_id_repository_id_number_fkey
        FOREIGN KEY (project_id, repository_id, number) REFERENCES github_pulls (project_id, repository_id, number) ON DELETE CASCADE;

ALTER TABLE github_branch_issues
    DROP CONSTRAINT github_branch_issues_project_id_repository_id_name_fkey,
    DROP CONSTRAINT github_branch_issues_pkey;
ALTER TABLE github_branches
    DROP CONSTRAINT github_branches_project_id_repository_id_fkey,
    DROP CONSTRAINT github_branches_pkey,
    ADD PRIMARY KEY (repository_id, name),
    ADD CONSTRAINT github_branches_project_id_repository_id_name_key UNIQUE (project_id, repository_id, name),
    ADD CONSTRAINT github_branches_project_id_repository_id_fkey
        FOREIGN KEY (project_id, repository_id) REFERENCES github_repositories (project_id, id) ON DELETE CASCADE;
ALTER TABLE github_branch_issues
    ADD PRIMARY KEY (repository_id, name, issue_id),
    ADD CONSTRAINT github_branch_issues_project_id_repository_id_name_fkey
        FOREIGN KEY (project_id, repository_id, name) REFERENCES github_branches (project_id, repository_id, name) ON DELETE CASCADE;

DROP TABLE github_project_repositories;
ALTER TABLE github_repositories DROP CONSTRAINT github_repositories_workspace_id_id_key;
