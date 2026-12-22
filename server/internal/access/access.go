// Package access implements workspace role checks and project visibility.
package access

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

type Actor struct {
	WorkspaceID string
	UserID      string
	Role        string
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Check uses the current membership, never a cached role or the project's lead.
// An empty projectID denotes a workspace-level operation (e.g. list projects).
func Check(ctx context.Context, db querier, actor Actor, projectID, permission string) (int, error) {
	const query = `SELECT EXISTS (
			SELECT FROM role_permissions WHERE role = m.role AND permission = $4
		)
		FROM memberships m
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.active
		AND ($3::uuid IS NULL OR EXISTS (
			SELECT FROM projects p WHERE p.workspace_id = m.workspace_id AND p.id = $3
			AND (p.visibility = 'workspace' OR EXISTS (
				SELECT FROM project_access a WHERE a.project_id = p.id AND a.user_id = m.user_id
			))
		))`
	var project *string
	if projectID != "" {
		project = &projectID
	}
	var allowed bool
	err := db.QueryRow(ctx, query, actor.WorkspaceID, actor.UserID, project, permission).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return http.StatusNotFound, nil
	}
	if err != nil {
		return 0, err
	}
	if !allowed {
		return http.StatusForbidden, nil
	}
	return 0, nil
}
