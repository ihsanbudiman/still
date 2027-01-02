// Package change provides the transaction boundary shared by project APIs.
package change

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/auth"
	"still/internal/httpx"
	"still/internal/idempotency"
	"still/internal/metrics"
	"still/internal/store"
)

type Tx struct {
	Actor      access.Actor
	Q          *store.Queries
	db         pgx.Tx
	ProjectID  string
	deletion   *idempotency.Request
	recordedAt time.Time
}

// DeleteReplay allows a removed resource to resolve only for its original
// DELETE request. Write still checks current permissions before responding.
func (t *Tx) DeleteReplay(ctx context.Context, projectID string) (bool, error) {
	if t.deletion == nil {
		return false, nil
	}
	return t.deletion.Committed(ctx, t.db, t.Actor, projectID)
}

// DB exposes the same transaction for parameterized projections and batched
// writes. Callers must not commit, roll back or leave rows open.
func (t *Tx) DB() pgx.Tx { return t.db }

// Wrap builds a Tx around an existing database transaction. It is for internal
// callers that already hold a transaction and need the shared query helpers.
func Wrap(actor access.Actor, projectID string, db pgx.Tx) *Tx {
	return &Tx{Actor: actor, Q: store.New(db), db: db, ProjectID: projectID}
}

func (t *Tx) Check(ctx context.Context, projectID, permission string) error {
	status, err := access.Check(ctx, t.db, t.Actor, projectID, permission)
	if err != nil {
		return err
	}
	switch status {
	case 0:
		return nil
	case http.StatusForbidden:
		return Forbidden
	default:
		return NotFound
	}
}

// Read uses one snapshot for authorization, revision, columns and cards.
func Read(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, read func(context.Context, *Tx) (any, error)) {
	body, err := ReadValue(r.Context(), pool, read)
	Respond(w, http.StatusOK, body, err)
}

// ReadValue closes the database snapshot before the caller streams a file.
func ReadValue(ctx context.Context, pool *pgxpool.Pool, read func(context.Context, *Tx) (any, error)) (any, error) {
	var body any
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, pool, opts, func(tx pgx.Tx) error {
		if err := requireCurrent(ctx, tx); err != nil {
			return err
		}
		var err error
		body, err = read(ctx, &Tx{Actor: auth.Actor(ctx), Q: store.New(tx), db: tx})
		return err
	})
	return body, err
}

type Mutation struct {
	Input      any
	Nullable   []string
	Status     int
	Permission string
	// ActorScoped receipts belong to the workspace user, without a project revision.
	ActorScoped bool
	// ExclusiveWorkspace serializes membership, policy and visibility changes
	// against project operations and other workspace administrators.
	ExclusiveWorkspace bool
	// Resolve looks up only the immutable project scope. Only project creation has
	// no existing project; its Apply must set ProjectID on success.
	Resolve func(context.Context, *Tx) (string, error)
	Apply   func(context.Context, *Tx) (any, error)
	// CheckReplay authorizes resources below the project, without reapplying
	// preconditions (e.g. a move itself has already changed the version).
	CheckReplay func(context.Context, *Tx, json.RawMessage) error
}

func Write(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, m Mutation) {
	if !httpx.Decode(w, r, m.Input, m.Nullable...) {
		return
	}
	WritePrepared(w, r, pool, m)
}

func requireCurrent(ctx context.Context, tx pgx.Tx) error {
	ok, err := auth.Current(ctx, tx)
	if err != nil {
		return err
	}
	if !ok {
		return Unauthorized
	}
	return nil
}

// Lock the workspace first. Independent project writes can proceed together.
// Use separate statements so the permission check sees commits made during a wait.
func (t *Tx) lock(ctx context.Context, m Mutation) error {
	query := "SELECT id FROM workspaces WHERE id=$1 FOR SHARE"
	if m.ExclusiveWorkspace {
		query = "SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE"
	}
	var id string
	start := time.Now()
	err := t.db.QueryRow(ctx, query, t.Actor.WorkspaceID).Scan(&id)
	metrics.WorkspaceLock(ctx, start, err)
	if err != nil {
		return err
	}
	if m.Resolve != nil {
		if err := requireCurrent(ctx, t.db); err != nil {
			return err
		}
		if err := t.Check(ctx, t.ProjectID, m.Permission); err != nil {
			return err
		}
		start = time.Now()
		_, err = t.Q.LockProject(ctx, store.LockProjectParams{WorkspaceID: t.Actor.WorkspaceID, ID: t.ProjectID})
		metrics.ProjectLock(ctx, start, err)
		if err != nil {
			return err
		}
	}
	if err := requireCurrent(ctx, t.db); err != nil {
		return err
	}
	return t.Check(ctx, t.ProjectID, m.Permission)
}

// WritePrepared accepts inputs already decoded and validated before locking.
// Input is the logical retry identity, excluding temporary object keys.
func WritePrepared(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, m Mutation) {
	retry, keyErr := idempotency.New(r, m.Input)

	ctx := r.Context()
	status := m.Status
	var response json.RawMessage
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		t := &Tx{Actor: auth.Actor(ctx), Q: store.New(tx), db: tx}
		if r.Method == http.MethodDelete && keyErr == nil {
			t.deletion = &retry
		}
		if m.ActorScoped && m.Resolve != nil {
			return errors.New("unexpected project in personal action")
		}
		if m.Resolve != nil {
			id, err := m.Resolve(ctx, t)
			if err != nil {
				return err
			}
			t.ProjectID = id
		}
		if err := t.Check(ctx, t.ProjectID, m.Permission); err != nil {
			return err
		}
		if keyErr != nil {
			return keyErr
		}
		if err := t.lock(ctx, m); err != nil {
			return err
		}
		row, err := retry.Claim(ctx, t.Q, t.Actor)
		if err != nil {
			return err
		}
		if row.Status.Valid {
			// Reauthorize the saved project too: even a workspace admin
			// can lose access to a private project they created.
			if m.ActorScoped {
				if row.ProjectID != nil {
					return NotFound
				}
				if err := t.Check(ctx, "", m.Permission); err != nil {
					return err
				}
			} else {
				if row.ProjectID == nil || (m.Resolve != nil && *row.ProjectID != t.ProjectID) {
					return NotFound
				}
				if err := t.Check(ctx, *row.ProjectID, "project.read"); err != nil {
					return err
				}
			}
			status, response = int(row.Status.Int32), row.Response
			if m.CheckReplay != nil {
				return m.CheckReplay(ctx, t, response)
			}
			return nil
		}

		body, err := m.Apply(ctx, t)
		if err != nil {
			return err
		}
		if m.Resolve != nil {
			if err := t.Q.AdvanceRevision(ctx, t.ProjectID); err != nil {
				return err
			}
		}
		if (t.ProjectID == "") != m.ActorScoped {
			return errors.New("unexpected receipt scope")
		}
		response, err = idempotency.Save(ctx, t.Q, row, t.ProjectID, status, body)
		return err
	})
	Respond(w, status, response, err)
}

type problem struct {
	status        int
	code, message string
}

func (p *problem) Error() string { return p.message }

var (
	Unauthorized = &problem{401, "unauthorized", "Sign in to continue."}
	NotFound     = &problem{404, "not_found", "Not found."}
	Forbidden    = &problem{403, "forbidden", "Permission denied."}
	uuid         = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func ValidID(s string) bool { return uuid.MatchString(s) }

func Invalid(message string) error        { return &problem{400, "invalid_request", message} }
func Conflict(code, message string) error { return &problem{409, code, message} }

// Reason returns the message for the person, if the error has one.
func Reason(err error) (string, bool) {
	var p *problem
	if errors.As(err, &p) {
		return p.message, true
	}
	return "", false
}

func Respond(w http.ResponseWriter, status int, body any, err error) {
	var p *problem
	switch {
	case err == nil:
		httpx.JSON(w, status, body)
	case errors.As(err, &p):
		httpx.Error(w, p.status, p.code, p.message)
	case errors.Is(err, pgx.ErrNoRows):
		httpx.Error(w, 404, NotFound.code, NotFound.message)
	case errors.Is(err, idempotency.ErrKey):
		httpx.Error(w, 400, "invalid_idempotency_key", "Provide one Idempotency-Key of 1–128 characters.")
	case errors.Is(err, idempotency.ErrReuse):
		httpx.Error(w, 409, "idempotency_conflict", "This Idempotency-Key was used for a different request.")
	default:
		httpx.Error(w, 500, "internal_error", "Request failed.")
	}
}
