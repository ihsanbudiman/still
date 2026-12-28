package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/idempotency"
	"still/internal/store"
)

type routeIssueRow struct {
	projectID  string
	projectKey string
	number     int64
	title      string
	issueType  string
}

func routeIssueInfo(ctx context.Context, db routeDB, workspaceID, issueID, projectID string) (routeIssueRow, error) {
	var row routeIssueRow
	err := db.QueryRow(ctx, `SELECT i.project_id, p.key, i.number, i.title, i.type
		FROM issues i JOIN projects p ON p.id=i.project_id
		WHERE i.id=$1 AND i.workspace_id=$2 AND i.deleted_at IS NULL`,
		issueID, workspaceID).Scan(&row.projectID, &row.projectKey, &row.number, &row.title, &row.issueType)
	if err != nil {
		return routeIssueRow{}, err
	}
	if projectID != "" && row.projectID != projectID {
		return routeIssueRow{}, change.NotFound
	}
	return row, nil
}

func routeSuggestedBranch(projectKey string, number int64, title string) string {
	base := projectKey + "-" + strconv.FormatInt(number, 10)
	words := []string{}
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			words = append(words, current.String())
			current.Reset()
		}
	}
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			current.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	if len(words) > 4 {
		words = words[:4]
	}
	if len(words) == 0 {
		return base
	}
	return base + "-" + strings.Join(words, "-")
}

// routeValidGitRef follows git check-ref-format rules for a branch name.
func routeValidGitRef(name string) bool {
	if name == "" || name == "@" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") || strings.Contains(name, "//") || strings.Contains(name, "..") ||
		strings.Contains(name, "@{") || strings.ContainsAny(name, " ~^:?*[\\") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func routeIssueDevelopmentView(ctx context.Context, tx *change.Tx, issueID, projectID string) (api.IssueDevelopment, error) {
	issue, err := routeIssueInfo(ctx, tx.DB(), tx.Actor.WorkspaceID, issueID, projectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return api.IssueDevelopment{}, change.NotFound
		}
		return api.IssueDevelopment{}, err
	}
	out := api.IssueDevelopment{
		SuggestedBranch: routeSuggestedBranch(issue.projectKey, issue.number, issue.title),
		Repositories:    []api.ProjectGithubRepository{},
		Branches:        []api.IssueBranch{},
		Pulls:           []api.IssuePull{},
	}
	if err := tx.DB().QueryRow(ctx, `SELECT
		EXISTS (SELECT FROM github_connections c WHERE c.workspace_id=$1 AND c.app_id IS NOT NULL)
		AND EXISTS (SELECT FROM github_project_repositories pr
			JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
			WHERE pr.workspace_id=$1 AND pr.project_id=$2 AND r.available)`,
		tx.Actor.WorkspaceID, projectID).Scan(&out.Connected); err != nil {
		return api.IssueDevelopment{}, err
	}
	repoRows, err := tx.DB().Query(ctx, `SELECT r.id, r.full_name, r.url, pr.base_branch, r.available, r.synced_at, r.error_code
		FROM github_project_repositories pr
		JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
		WHERE pr.workspace_id=$1 AND pr.project_id=$2 AND r.available
		ORDER BY lower(r.full_name), r.id`, tx.Actor.WorkspaceID, projectID)
	if err != nil {
		return api.IssueDevelopment{}, err
	}
	defer repoRows.Close()
	for repoRows.Next() {
		var item api.ProjectGithubRepository
		var code string
		if err := repoRows.Scan(&item.Id, &item.FullName, &item.Url, &item.BaseBranch, &item.Available, &item.SyncedAt, &code); err != nil {
			return api.IssueDevelopment{}, err
		}
		if code != "" {
			message := Message(code)
			item.Error = &message
		}
		out.Repositories = append(out.Repositories, item)
	}
	if err := repoRows.Err(); err != nil {
		return api.IssueDevelopment{}, err
	}
	branchRows, err := tx.DB().Query(ctx, `SELECT b.name, b.url, r.full_name
		FROM github_branch_issues bi
		JOIN github_branches b ON b.project_id=bi.project_id AND b.repository_id=bi.repository_id AND b.name=bi.name
		JOIN github_repositories r ON r.id=b.repository_id
		WHERE bi.project_id=$1 AND bi.issue_id=$2
		ORDER BY lower(b.name), b.name, r.full_name, r.id`, projectID, issueID)
	if err != nil {
		return api.IssueDevelopment{}, err
	}
	defer branchRows.Close()
	for branchRows.Next() {
		var item api.IssueBranch
		if err := branchRows.Scan(&item.Name, &item.Url, &item.Repository); err != nil {
			return api.IssueDevelopment{}, err
		}
		out.Branches = append(out.Branches, item)
	}
	if err := branchRows.Err(); err != nil {
		return api.IssueDevelopment{}, err
	}
	pullRows, err := tx.DB().Query(ctx, `SELECT p.number, p.title, p.url, r.full_name, p.head_branch,
		p.state, p.draft, p.checks, p.updated_at
		FROM github_pull_issues pi
		JOIN github_pulls p ON p.project_id=pi.project_id AND p.repository_id=pi.repository_id AND p.number=pi.number
		JOIN github_repositories r ON r.id=p.repository_id
		WHERE pi.project_id=$1 AND pi.issue_id=$2
		ORDER BY CASE WHEN p.state='open' THEN 0 ELSE 1 END, p.updated_at DESC, p.number DESC, r.id`,
		projectID, issueID)
	if err != nil {
		return api.IssueDevelopment{}, err
	}
	defer pullRows.Close()
	for pullRows.Next() {
		var item api.IssuePull
		var state, checks string
		var draft bool
		if err := pullRows.Scan(&item.Number, &item.Title, &item.Url, &item.Repository, &item.Branch,
			&state, &draft, &checks, &item.UpdatedAt); err != nil {
			return api.IssueDevelopment{}, err
		}
		if state == "open" && draft {
			item.State = api.GithubPullDraft
		} else {
			item.State = api.GithubPullState(state)
		}
		item.Checks = api.GithubChecks(checks)
		item.UpdatedAt = item.UpdatedAt.UTC()
		out.Pulls = append(out.Pulls, item)
	}
	return out, pullRows.Err()
}

func routeIssueDevelopmentGet(d routeDeps) http.HandlerFunc {
	return auth.Require(d.pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, d.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			id := strings.ToLower(r.PathValue("id"))
			if !change.ValidID(id) {
				return nil, change.NotFound
			}
			projectID, err := tx.Q.IssueProject(ctx, store.IssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
			if err != nil {
				return nil, err
			}
			if err := tx.Check(ctx, projectID, "project.read"); err != nil {
				return nil, err
			}
			return routeIssueDevelopmentView(ctx, tx, id, projectID)
		})
	})
}

func routeLookupIssueReceipt(ctx context.Context, pool *pgxpool.Pool, issueID string, retry idempotency.Request, keyErr error) (int, []byte, bool, error) {
	var status int
	var body []byte
	var found bool
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		actor := auth.Actor(ctx)
		if !change.ValidID(issueID) {
			return change.NotFound
		}
		projectID, err := store.New(tx).IssueProject(ctx, store.IssueProjectParams{WorkspaceID: actor.WorkspaceID, ID: issueID})
		if err != nil {
			return err
		}
		if err := routeAuthorize(ctx, tx, actor, projectID, "issue.write"); err != nil {
			return err
		}
		if keyErr != nil {
			return keyErr
		}
		row, err := retry.Claim(ctx, store.New(tx), actor)
		if err != nil {
			return err
		}
		if row.Status.Valid {
			status = int(row.Status.Int32)
			body = append([]byte(nil), row.Response...)
			found = true
		}
		return errRouteRollback
	})
	if errors.Is(err, errRouteRollback) {
		err = nil
	}
	return status, body, found, err
}

func routeValidateBranchInput(issue routeIssueRow, in api.CreateIssueBranchInput) (string, error) {
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 200 || !routeValidGitRef(in.Name) {
		return "", change.Invalid("Enter a valid Git branch name.")
	}
	key := issue.projectKey + "-" + strconv.FormatInt(issue.number, 10)
	if !slices.Contains(Keys(issue.projectKey, in.Name), issue.number) {
		return "", change.Invalid("Include " + key + " in the branch name.")
	}
	repoID := strings.ToLower(strings.TrimSpace(in.RepositoryId))
	if !change.ValidID(repoID) {
		return "", change.Invalid("Choose a repository linked to this project.")
	}
	return repoID, nil
}

func routeIssueBranchCreate(d routeDeps) http.HandlerFunc {
	return auth.Require(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.CreateIssueBranchInput
		if !httpx.Decode(w, r, &in) {
			return
		}
		id := strings.ToLower(r.PathValue("id"))
		retry, keyErr := idempotency.New(r, &in)
		status, body, found, err := routeLookupIssueReceipt(r.Context(), d.pool, id, retry, keyErr)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if found {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}
		ctx := r.Context()
		actor := auth.Actor(ctx)
		var issue routeIssueRow
		var repoID string
		var clientRepo Repo
		var baseBranch string
		var client *Client
		err = pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if !change.ValidID(id) {
				return change.NotFound
			}
			projectID, err := store.New(tx).IssueProject(ctx, store.IssueProjectParams{WorkspaceID: actor.WorkspaceID, ID: id})
			if err != nil {
				return err
			}
			if err := routeAuthorize(ctx, tx, actor, projectID, "issue.write"); err != nil {
				return err
			}
			issue, err = routeIssueInfo(ctx, tx, actor.WorkspaceID, id, projectID)
			if err != nil {
				return err
			}
			if issue.issueType == string(api.Epic) {
				return change.Invalid("Epics cannot have branches.")
			}
			repoID, err = routeValidateBranchInput(issue, in)
			if err != nil {
				return err
			}
			var available bool
			err = tx.QueryRow(ctx, `SELECT r.external_id, r.installation_id, r.full_name, r.url, r.default_branch, pr.base_branch, r.available
				FROM github_project_repositories pr
				JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
				WHERE pr.workspace_id=$1 AND pr.repository_id=$2 AND pr.project_id=$3`,
				actor.WorkspaceID, repoID, projectID).
				Scan(&clientRepo.ExternalID, &clientRepo.InstallationID, &clientRepo.FullName, &clientRepo.URL,
					&clientRepo.DefaultBranch, &baseBranch, &available)
			if errors.Is(err, pgx.ErrNoRows) {
				return change.NotFound
			}
			if err != nil {
				return err
			}
			if !available {
				return change.Conflict("repository_unavailable", "This repository is not available.")
			}
			client, err = d.service.Client(ctx, tx, actor.WorkspaceID)
			if err != nil {
				if errors.Is(err, ErrNotConnected) {
					return change.Conflict("not_connected", "Connect GitHub before creating a branch.")
				}
				if errors.Is(err, ErrKeyUnavailable) {
					return change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before using GitHub.")
				}
				return err
			}
			return nil
		})
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		ghCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		branch, ghErr := client.CreateBranch(ghCtx, clientRepo, baseBranch, in.Name)
		cancel()
		exists := false
		if ghErr != nil {
			if routeGitHubExists(ghErr) {
				exists = true
			} else {
				routeRespondGitHubError(w, ghErr)
				return
			}
		} else if branch.Name == "" {
			branch.Name = in.Name
		}
		change.WritePrepared(w, r, d.pool, change.Mutation{
			Input: &in, Status: http.StatusCreated, Permission: "issue.write", Resolve: routeResolveIssue(id),
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				row, err := routeIssueInfo(ctx, tx.DB(), tx.Actor.WorkspaceID, id, tx.ProjectID)
				if err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						return nil, change.NotFound
					}
					return nil, err
				}
				if row.issueType == string(api.Epic) {
					return nil, change.Invalid("Epics cannot have branches.")
				}
				var linked bool
				if err := tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_branch_issues
					WHERE project_id=$1 AND repository_id=$2 AND name=$3 AND issue_id=$4)`,
					tx.ProjectID, repoID, in.Name, id).Scan(&linked); err != nil {
					return nil, err
				}
				if exists {
					if !linked {
						return nil, change.Conflict("branch_exists", "A branch with this name already exists.")
					}
					return routeIssueDevelopmentView(ctx, tx, id, tx.ProjectID)
				}
				if !linked {
					if err := StoreCreatedBranch(ctx, tx, repoID, branch, id); err != nil {
						return nil, err
					}
				} else {
					if _, err := tx.DB().Exec(ctx, `INSERT INTO github_branches(project_id, repository_id, name, url)
						VALUES($1,$2,$3,$4)
						ON CONFLICT (project_id, repository_id, name) DO UPDATE SET url=EXCLUDED.url`,
						tx.ProjectID, repoID, branch.Name, branch.URL); err != nil {
						return nil, err
					}
				}
				return routeIssueDevelopmentView(ctx, tx, id, tx.ProjectID)
			},
		})
	})
}
