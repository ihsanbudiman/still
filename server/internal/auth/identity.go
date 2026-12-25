package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/httpx"
	"still/internal/metrics"
)

var (
	errSession     = errors.New("session changed")
	errProof       = errors.New("invalid proof")
	errUnavailable = errors.New("two-step sign-in unavailable")
	errPolicy      = errors.New("incompatible security settings")
	errHandoff     = errors.New("invalid handoff")
)

func identityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errSession):
		unauthorized(w)
	case errors.Is(err, errProof):
		httpx.Error(w, 400, "invalid_proof", "Check your password or use a fresh code. If the challenge expired, start again.")
	case errors.Is(err, errUnavailable):
		httpx.Error(w, 503, "mfa_unavailable", "Two-step sign-in is unavailable. Contact your administrator.")
	case errors.Is(err, errPolicy):
		httpx.Error(w, 409, "security_conflict", "Current security settings do not allow this change.")
	case errors.Is(err, errHandoff):
		httpx.Error(w, 400, "invalid_link", "This link is invalid or expired. Ask an administrator for a new one.")
	default:
		failed(w)
	}
}

func noContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// Argon2 work always runs outside transactions. Bound memory across login,
// account redemption and authenticated credential changes together.
func (h *handlers) passwordWork(w http.ResponseWriter, r *http.Request, account string, work func()) bool {
	if h.limit.allow(r.RemoteAddr, account, time.Now()) {
		select {
		case h.limit.slots <- struct{}{}:
			defer func() { <-h.limit.slots }()
			work()
			return true
		default:
		}
	}
	throttled(w)
	return false
}

func randomToken() string {
	var raw [32]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

// Throttle token lookups even for unknown digests, before any database
// access. Valid proofs also have an account-wide limit across tokens.
func (h *handlers) allowLookup(w http.ResponseWriter, r *http.Request, digest []byte) bool {
	if h.requestLimit.allow(r.RemoteAddr, "token:"+string(digest), time.Now()) {
		return true
	}
	throttled(w)
	return false
}

func validToken(token *string) bool {
	if token == nil || len(*token) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(*token)
	return err == nil && len(b) == 32
}

// All local identity changes serialize with workspace administration. The
// callback runs under READ COMMITTED and rechecks the pre-lock observations.
func (h *handlers) identityTx(ctx context.Context, workspace string, apply func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		var id string
		start := time.Now()
		err := tx.QueryRow(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspace).Scan(&id)
		metrics.WorkspaceLock(ctx, start, err)
		if err != nil {
			return err
		}
		return apply(tx)
	})
}

func (h *handlers) sessionTx(ctx context.Context, apply func(pgx.Tx) error) error {
	return h.identityTx(ctx, Actor(ctx).WorkspaceID, withCurrent(ctx, apply))
}

// Require runs before the handler. Check that same session and role again
// in the snapshot used for both permission checks and response data.
func (h *handlers) sessionRead(ctx context.Context, read func(pgx.Tx) error) error {
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	return pgx.BeginTxFunc(ctx, h.pool, opts, withCurrent(ctx, read))
}

func withCurrent(ctx context.Context, apply func(pgx.Tx) error) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		current, err := Current(ctx, tx)
		if err != nil {
			return err
		}
		if !current {
			return errSession
		}
		return apply(tx)
	}
}

type issuedSession struct {
	token string
	tag   string
}

func issueSession(ctx context.Context, tx pgx.Tx, a access.Actor, second, recovered bool) (issuedSession, error) {
	s := issuedSession{token: randomToken()}
	err := tx.QueryRow(ctx, `INSERT INTO sessions(workspace_id,user_id,auth_version,second_factor,token_hash,expires_at,recovery_verified_at)
		SELECT workspace_id,user_id,auth_version,$3,$4,statement_timestamp()+$5::interval,
			CASE WHEN $6 THEN statement_timestamp() END
		FROM memberships WHERE workspace_id=$1 AND user_id=$2 AND active RETURNING session_tag`,
		a.WorkspaceID, a.UserID, second, tokenHash(s.token), lifetime, recovered).Scan(&s.tag)
	if errors.Is(err, pgx.ErrNoRows) {
		return issuedSession{}, errSession
	}
	return s, err
}

// A credential change invalidates incomplete logins, optional setups (by
// cascade), outstanding password links and every existing session. When
// appropriate the caller issues a new session only after this succeeds.
func revokeCredentials(ctx context.Context, tx pgx.Tx, a access.Actor) error {
	for _, sql := range []string{
		`UPDATE memberships SET auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2`,
		`DELETE FROM sessions WHERE workspace_id=$1 AND user_id=$2`,
		`DELETE FROM login_challenges WHERE workspace_id=$1 AND user_id=$2`,
		`UPDATE account_handoffs SET revoked_at=statement_timestamp() WHERE workspace_id=$1 AND user_id=$2 AND used_at IS NULL AND revoked_at IS NULL`,
		`DELETE FROM account_requests WHERE workspace_id=$1 AND kind='reset' AND email=(SELECT email FROM users WHERE id=$2)`,
	} {
		if _, err := tx.Exec(ctx, sql, a.WorkspaceID, a.UserID); err != nil {
			return err
		}
	}
	return nil
}

// A new password means the old one may have leaked, and with it any personal
// token made with it. Changing two-step verification leaves tokens alone.
func revokeTokens(ctx context.Context, tx pgx.Tx, a access.Actor) error {
	_, err := tx.Exec(ctx, `UPDATE personal_tokens SET revoked_at=statement_timestamp(),revoked_by=$2
		WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL`, a.WorkspaceID, a.UserID)
	return err
}

// Only fixed action labels and a server-side account identifier go to audit.
func audit(ctx context.Context, tx pgx.Tx, a access.Actor, action string) error {
	category := "security"
	if action == "invitation.accept" {
		category = "people"
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit_log(workspace_id,actor_id,source,action,category,subject,after_state)
		VALUES($1,$2,'local',$3,$4,$2::uuid::text,jsonb_build_object('userId',$2::uuid))`, a.WorkspaceID, a.UserID, action, category)
	return err
}
