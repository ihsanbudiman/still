// Package db owns Still's embedded schema and migration compatibility check.
package db

import (
	"context"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Schema struct {
	pool     *pgxpool.Pool
	provider *goose.Provider
	versions []int64
}

func NewSchema(pool *pgxpool.Pool) (*Schema, error) {
	return newSchema(pool, lock.DefaultLockID)
}

// NewTestSchema isolates the database-wide advisory lock for each disposable
// testdb schema. All migrators of the same schema still share a lock.
func NewTestSchema(pool *pgxpool.Pool) (*Schema, error) {
	name := pool.Config().ConnConfig.RuntimeParams["search_path"]
	suffix, ok := strings.CutPrefix(name, "still_test_")
	id, err := hex.DecodeString(suffix)
	if !ok || err != nil || len(id) != 12 {
		return nil, errors.New("expected an isolated test schema")
	}
	return newSchema(pool, int64(binary.BigEndian.Uint64(id)))
}

func newSchema(pool *pgxpool.Pool, lockID int64) (*Schema, error) {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(lockID))
	if err != nil {
		return nil, err
	}
	conn := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files, goose.WithSessionLocker(locker))
	if err != nil {
		conn.Close()
		return nil, err
	}

	versions := []int64{0} // Goose's initial row.
	for _, source := range provider.ListSources() {
		versions = append(versions, source.Version)
	}
	return &Schema{pool: pool, provider: provider, versions: versions}, nil
}

// Close releases the SQL adapter, not the caller's pool.
func (s *Schema) Close() error {
	return s.provider.Close()
}

func (s *Schema) Up(ctx context.Context) error {
	if _, err := s.provider.Up(ctx); err != nil {
		return err
	}
	return s.Ready(ctx)
}

// Ready never initializes or updates the version table. Compare every
// migration, not just the maximum, so gaps and newer schemas both fail.
func (s *Schema) Ready(ctx context.Context) error {
	const query = `SELECT array_agg(version_id ORDER BY version_id) = $1::bigint[]
			AND bool_and(is_applied) FROM goose_db_version`
	var compatible bool
	if err := s.pool.QueryRow(ctx, query, s.versions).Scan(&compatible); err != nil {
		return err
	}
	if !compatible {
		return errors.New("database migration history does not match this build")
	}
	return nil
}
