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
		err = pool.QueryRow(r.Context(), `SELECT s.workspace_id, s.user_id, m.role
			FROM sessions s JOIN memberships m USING (workspace_id, user_id)
			WHERE s.token_hash = $1 AND s.expires_at > now() AND m.active`, tokenHash(cookie.Value)).
			Scan(&actor.WorkspaceID, &actor.UserID, &actor.Role)
		if errors.Is(err, pgx.ErrNoRows) {
			unauthorized(w)
			return
		}
		if err != nil {
			failed(w)
			return
		}
		ctx := context.WithValue(r.Context(), actorKey{}, actor)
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
