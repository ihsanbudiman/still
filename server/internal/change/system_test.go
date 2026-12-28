package change_test

import (
	"context"
	"errors"
	"testing"

	"still/internal/change"
	"still/internal/testdb"
)

func TestRunSystemRevisionAndLocks(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	var ws, user, project string
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ('W') RETURNING id`).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(name,email,password_hash)
		VALUES ('A','a@test.invalid','unused') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO memberships(workspace_id,user_id,role)
		VALUES ($1,$2,'admin') RETURNING workspace_id`, ws, user).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO projects(workspace_id,key,name,lead_id)
		VALUES ($1,'WR','Test',$2) RETURNING id`, ws, user).Scan(&project); err != nil {
		t.Fatal(err)
	}
	var actorUser string
	var actorWorkspace string
	err := change.RunSystem(ctx, pool, ws, user, project, func(ctx context.Context, tx *change.Tx) (bool, error) {
		actorUser = tx.Actor.UserID
		actorWorkspace = tx.Actor.WorkspaceID
		if tx.Actor.Role != "admin" {
			t.Fatalf("role = %q", tx.Actor.Role)
		}
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if actorUser != user || actorWorkspace != ws {
		t.Fatalf("actor = %q %q", actorUser, actorWorkspace)
	}
	var revision int64
	if err := pool.QueryRow(ctx, `SELECT revision FROM projects WHERE id=$1`, project).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("revision after unchanged = %d, err=%v", revision, err)
	}
	err = change.RunSystem(ctx, pool, ws, user, project, func(ctx context.Context, tx *change.Tx) (bool, error) {
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT revision FROM projects WHERE id=$1`, project).Scan(&revision); err != nil || revision != 2 {
		t.Fatalf("revision after changed = %d, err=%v", revision, err)
	}
	boom := errors.New("rollback")
	err = change.RunSystem(ctx, pool, ws, user, project, func(ctx context.Context, tx *change.Tx) (bool, error) {
		return true, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT revision FROM projects WHERE id=$1`, project).Scan(&revision); err != nil || revision != 2 {
		t.Fatalf("failed system change advanced revision: %d", revision)
	}
}
