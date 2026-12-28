package github

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/idempotency"
	"still/internal/store"
)

type routeDeps struct {
	pool    *pgxpool.Pool
	service *Service
	origin  string
}

// Register mounts the GitHub connection, project and issue routes. The
// webhook route authenticates itself with the App's webhook secret.
func Register(mux *http.ServeMux, pool *pgxpool.Pool, service *Service, origin string) {
	d := routeDeps{pool: pool, service: service, origin: origin}
	mux.HandleFunc("GET /api/v1/admin/github", routeConnectionGet(d))
	mux.HandleFunc("PUT /api/v1/admin/github", routeConnectionSave(d))
	mux.HandleFunc("DELETE /api/v1/admin/github", routeConnectionDelete(d))
	mux.HandleFunc("POST /api/v1/admin/github/sync", routeConnectionSync(d))
	mux.HandleFunc("PUT /api/v1/admin/github/repositories/{id}", routeRepositoryLink(d))
	mux.HandleFunc("GET /api/v1/projects/{key}/github", routeProjectGithubGet(d))
	mux.HandleFunc("PUT /api/v1/projects/{key}/github/rules", routeProjectRulesSave(d))
	mux.HandleFunc("GET /api/v1/issues/{id}/development", routeIssueDevelopmentGet(d))
	mux.HandleFunc("POST /api/v1/issues/{id}/branches", routeIssueBranchCreate(d))
	mux.HandleFunc("POST /api/v1/github/webhook", routeWebhook(d))
}

var errRouteRollback = errors.New("rollback route lookup")

func routeAuthorize(ctx context.Context, tx pgx.Tx, actor access.Actor, projectID, permission string) error {
	ok, err := auth.Current(ctx, tx)
	if err != nil {
		return err
	}
	if !ok {
		return change.Unauthorized
	}
	status, err := access.Check(ctx, tx, actor, projectID, permission)
	if err != nil {
		return err
	}
	switch status {
	case 0:
		return nil
	case http.StatusForbidden:
		return change.Forbidden
	case http.StatusNotFound:
		return change.NotFound
	default:
		return errors.New("unexpected permission status")
	}
}

func routeLockWorkspace(ctx context.Context, tx pgx.Tx, actor access.Actor) error {
	var id string
	if err := tx.QueryRow(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, actor.WorkspaceID).Scan(&id); err != nil {
		return err
	}
	return routeAuthorize(ctx, tx, actor, "", "workspace.admin")
}

func routeLookupWorkspaceReceipt(ctx context.Context, pool *pgxpool.Pool, retry idempotency.Request, keyErr error) (int, []byte, bool, error) {
	var status int
	var body []byte
	var found bool
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		actor := auth.Actor(ctx)
		if err := routeAuthorize(ctx, tx, actor, "", "workspace.admin"); err != nil {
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

func routeResolveIssue(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		return tx.Q.IssueProject(ctx, store.IssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
	}
}
