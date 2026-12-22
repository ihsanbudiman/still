package httpserver

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/cache"
	"still/internal/change"
	"still/internal/metrics"
)

func registerOperations(mux *http.ServeMux, pool *pgxpool.Pool, m *metrics.Monitor, c cache.Store, storage bool) {
	mux.HandleFunc("GET /api/v1/admin/operations", auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := tx.Check(ctx, "", "workspace.admin"); err != nil {
				return nil, err
			}
			out := m.Snapshot()
			stat := pool.Stat()
			out.Database = api.DatabaseStats{
				InUse: int(stat.AcquiredConns()), Capacity: int(stat.MaxConns()), Acquisitions: stat.AcquireCount(),
				Queued: stat.EmptyAcquireCount(), QueueMs: stat.EmptyAcquireWaitTime().Milliseconds(), Cancelled: stat.CanceledAcquireCount(),
			}
			if reporter, ok := c.(interface{ Metrics() cache.Metrics }); ok {
				counts := reporter.Metrics()
				out.Cache = api.CacheStats{
					Configured: true, Bypassing: counts.Open, Hits: int64(counts.Hits), Misses: int64(counts.Misses),
					Writes: int64(counts.Writes), Rejected: int64(counts.Rejected), Failures: int64(counts.Failures),
					Bypassed: int64(counts.Bypassed), Recoveries: int64(counts.Recoveries),
				}
			}
			q := &out.Cleanup
			q.Configured = storage
			err := tx.DB().QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE a.cleanup_at<=now()),
                count(*) FILTER(WHERE a.attempts>0),
                greatest(0,extract(epoch FROM now()-min(a.cleanup_at))::bigint)
                FROM attachments a JOIN projects p ON p.id=a.project_id AND p.workspace_id=a.workspace_id
                WHERE a.workspace_id=$1 AND a.state IN ('staged','deleting') AND
                (p.visibility='workspace' OR EXISTS(SELECT FROM project_access g WHERE g.project_id=p.id AND g.user_id=$2))`,
				tx.Actor.WorkspaceID, tx.Actor.UserID).Scan(&q.Pending, &q.Due, &q.Retried, &q.OldestDueSeconds)
			return out, err
		})
	}))
}
