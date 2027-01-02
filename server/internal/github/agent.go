package github

import (
	"context"
	"errors"
	"net/url"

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
// agent does any paid work. When the repository is completely empty, it creates
// an initial commit on branch so the agent can start from scratch.
func (c *Client) PublishBase(ctx context.Context, r Repo, branch string) (string, error) {
	if _, _, err := c.installationToken(ctx, r.InstallationID, r.ExternalID, PullRequestPermissions()); err != nil {
		return "", err
	}
	sha, found, err := c.branchRef(ctx, r, branch)
	if errors.Is(err, errEmptyRepo) {
		return c.initEmptyRepo(ctx, r, branch)
	}
	if err == nil && !found {
		err = &Error{Code: "not_found"}
	}
	return sha, err
}

// ContinuationBranch checks whether a prior session's branch still exists on
// GitHub and is eligible for another loop (it has an open PR or no PR yet, and
// has not already been merged or closed). Returns the branch HEAD SHA when
// continuable.
func (c *Client) ContinuationBranch(ctx context.Context, r Repo, branch string) (string, bool, error) {
	if !routeValidGitRef(branch) {
		return "", false, nil
	}
	owner, _, ok := splitRepo(r)
	if !ok {
		return "", false, &Error{Code: "not_found"}
	}
	sha, found, err := c.branchRef(ctx, r, branch)
	if errors.Is(err, errEmptyRepo) {
		return "", false, nil
	}
	if err != nil || !found {
		return "", false, err
	}
	var pulls []struct {
		State    string  `json:"state"`
		MergedAt *string `json:"merged_at"`
	}
	query := url.Values{"state": {"all"}, "head": {owner + ":" + branch}, "per_page": {"20"}}
	if _, _, err := c.repoPullsRead(ctx, r, "/pulls?"+query.Encode(), &pulls); err != nil {
		return "", false, err
	}
	if len(pulls) == 0 {
		return sha, true, nil
	}
	for _, pull := range pulls {
		if pull.State == "open" {
			return sha, true, nil
		}
	}
	// Only closed/merged pull requests exist for this branch.
	return "", false, nil
}
