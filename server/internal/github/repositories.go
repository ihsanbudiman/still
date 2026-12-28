package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
)

func routeProjectVisible(ctx context.Context, tx pgx.Tx, workspaceID, projectID, userID string) (key string, visible bool, err error) {
	if !change.ValidID(projectID) {
		return "", false, nil
	}
	err = tx.QueryRow(ctx, `SELECT p.key,
		(p.visibility='workspace' OR EXISTS (SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$3))
		FROM projects p WHERE p.workspace_id=$1 AND p.id=$2`, workspaceID, projectID, userID).Scan(&key, &visible)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return key, visible, err
}

func routeValidateBaseBranch(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || utf8.RuneCountInString(value) > 255 || !routeValidGitRef(value) {
		return "", change.Invalid("Enter a valid base branch name of 1–255 characters.")
	}
	return value, nil
}

func routeRepositoryLink(d routeDeps) http.HandlerFunc {
	return auth.RequireBrowser(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.LinkGithubRepositoryInput
		id := strings.ToLower(r.PathValue("id"))
		change.Write(w, r, d.pool, change.Mutation{
			Input: &in, Permission: "workspace.admin", Status: http.StatusOK,
			ExclusiveWorkspace: true, ActorScoped: true,
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return routeLinkRepository(ctx, tx, d, id, in)
			},
		})
	})
}

type routeLink struct{ projectID, key, base string }

// routeLinkRepository makes the visible links of a repository match the input.
// The exclusive workspace lock keeps every project write and sync out.
func routeLinkRepository(ctx context.Context, tx *change.Tx, d routeDeps, repoID string, in api.LinkGithubRepositoryInput) (any, error) {
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the repository version.")
	}
	// A missing list must never read as "unlink everything".
	if in.Links == nil || len(in.Links) > 500 {
		return nil, change.Invalid("Provide at most 500 projects to link.")
	}
	if !change.ValidID(repoID) {
		return nil, change.NotFound
	}
	var fullName, defaultBranch string
	var version int64
	err := tx.DB().QueryRow(ctx, `SELECT full_name, default_branch, version
		FROM github_repositories WHERE workspace_id=$1 AND id=$2 FOR UPDATE`,
		tx.Actor.WorkspaceID, repoID).Scan(&fullName, &defaultBranch, &version)
	if err != nil {
		return nil, err
	}
	if version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "This repository has changed. Refresh and try again.")
	}
	wanted := make([]routeLink, 0, len(in.Links))
	seen := map[string]bool{}
	for _, item := range in.Links {
		link := routeLink{projectID: strings.ToLower(strings.TrimSpace(item.ProjectId)), base: defaultBranch}
		if seen[link.projectID] {
			return nil, change.Invalid("List each project at most once.")
		}
		seen[link.projectID] = true
		var visible bool
		link.key, visible, err = routeProjectVisible(ctx, tx.DB(), tx.Actor.WorkspaceID, link.projectID, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
		if !visible {
			return nil, change.NotFound
		}
		if item.BaseBranch != nil {
			link.base = *item.BaseBranch
		}
		if link.base, err = routeValidateBaseBranch(link.base); err != nil {
			return nil, err
		}
		wanted = append(wanted, link)
	}
	// Links the caller cannot see stay out of this comparison, so they stay as they are.
	rows, err := tx.DB().Query(ctx, `SELECT pr.project_id, p.key, pr.base_branch
		FROM github_project_repositories pr JOIN projects p ON p.id=pr.project_id
		WHERE pr.workspace_id=$1 AND pr.repository_id=$2 AND (p.visibility='workspace' OR EXISTS (
			SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$3))
		ORDER BY pr.project_id`, tx.Actor.WorkspaceID, repoID, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	current := map[string]routeLink{}
	removed := []routeLink{}
	var link routeLink
	if _, err := pgx.ForEachRow(rows, []any{&link.projectID, &link.key, &link.base}, func() error {
		current[link.projectID] = link
		if !seen[link.projectID] {
			removed = append(removed, link)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	record := func(projectID *string, category, action, detail string, before, after map[string]any) error {
		_, err := tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			tx.Actor.WorkspaceID, projectID, tx.Actor.UserID, change.Source(ctx, "api"), category, action,
			fullName, routeClip(detail, 500), before, after)
		return err
	}
	state := func(base string) map[string]any { return map[string]any{"linked": true, "baseBranch": base} }
	unlinked := map[string]any{"linked": false, "baseBranch": nil}
	added, rebased := 0, 0
	for _, old := range removed {
		// Its branches and pull requests go with the link. Other projects keep theirs.
		if _, err := tx.DB().Exec(ctx, `DELETE FROM github_project_repositories
			WHERE workspace_id=$1 AND repository_id=$2 AND project_id=$3`,
			tx.Actor.WorkspaceID, repoID, old.projectID); err != nil {
			return nil, err
		}
		if err := record(&old.projectID, "project", "github.repository.unlinked",
			"Unlinked repository "+fullName, state(old.base), unlinked); err != nil {
			return nil, err
		}
	}
	for _, next := range wanted {
		old, linked := current[next.projectID]
		switch {
		case !linked:
			added++
			if _, err := tx.DB().Exec(ctx, `INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
				VALUES($1,$2,$3,$4)`, tx.Actor.WorkspaceID, next.projectID, repoID, next.base); err != nil {
				return nil, err
			}
			if err := record(&next.projectID, "project", "github.repository.linked",
				fmt.Sprintf("Linked %s to %s (base %s)", fullName, next.key, next.base), unlinked, state(next.base)); err != nil {
				return nil, err
			}
		case old.base != next.base:
			rebased++
			if _, err := tx.DB().Exec(ctx, `UPDATE github_project_repositories SET base_branch=$4, updated_at=statement_timestamp()
				WHERE workspace_id=$1 AND repository_id=$2 AND project_id=$3`,
				tx.Actor.WorkspaceID, repoID, next.projectID, next.base); err != nil {
				return nil, err
			}
			if err := record(&next.projectID, "project", "github.repository.base_branch",
				fmt.Sprintf("Changed base branch for %s to %s", fullName, next.base), state(old.base), state(next.base)); err != nil {
				return nil, err
			}
		}
	}

	// A repository without links starts from nothing when it is linked again,
	// and attempts fences a sync that is still running. A new link only asks for
	// a sync: the other projects keep what they already have.
	if _, err := tx.DB().Exec(ctx, `UPDATE github_repositories r SET version=version+1,
		requested_at=CASE WHEN $3 THEN statement_timestamp() ELSE requested_at END,
		sync_due_at=CASE WHEN $3 THEN statement_timestamp() ELSE sync_due_at END
		WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, repoID, added > 0); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE github_repositories r SET branches_etag='', pulls_etag='',
		synced_at=NULL, requested_at=NULL, sync_due_at=statement_timestamp(), leased_until=NULL,
		attempts=attempts+1, failures=0, error_code=''
		WHERE workspace_id=$1 AND id=$2 AND NOT `+linkedRepo, tx.Actor.WorkspaceID, repoID); err != nil {
		return nil, err
	}

	// Every workspace admin can read the workspace rows, and people in one
	// project may not see another, so no row names a project other than its own.
	for _, entry := range []struct {
		count        int
		action, verb string
	}{
		{len(removed), "github.repository.unlinked", "Unlinked %s from %s"},
		{added, "github.repository.linked", "Linked %s to %s"},
		{rebased, "github.repository.base_branch", "Changed the base branch of %s for %s"},
	} {
		if entry.count == 0 {
			continue
		}
		projects := "1 project"
		if entry.count > 1 {
			projects = fmt.Sprintf("%d projects", entry.count)
		}
		if err := record(nil, "workspace", entry.action, fmt.Sprintf(entry.verb, fullName, projects),
			map[string]any{}, map[string]any{"projects": entry.count}); err != nil {
			return nil, err
		}
	}
	return routeConnectionView(ctx, tx.DB(), d.origin, tx.Actor, tx.Actor.WorkspaceID)
}
