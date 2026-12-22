// Package idempotency stores the response in the same transaction as the
// mutation. Callers must authorize the target before using a saved response.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"still/internal/access"
	"still/internal/store"
)

var (
	ErrKey   = errors.New("expected a single Idempotency-Key of 1–128 characters")
	ErrReuse = errors.New("key already used for a different request")
)

type Request struct {
	key         string
	fingerprint [sha256.Size]byte
}

// Committed only tests the exact receipt. It does not claim the key, return
// cached content, or take a lock while the project is being resolved.
func (r Request) Committed(ctx context.Context, tx pgx.Tx, a access.Actor, projectID string) (bool, error) {
	var match bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM idempotency_keys
		WHERE workspace_id=$1 AND user_id=$2 AND key=$3 AND project_id=$4
		  AND fingerprint=$5 AND status IS NOT NULL)`, a.WorkspaceID, a.UserID, r.key, projectID, r.fingerprint[:]).Scan(&match)
	return match, err
}

// Hash the decoded request, before any normalization or defaults. JSON field
// order and insignificant whitespace do not change the request identity.
func New(r *http.Request, input any) (Request, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || strings.TrimSpace(keys[0]) == "" || !utf8.ValidString(keys[0]) ||
		utf8.RuneCountInString(keys[0]) > 128 || strings.ContainsRune(keys[0], 0) {
		return Request{}, ErrKey
	}
	data, err := json.Marshal([]any{r.Method, r.URL.RequestURI(), input})
	if err != nil {
		return Request{}, err
	}
	return Request{key: keys[0], fingerprint: sha256.Sum256(data)}, nil
}

// Claim serializes identical keys across all endpoints for this actor. The
// claim rolls back on any error, including failure to persist the final reply.
func (r Request) Claim(ctx context.Context, q *store.Queries, a access.Actor) (store.IdempotencyKey, error) {
	err := q.ClaimRetryKey(ctx, store.ClaimRetryKeyParams{
		WorkspaceID: a.WorkspaceID, UserID: a.UserID, Key: r.key, Fingerprint: r.fingerprint[:],
	})
	if err != nil {
		return store.IdempotencyKey{}, err
	}
	row, err := q.GetRetry(ctx, store.GetRetryParams{WorkspaceID: a.WorkspaceID, UserID: a.UserID, Key: r.key})
	if err == nil && !bytes.Equal(row.Fingerprint, r.fingerprint[:]) {
		return store.IdempotencyKey{}, ErrReuse
	}
	return row, err
}

func Save(ctx context.Context, q *store.Queries, row store.IdempotencyKey, projectID string, status int, body any) (json.RawMessage, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	// Return PostgreSQL's JSONB representation on the first response too.
	var project *string
	if projectID != "" {
		project = &projectID
	}
	return q.CompleteRetry(ctx, store.CompleteRetryParams{
		WorkspaceID: row.WorkspaceID, UserID: row.UserID, Key: row.Key, ProjectID: project,
		Status: pgtype.Int4{Int32: int32(status), Valid: true}, Response: data,
	})
}
