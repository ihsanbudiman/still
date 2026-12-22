package files

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Even a reference on a soft-deleted issue or an old page version retains
// content. The project lock serializes binding and transitions out of ready.
const unreferenced = `NOT EXISTS (SELECT FROM attachment_refs r WHERE r.project_id=a.project_id AND r.attachment_id=a.id)`

// RunCleanup handles abandoned uploads, interrupted deletions and storage
// outages. Bound work per pass, and never print storage or database errors
// containing private object paths.
func RunCleanup(ctx context.Context, pool *pgxpool.Pool, store Store) {
	if store == nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		for range 32 {
			if ctx.Err() != nil {
				return
			}
			worked, err := cleanupOne(ctx, pool, store)
			if err != nil || !worked {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type lease struct {
	id, key, state string
	attempt        int
}

// Claim one row in a single statement. attempts fences stale workers and
// prevents publication even once the cleanup lease itself has expired.
func claim(ctx context.Context, pool *pgxpool.Pool) (lease, error) {
	var l lease
	err := pool.QueryRow(ctx, `WITH candidate AS (
		SELECT a.id FROM attachments a WHERE a.state IN ('staged','deleting') AND a.cleanup_at<=statement_timestamp()
		AND `+unreferenced+` ORDER BY a.cleanup_at,a.id LIMIT 1 FOR UPDATE SKIP LOCKED
	) UPDATE attachments a SET attempts=attempts+1,cleanup_at=statement_timestamp()+interval '2 minutes'
	FROM candidate c WHERE a.id=c.id RETURNING a.id,a.object_key,a.state,a.attempts`).Scan(&l.id, &l.key, &l.state, &l.attempt)
	return l, err
}

const leased = ` WHERE a.id=$1 AND a.attempts=$2 AND a.state=$3 AND a.object_key=$4 AND ` + unreferenced

func cleanupOne(ctx context.Context, pool *pgxpool.Pool, store Store) (bool, error) {
	l, err := claim(ctx, pool)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, l.remove(ctx, pool, store)
}

func (l lease) remove(ctx context.Context, pool *pgxpool.Pool, store Store) error {
	args := []any{l.id, l.attempt, l.state, l.key}
	// A crashed worker can wake after recovery. Recheck ownership before
	// touching storage and fence the completion with the same generation.
	err := pool.QueryRow(ctx, `SELECT 1 FROM attachments a`+leased+` AND a.cleanup_at>statement_timestamp()`, args...).Scan(new(int))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	transfer, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = store.Delete(transfer, l.key)
	cancel()
	var query string
	switch {
	case err != nil:
		query = `UPDATE attachments a SET cleanup_at=statement_timestamp()+least(60,1<<least(attempts,6))*interval '1 minute'`
	case l.state == "staged":
		query = `DELETE FROM attachments a`
	default:
		// Keep a tombstone to reauthorize DELETE receipts after object removal.
		query = `UPDATE attachments a SET state='deleted',cleanup_at=NULL`
	}
	_, err = pool.Exec(ctx, query+leased, args...)
	return err
}
