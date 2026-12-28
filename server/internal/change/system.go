package change

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/store"
)

// RunSystem runs one automatic change under the same lock order as an
// ordinary project write: workspace first, then the project. The caller's
// apply function holds the project lock for its whole transaction.
func RunSystem(ctx context.Context, pool *pgxpool.Pool, workspaceID, userID, projectID string, apply func(context.Context, *Tx) (changed bool, err error)) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, "SELECT id FROM workspaces WHERE id=$1 FOR SHARE", workspaceID).Scan(&id); err != nil {
			return err
		}
		var role string
		if err := tx.QueryRow(ctx, `SELECT role FROM memberships WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID).Scan(&role); err != nil {
			return err
		}
		t := &Tx{Actor: access.Actor{WorkspaceID: workspaceID, UserID: userID, Role: role}, Q: store.New(tx), db: tx, ProjectID: projectID}
		if _, err := t.Q.LockProject(ctx, store.LockProjectParams{WorkspaceID: workspaceID, ID: projectID}); err != nil {
			return err
		}
		changed, err := apply(ctx, t)
		if err != nil {
			return err
		}
		if changed {
			return t.Q.AdvanceRevision(ctx, projectID)
		}
		return nil
	})
}
