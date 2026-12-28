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

// Only handlers behind requireCookie may assume that a session exists.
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

// Current rechecks the cookie or trusted credential and the authority captured
// by Require. Call it in a fresh statement after acquiring any locks that might
// have blocked.
func Current(ctx context.Context, db pgx.Tx) (bool, error) {
	a, ok := ctx.Value(actorKey{}).(access.Actor)
	if c, trusted := ctx.Value(credentialKey{}).(credentialSnapshot); ok && trusted {
		return c.current(ctx, db, a)
	}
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

// Require accepts the session cookie, or a principal that Go code attached to
// the context with WithPrincipal. A principal always wins over a cookie.
func Require(pool *pgxpool.Pool, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ctx context.Context
		var err error
		if p, trusted := r.Context().Value(principalKey{}).(Principal); trusted {
			ctx, err = p.authenticate(r.Context(), pool)
		} else {
			cookie, missing := r.Cookie(CookieName)
			if missing != nil || cookie.Value == "" {
				unauthorized(w)
				return
			}
			ctx, err = authenticateSession(r.Context(), pool, tokenHash(cookie.Value))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			unauthorized(w)
			return
		}
		if err != nil {
			failed(w)
			return
		}
		handler(w, r.WithContext(ctx))
	}
}

// RejectPrincipal writes 403 when Go code attached a trusted principal to the
// request context. Browser-only routes call it so in-process callers cannot
// reach them, whatever principal they carry.
func RejectPrincipal(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Value(principalKey{}) != nil {
		httpx.Error(w, http.StatusForbidden, "forbidden", "Use Still in a browser for this request.")
		return true
	}
	return false
}

// IsBrowser reports whether a browser session authenticated this request, and
// not an in-process caller such as MCP, an access token or the assistant.
func IsBrowser(ctx context.Context) bool {
	_, session := ctx.Value(sessionKey{}).(sessionSnapshot)
	return session && ctx.Value(principalKey{}) == nil
}

// RequireBrowser authenticates a browser session and refuses in-process
// principals. Sign-in, account, assistant and token routes use it.
func RequireBrowser(pool *pgxpool.Pool, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if RejectPrincipal(w, r) {
			return
		}
		Require(pool, handler)(w, r)
	}
}

// Sign-in and account security act on the browser's own session. In-process
// callers can never reach them, whatever principal they carry.
func requireCookie(pool *pgxpool.Pool, handler http.HandlerFunc) http.HandlerFunc {
	return RequireBrowser(pool, handler)
}

func authenticateSession(ctx context.Context, pool *pgxpool.Pool, hash []byte) (context.Context, error) {
	var actor access.Actor
	session := sessionSnapshot{hash: hash}
	var due bool
	err := pool.QueryRow(ctx, `SELECT s.workspace_id, s.user_id, m.role, s.auth_version, s.second_factor, s.session_tag,
		`+activityDue+validSession, session.hash).
		Scan(&actor.WorkspaceID, &actor.UserID, &actor.Role, &session.version, &session.second, &session.tag, &due)
	if err != nil {
		return nil, err
	}
	if due {
		touch(ctx, pool, actor)
	}
	return context.WithValue(context.WithValue(ctx, actorKey{}, actor), sessionKey{}, session), nil
}

const activityDue = `m.last_active_at IS NULL OR m.last_active_at < statement_timestamp()-interval '5 minutes'`

// Best-effort telemetry only. Never queue a read behind an administrator or
// update the membership's policy version.
func touch(ctx context.Context, pool *pgxpool.Pool, actor access.Actor) {
	_, _ = pool.Exec(ctx, `WITH available AS (
		SELECT id FROM workspaces WHERE id=$1 FOR SHARE SKIP LOCKED)
		UPDATE memberships SET last_active_at=statement_timestamp()
		FROM available WHERE workspace_id=available.id AND user_id=$2 AND active
		AND (last_active_at IS NULL OR last_active_at<statement_timestamp()-interval '5 minutes')`,
		actor.WorkspaceID, actor.UserID)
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
