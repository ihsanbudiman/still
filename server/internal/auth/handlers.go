package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/httpx"
)

type handlers struct {
	pool   *pgxpool.Pool
	secure bool
	limit  loginLimiter
}

func Register(mux *http.ServeMux, pool *pgxpool.Pool, secure bool) {
	h := &handlers{pool: pool, secure: secure, limit: loginLimiter{slots: make(chan struct{}, 4)}}
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/logout", Require(pool, h.logout))
	mux.HandleFunc("GET /api/v1/me", Require(pool, h.me))
	mux.HandleFunc("GET /api/v1/members", Require(pool, h.members))
}

func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	var input api.LoginInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	email := normalizeEmail(input.Email)
	if email == "" || len(email) > 254 || strings.ContainsRune(email, 0) || input.Password == nil || *input.Password == "" || len(*input.Password) > 1024 {
		httpx.Error(w, 400, "invalid_request", "Enter an email address and password.")
		return
	}
	if !h.limit.allow(r.RemoteAddr, email, time.Now()) {
		throttled(w)
		return
	}
	select {
	case h.limit.slots <- struct{}{}:
		defer func() { <-h.limit.slots }()
	default:
		throttled(w)
		return
	}

	ctx := r.Context()
	var userID, hash string
	err := h.pool.QueryRow(ctx, `SELECT id, password_hash FROM users WHERE email = $1`, email).Scan(&userID, &hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		failed(w)
		return
	}
	if !verifyPassword(hash, *input.Password) {
		invalidLogin(w)
		return
	}

	// One workspace per deployment. Fail closed on ambiguous memberships,
	// inactive users, or a password change during verification.
	var raw [32]byte
	rand.Read(raw[:])
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	row := h.pool.QueryRow(ctx, `WITH issued AS (
		INSERT INTO sessions (workspace_id, user_id, token_hash, expires_at)
		SELECT m.workspace_id, u.id, $3, now() + $4::interval
		FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE u.id = $1 AND u.password_hash = $2 AND m.active
		AND (SELECT count(*) FROM memberships WHERE user_id = u.id AND active) = 1
		RETURNING workspace_id, user_id
	)`+profile+` JOIN issued USING (workspace_id, user_id)`, userID, hash, tokenHash(token), lifetime)
	me, err := readProfile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		invalidLogin(w)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	http.SetCookie(w, h.sessionCookie(token, int(lifetime.Seconds())))
	httpx.JSON(w, http.StatusOK, me)
}

func invalidLogin(w http.ResponseWriter) {
	httpx.Error(w, 401, "invalid_credentials", "Email or password is incorrect.")
}

func throttled(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	httpx.Error(w, 429, "rate_limited", "Try signing in again in a minute.")
}

func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	cookie, _ := r.Cookie(CookieName) // authenticated by Require
	if _, err := h.pool.Exec(r.Context(), `DELETE FROM sessions WHERE token_hash = $1`, tokenHash(cookie.Value)); err != nil {
		failed(w)
		return
	}
	http.SetCookie(w, h.sessionCookie("", -1))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

const profile = ` SELECT u.id, u.name, w.id, w.name, m.role,
	ARRAY(SELECT permission FROM role_permissions WHERE role = m.role ORDER BY permission)
	FROM memberships m JOIN users u ON u.id = m.user_id JOIN workspaces w ON w.id = m.workspace_id`

func readProfile(row pgx.Row) (api.Me, error) {
	var me api.Me
	err := row.Scan(&me.User.Id, &me.User.Name, &me.Workspace.Id, &me.Workspace.Name, &me.Role, &me.Permissions)
	return me, err
}

func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	a := Actor(r.Context())
	me, err := readProfile(h.pool.QueryRow(r.Context(), profile+` WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.active`, a.WorkspaceID, a.UserID))
	if errors.Is(err, pgx.ErrNoRows) {
		unauthorized(w)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	httpx.JSON(w, http.StatusOK, me)
}

func (h *handlers) members(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := Actor(ctx)
	var status int
	var people []api.Person
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, h.pool, opts, func(tx pgx.Tx) error {
		var err error
		status, err = access.Check(ctx, tx, a, "", "workspace.admin")
		if err != nil || status != 0 {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT u.id, u.name FROM users u JOIN memberships m ON u.id = m.user_id
			WHERE m.workspace_id = $1 AND m.active ORDER BY u.name, u.id`, a.WorkspaceID)
		if err != nil {
			return err
		}
		people, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Person])
		return err
	})
	if err != nil {
		failed(w)
		return
	}
	if status != 0 {
		httpx.Error(w, status, "forbidden", "Cannot list workspace members.")
		return
	}
	httpx.JSON(w, http.StatusOK, people)
}
