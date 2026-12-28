package auth

import (
	"crypto/cipher"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/httpx"
)

type handlers struct {
	pool         *pgxpool.Pool
	secure       bool
	limit        loginLimiter
	key          cipher.AEAD
	requestLimit loginLimiter
	factorLimit  loginLimiter
}

func Register(mux *http.ServeMux, pool *pgxpool.Pool, secure bool) {
	h := &handlers{pool: pool, secure: secure, limit: loginLimiter{slots: make(chan struct{}, 4)}, key: totpKey(os.Getenv("STILL_TOTP_KEY"))}
	mux.HandleFunc("POST /api/v1/auth/challenge", h.challenge)
	mux.HandleFunc("POST /api/v1/auth/requests", h.requestAccess)
	mux.HandleFunc("POST /api/v1/auth/invitations/accept", h.accept)
	mux.HandleFunc("POST /api/v1/auth/password/reset", h.reset)
	mux.HandleFunc("GET /api/v1/me/security", requireCookie(pool, h.security))
	mux.HandleFunc("POST /api/v1/me/security/setup", requireCookie(pool, h.setup))
	mux.HandleFunc("POST /api/v1/me/security/confirm", requireCookie(pool, h.factorAction("totp.enable")))
	mux.HandleFunc("POST /api/v1/me/security/recovery-codes", requireCookie(pool, h.factorAction("recovery.rotate")))
	mux.HandleFunc("POST /api/v1/me/security/disable", requireCookie(pool, h.factorAction("totp.disable")))
	mux.HandleFunc("POST /api/v1/me/password", requireCookie(pool, h.changePassword))
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/logout", requireCookie(pool, h.logout))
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
	ctx := r.Context()
	var a access.Actor
	var hash string
	var version int64
	err := h.pool.QueryRow(ctx, `SELECT u.id,u.password_hash,m.workspace_id,m.auth_version
		FROM users u JOIN memberships m ON m.user_id=u.id
		WHERE u.email=$1 AND m.active AND (SELECT count(*) FROM memberships WHERE user_id=u.id AND active)=1`, email).
		Scan(&a.UserID, &hash, &a.WorkspaceID, &version)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		failed(w)
		return
	}
	var valid bool
	if !h.passwordWork(w, r, "login:"+email, func() { valid = verifyPassword(hash, *input.Password) }) {
		return
	}
	if !valid {
		invalidLogin(w)
		return
	}

	// Do not turn a password verified before a reset or deactivation into
	// authority afterwards. Only the short issuance phase takes the lock.
	var session issuedSession
	var me api.Me
	var challenge api.LoginChallenge
	err = h.identityTx(ctx, a.WorkspaceID, func(tx pgx.Tx) error {
		var required, enrolled bool
		err := tx.QueryRow(ctx, `SELECT w.require_totp,f.user_id IS NOT NULL
			FROM memberships m JOIN users u ON u.id=m.user_id JOIN workspaces w ON w.id=m.workspace_id
			LEFT JOIN totp_factors f USING(workspace_id,user_id)
			WHERE m.workspace_id=$1 AND u.id=$2 AND m.active AND u.password_hash=$3 AND m.auth_version=$4
			AND u.email=$5 AND (SELECT count(*) FROM memberships WHERE user_id=u.id AND active)=1`,
			a.WorkspaceID, a.UserID, hash, version, email).Scan(&required, &enrolled)
		if err != nil {
			return err
		}
		if required || enrolled {
			challenge, err = h.startChallenge(ctx, tx, a, email, version, !enrolled)
			return err
		}
		session, err = issueSession(ctx, tx, a, false, false)
		if err != nil {
			return err
		}
		me, err = readProfile(tx.QueryRow(ctx, profile+profileWhere, a.WorkspaceID, a.UserID), session.tag)
		if err != nil {
			return err
		}
		return audit(ctx, tx, a, "login")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		invalidLogin(w)
		return
	}
	if err != nil {
		identityError(w, err)
		return
	}
	if challenge.Challenge != "" {
		httpx.JSON(w, http.StatusAccepted, challenge)
		return
	}
	http.SetCookie(w, h.sessionCookie(session.token, int(lifetime.Seconds())))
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
	ctx := r.Context()
	err := h.sessionTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, capturedSession(ctx).hash); err != nil {
			return err
		}
		return audit(ctx, tx, Actor(ctx), "logout")
	})
	if err != nil {
		identityError(w, err)
		return
	}
	http.SetCookie(w, h.sessionCookie("", -1))
	noContent(w)
}

const profileWhere = ` WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.active`
const profile = ` SELECT u.id, u.name, w.id, w.name, m.role,w.timezone,w.week_start,
	ARRAY(SELECT permission FROM role_permissions WHERE role = m.role ORDER BY permission)
	FROM memberships m JOIN users u ON u.id = m.user_id JOIN workspaces w ON w.id = m.workspace_id`

func readProfile(row pgx.Row, tag string) (api.Me, error) {
	var me api.Me
	if tag != "" {
		me.SessionTag = &tag
	}
	err := row.Scan(&me.User.Id, &me.User.Name, &me.Workspace.Id, &me.Workspace.Name, &me.Role, &me.Timezone, &me.WeekStart, &me.Permissions)
	return me, err
}

func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := Actor(ctx)
	// A trusted credential has no browser session to mark.
	session, _ := ctx.Value(sessionKey{}).(sessionSnapshot)
	var me api.Me
	err := h.sessionRead(ctx, func(tx pgx.Tx) error {
		var err error
		me, err = readProfile(tx.QueryRow(ctx, profile+profileWhere, a.WorkspaceID, a.UserID), session.tag)
		return err
	})
	if err != nil {
		identityError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, me)
}

func (h *handlers) members(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := Actor(ctx)
	var status int
	var people []api.Person
	err := h.sessionRead(ctx, func(tx pgx.Tx) error {
		var err error
		status, err = access.Check(ctx, tx, a, "", "workspace.admin")
		if err != nil || status != 0 {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT u.id, u.name FROM users u JOIN memberships m ON u.id = m.user_id
			WHERE m.workspace_id = $1 AND m.active AND u.kind = 'person' ORDER BY u.name, u.id`, a.WorkspaceID)
		if err != nil {
			return err
		}
		people, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Person])
		return err
	})
	if err != nil {
		identityError(w, err)
		return
	}
	if status != 0 {
		httpx.Error(w, status, "forbidden", "Cannot list workspace members.")
		return
	}
	httpx.JSON(w, http.StatusOK, people)
}
