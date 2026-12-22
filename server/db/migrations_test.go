package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Each test owns a fresh schema on the disposable PostgreSQL instance provided
// by ci/test-go.sh. Never fall back to DATABASE_URL or the public schema.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("STILL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set STILL_TEST_DATABASE_URL via ci/test-go.sh for PostgreSQL tests")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || !net.ParseIP(cfg.ConnConfig.Host).IsLoopback() || len(cfg.ConnConfig.Fallbacks) != 0 {
		t.Fatal("expected a single loopback PostgreSQL test address")
	}
	var random [12]byte
	rand.Read(random[:])
	name := "still_test_" + hex.EncodeToString(random[:])
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal("cannot initialize test pool")
	}
	t.Cleanup(pool.Close)
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := pool.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	var current string
	if err := pool.QueryRow(t.Context(), "SELECT current_schema()").Scan(&current); err != nil || current != name {
		t.Fatal("test schema is not active")
	}
	return pool
}

func TestFoundationMigrations(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	schema, err := NewSchema(pool)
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
		checkTableCount(1) // Only Goose's own metadata in M0.
	}
}

func TestReadinessRejectsIncompatibleHistory(t *testing.T) {
	for name, change := range map[string]string{
		"older":     "DELETE FROM goose_db_version WHERE version_id = 1",
		"newer":     "INSERT INTO goose_db_version (version_id, is_applied) VALUES (2, true)",
		"gap":       "DELETE FROM goose_db_version WHERE version_id = 0",
		"unapplied": "UPDATE goose_db_version SET is_applied = false WHERE version_id = 1",
		"duplicate": "INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true)",
	} {
		t.Run(name, func(t *testing.T) {
			pool := testPool(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			schema, err := NewSchema(pool)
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
