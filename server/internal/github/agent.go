package github

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// LinkedRepo is a repository as one project uses it.
type LinkedRepo struct {
	Repo
	BaseBranch string
	// Notes say what the project uses the repository for.
	Notes string
}

// LinkedRepositories returns the repositories linked to the project that the App
// can read now, in the order the project settings show them.
func (s *Service) LinkedRepositories(ctx context.Context, workspaceID, projectID string) ([]LinkedRepo, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.external_id,r.installation_id,r.full_name,r.url,r.default_branch,pr.base_branch,pr.agent_notes
		FROM github_project_repositories pr
		JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
		WHERE pr.workspace_id=$1 AND pr.project_id=$2 AND r.available
		ORDER BY lower(r.full_name),r.id`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (LinkedRepo, error) {
		var r LinkedRepo
		return r, row.Scan(&r.ExternalID, &r.InstallationID, &r.FullName, &r.URL, &r.DefaultBranch, &r.BaseBranch, &r.Notes)
	})
}

// PublishBase returns the commit a branch points at. It asks for the write
// access PublishDraftPull needs, so missing permissions show up before an
// agent does any paid work.
func (c *Client) PublishBase(ctx context.Context, r Repo, branch string) (string, error) {
	if _, _, err := c.installationToken(ctx, r.InstallationID, r.ExternalID, PullRequestPermissions()); err != nil {
		return "", err
	}
	sha, found, err := c.branchRef(ctx, r, branch)
	if err == nil && !found {
		err = &Error{Code: "not_found"}
	}
	return sha, err
}
