package github

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotConnected = errors.New("GitHub is not connected")

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type cachedClient struct {
	digest [sha256.Size]byte
	client *Client
}

type Service struct {
	Pool    *pgxpool.Pool
	Options Options

	mu      sync.Mutex
	clients map[string]cachedClient
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	return &Service{Pool: pool, Options: o, clients: map[string]cachedClient{}}
}

func connectionDigest(appID int64, ciphertext []byte) [sha256.Size]byte {
	h := sha256.New()
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(appID))
	_, _ = h.Write(buf[:])
	_, _ = fmt.Fprintf(h, "%d:", len(ciphertext))
	_, _ = h.Write(ciphertext)
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}

func (s *Service) evictClient(workspaceID string) {
	s.mu.Lock()
	delete(s.clients, workspaceID)
	s.mu.Unlock()
}

// Client returns the cached GitHub client for a workspace's saved connection.
func (s *Service) Client(ctx context.Context, db querier, workspaceID string) (*Client, error) {
	var appID *int64
	var sealed []byte
	err := db.QueryRow(ctx, `SELECT app_id, private_key_ciphertext FROM github_connections WHERE workspace_id=$1`, workspaceID).
		Scan(&appID, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	if appID == nil || len(sealed) == 0 {
		return nil, ErrNotConnected
	}
	digest := connectionDigest(*appID, sealed)
	s.mu.Lock()
	if s.clients != nil {
		if entry, ok := s.clients[workspaceID]; ok && entry.digest == digest {
			s.mu.Unlock()
			return entry.client, nil
		}
	}
	s.mu.Unlock()
	pemBytes, err := Open(workspaceID, "private-key", sealed)
	if err != nil {
		s.evictClient(workspaceID)
		return nil, err
	}
	client, err := NewClient(*appID, []byte(pemBytes), s.Options)
	if err != nil {
		s.evictClient(workspaceID)
		return nil, err
	}
	s.mu.Lock()
	if s.clients == nil {
		s.clients = map[string]cachedClient{}
	}
	s.clients[workspaceID] = cachedClient{digest: digest, client: client}
	s.mu.Unlock()
	return client, nil
}

type connectionLease struct {
	workspaceID string
	appID       int64
	attempts    int64
	version     int64
	requestedAt *time.Time
	connectedBy string
}

func (s *Service) claimConnection(ctx context.Context, workspaceID string, explicit bool) (connectionLease, bool, error) {
	var l connectionLease
	if explicit {
		err := s.Pool.QueryRow(ctx, `UPDATE github_connections c
			SET leased_until = statement_timestamp() + interval '5 minutes', attempts = attempts + 1
			WHERE c.workspace_id = $1 AND c.app_id IS NOT NULL
			AND (c.leased_until IS NULL OR c.leased_until <= statement_timestamp())
			RETURNING c.workspace_id, c.app_id, c.attempts, c.version, c.requested_at, coalesce(c.connected_by::text, '')`,
			workspaceID).
			Scan(&l.workspaceID, &l.appID, &l.attempts, &l.version, &l.requestedAt, &l.connectedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return connectionLease{}, false, nil
		}
		if err != nil {
			return connectionLease{}, false, err
		}
		return l, true, nil
	}
	err := s.Pool.QueryRow(ctx, `WITH candidate AS (
		SELECT c.workspace_id FROM github_connections c
		WHERE c.app_id IS NOT NULL
		AND (c.leased_until IS NULL OR c.leased_until <= statement_timestamp())
		AND (c.sync_due_at <= statement_timestamp()
			OR (c.requested_at IS NOT NULL AND c.error_code = '' AND (c.synced_at IS NULL OR c.synced_at < statement_timestamp() - interval '10 seconds')))
		ORDER BY COALESCE(c.requested_at, c.sync_due_at), c.workspace_id
		LIMIT 1 FOR UPDATE SKIP LOCKED
	)
	UPDATE github_connections c
	SET leased_until = statement_timestamp() + interval '5 minutes', attempts = attempts + 1
	FROM candidate WHERE c.workspace_id = candidate.workspace_id
	RETURNING c.workspace_id, c.app_id, c.attempts, c.version, c.requested_at, coalesce(c.connected_by::text, '')`).
		Scan(&l.workspaceID, &l.appID, &l.attempts, &l.version, &l.requestedAt, &l.connectedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return connectionLease{}, false, nil
	}
	if err != nil {
		return connectionLease{}, false, err
	}
	return l, true, nil
}

func (s *Service) refreshLease(ctx context.Context, lease connectionLease) error {
	// Stop before the lease ends, so a slow refresh reports an error.
	fetchCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	client, err := s.Client(fetchCtx, s.Pool, lease.workspaceID)
	if err != nil {
		return err
	}
	app, err := client.App(fetchCtx)
	if err != nil {
		return err
	}
	if app.ID != lease.appID {
		return &Error{Code: "bad_response"}
	}
	repos, err := client.Repositories(fetchCtx)
	if err != nil {
		return err
	}
	return s.applyConnection(ctx, lease, app, repos)
}

func (s *Service) applyConnection(ctx context.Context, lease connectionLease, app App, repos []Repo) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var appID *int64
		var attempts, version int64
		var leasedOK bool
		err := tx.QueryRow(ctx, `SELECT app_id, attempts, version,
			(leased_until IS NOT NULL AND leased_until > statement_timestamp())
			FROM github_connections WHERE workspace_id=$1 FOR UPDATE`, lease.workspaceID).
			Scan(&appID, &attempts, &version, &leasedOK)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if attempts != lease.attempts {
			return nil
		}
		if !leasedOK {
			return errLeaseLost
		}
		if appID == nil || *appID != lease.appID || version != lease.version {
			_, err := tx.Exec(ctx, `UPDATE github_connections SET leased_until=NULL
				WHERE workspace_id=$1 AND attempts=$2`, lease.workspaceID, lease.attempts)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE github_connections SET
			app_name=$2, app_url=$3, synced_at=statement_timestamp(),
			leased_until=NULL, error_code='', failures=0,
			requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $4::timestamptz THEN NULL ELSE requested_at END,
			sync_due_at = statement_timestamp() + interval '1 hour'
			WHERE workspace_id=$1`, lease.workspaceID, routeClip(app.Name, 200), routeClip(app.URL, 500), lease.requestedAt); err != nil {
			return err
		}
		ids := make([]int64, 0, len(repos))
		for _, r := range repos {
			ids = append(ids, r.ExternalID)
			if _, err := tx.Exec(ctx, `INSERT INTO github_repositories
				(workspace_id,external_id,installation_id,full_name,url,default_branch,available)
				VALUES ($1,$2,$3,$4,$5,$6,true)
				ON CONFLICT (workspace_id,external_id) DO UPDATE SET
					installation_id=EXCLUDED.installation_id, full_name=EXCLUDED.full_name,
					url=EXCLUDED.url, default_branch=EXCLUDED.default_branch, available=true`,
				lease.workspaceID, r.ExternalID, r.InstallationID, r.FullName, r.URL, r.DefaultBranch); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE github_repositories SET available=false
			WHERE workspace_id=$1 AND NOT (external_id = ANY($2::bigint[]))`, lease.workspaceID, ids)
		return err
	})
}

func (s *Service) failConnection(ctx context.Context, lease connectionLease, err error) {
	if ctx.Err() != nil {
		return
	}
	code, retryAt := errorInfo(err)
	if code == "rate_limited" {
		if retryAt.IsZero() {
			retryAt = time.Now().Add(time.Minute)
		}
		_, _ = s.Pool.Exec(ctx, `UPDATE github_connections SET
			leased_until=NULL, error_code=$2, sync_due_at=$3,
			requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $4::timestamptz THEN NULL ELSE requested_at END
			WHERE workspace_id=$1 AND attempts=$5 AND version=$6`,
			lease.workspaceID, code, retryAt, lease.requestedAt, lease.attempts, lease.version)
		return
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE github_connections SET
		leased_until=NULL, error_code=$2, failures=failures+1,
		sync_due_at=statement_timestamp()+least(60, 1 << least(failures, 6)) * interval '1 minute',
		requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $4::timestamptz THEN NULL ELSE requested_at END
		WHERE workspace_id=$1 AND attempts=$3 AND version=$5`,
		lease.workspaceID, code, lease.attempts, lease.requestedAt, lease.version)
}

// RefreshConnection fetches the App and its repositories now and upserts them.
// Network calls happen outside any transaction.
func (s *Service) RefreshConnection(ctx context.Context, workspaceID string) error {
	lease, ok, err := s.claimConnection(ctx, workspaceID, true)
	if err != nil {
		return err
	}
	if !ok {
		var appID *int64
		err := s.Pool.QueryRow(ctx, `SELECT app_id FROM github_connections WHERE workspace_id=$1`, workspaceID).Scan(&appID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && appID == nil) {
			return ErrNotConnected
		}
		if err != nil {
			return err
		}
		return nil
	}
	if err := s.refreshLease(ctx, lease); err != nil {
		s.failConnection(ctx, lease, err)
		return err
	}
	return nil
}

func (s *Service) refreshOne(ctx context.Context) (bool, error) {
	lease, ok, err := s.claimConnection(ctx, "", false)
	if err != nil || !ok {
		return false, err
	}
	if err := s.refreshLease(ctx, lease); err != nil {
		s.failConnection(ctx, lease, err)
		return true, err
	}
	return true, nil
}
