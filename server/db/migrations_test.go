package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/pressly/goose/v3/lock"

	"still/db"
	"still/internal/testdb"
)

func TestFoundationMigrations(t *testing.T) {
	pool := testdb.Unmigrated(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	schema, err := db.NewSchema(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	if err := schema.Ready(ctx); err == nil {
		t.Fatal("uninitialized database reported ready")
	}
	checkTableCount := func(want int) {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = current_schema()").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != want {
			t.Fatalf("expected %d tables, found %d", want, count)
		}
	}
	checkTableCount(0) // Readiness must not bootstrap Goose.
	for i := range 2 {
		if err := schema.Up(ctx); err != nil {
			t.Fatalf("migration run %d: %v", i+1, err)
		}
		if err := schema.Ready(ctx); err != nil {
			t.Fatal(err)
		}
		var empty bool
		if err := pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM workspaces)
			AND NOT EXISTS (SELECT FROM users) AND NOT EXISTS (SELECT FROM projects)
			AND NOT EXISTS (SELECT FROM issues)`).Scan(&empty); err != nil || !empty {
			t.Fatalf("unexpected domain data after migration: %v", err)
		}
	}
}

func TestIsolatedMigrationsDoNotWaitOnDeploymentLock(t *testing.T) {
	pool := testdb.Unmigrated(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lock.DefaultLockID); err != nil {
		t.Fatal(err)
	}
	schema, err := db.NewTestSchema(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	if err := schema.Up(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessRejectsIncompatibleHistory(t *testing.T) {
	for name, change := range map[string]string{
		"older":     "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)",
		"newer":     "INSERT INTO goose_db_version (version_id, is_applied) SELECT max(version_id)+1, true FROM goose_db_version",
		"gap":       "DELETE FROM goose_db_version WHERE version_id = 0",
		"unapplied": "UPDATE goose_db_version SET is_applied = false WHERE version_id = 1",
		"duplicate": "INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true)",
	} {
		t.Run(name, func(t *testing.T) {
			pool := testdb.Unmigrated(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			schema, err := db.NewSchema(pool)
			if err != nil {
				t.Fatal(err)
			}
			defer schema.Close()
			if err := schema.Up(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, change); err != nil {
				t.Fatal(err)
			}
			if err := schema.Ready(ctx); err == nil {
				t.Fatal("incompatible database reported ready")
			}
		})
	}
}
