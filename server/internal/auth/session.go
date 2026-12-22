package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/httpx"
)

const CookieName = "still_session"
const lifetime = 7 * 24 * time.Hour

type actorKey struct{}
type sessionKey struct{}

type sessionSnapshot struct {
	hash    []byte
	tag     string // Public, immutable UI marker; never used for authentication.
	version int64
	second  bool
}

func capturedSession(ctx context.Context) sessionSnapshot {
	return ctx.Value(sessionKey{}).(sessionSnapshot)
}

// A stale password-only session must not survive a policy or factor change,
// even if the corresponding session cleanup has not run.
const validSession = `
	FROM sessions s JOIN memberships m USING (workspace_id, user_id)
	JOIN workspaces w ON w.id = s.workspace_id
	WHERE s.token_hash = $1 AND s.expires_at > statement_timestamp()
	AND m.active AND m.auth_version = s.auth_version
	AND (s.second_factor OR NOT w.require_totp)
	AND s.second_factor = EXISTS (
		SELECT FROM totp_factors f WHERE f.workspace_id=s.workspace_id AND f.user_id=s.user_id)`

// Current rechecks the cookie and the authority captured by Require. Call it
// in a fresh statement after acquiring any locks that might have blocked.
func Current(ctx context.Context, db pgx.Tx) (bool, error) {
	a, ok := ctx.Value(actorKey{}).(access.Actor)
	session, captured := ctx.Value(sessionKey{}).(sessionSnapshot)
	if !ok || !captured {
		return false, nil
	}
	var current bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1`+validSession+`
		AND s.workspace_id=$2 AND s.user_id=$3 AND m.role=$4
		AND s.auth_version=$5 AND s.second_factor=$6)`,
		session.hash, a.WorkspaceID, a.UserID, a.Role, session.version, session.second).Scan(&current)
	return current, err
}

func Actor(ctx context.Context) access.Actor {
	return ctx.Value(actorKey{}).(access.Actor)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func Require(pool *pgxpool.Pool, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(CookieName)
		if err != nil || cookie.Value == "" {
			unauthorized(w)
			return
		}
		var actor access.Actor
		session := sessionSnapshot{hash: tokenHash(cookie.Value)}
		var due bool
		err = pool.QueryRow(r.Context(), `SELECT s.workspace_id, s.user_id, m.role, s.auth_version, s.second_factor, s.session_tag,
			m.last_active_at IS NULL OR m.last_active_at < statement_timestamp()-interval '5 minutes'`+validSession, session.hash).
			Scan(&actor.WorkspaceID, &actor.UserID, &actor.Role, &session.version, &session.second, &session.tag, &due)
		if errors.Is(err, pgx.ErrNoRows) {
			unauthorized(w)
			return
		}
		if err != nil {
			failed(w)
			return
		}
		ctx := context.WithValue(r.Context(), actorKey{}, actor)
		ctx = context.WithValue(ctx, sessionKey{}, session)
		if due {
			// Best-effort telemetry only. Never queue a read behind an
			// administrator or update the membership's policy version.
			_, _ = pool.Exec(ctx, `WITH available AS (
				SELECT id FROM workspaces WHERE id=$1 FOR SHARE SKIP LOCKED)
				UPDATE memberships SET last_active_at=statement_timestamp()
				FROM available WHERE workspace_id=available.id AND user_id=$2 AND active
				AND (last_active_at IS NULL OR last_active_at<statement_timestamp()-interval '5 minutes')`,
				actor.WorkspaceID, actor.UserID)
		}
		handler(w, r.WithContext(ctx))
	}
}

func (h *handlers) sessionCookie(token string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: CookieName, Value: token, Path: "/", MaxAge: maxAge,
		Secure: h.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

func unauthorized(w http.ResponseWriter) {
	httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Sign in to continue.")
}

func failed(w http.ResponseWriter) {
	httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
}
