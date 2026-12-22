// Package testdb creates disposable PostgreSQL schemas for integration tests.
package testdb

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

	"still/db"
)

// Each test owns a fresh schema on the disposable PostgreSQL instance provided
// by ci/test-go.sh. Never fall back to DATABASE_URL or the public schema.
func Unmigrated(t *testing.T) *pgxpool.Pool {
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

func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := Unmigrated(t)
	schema, err := db.NewTestSchema(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := schema.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return pool
}
