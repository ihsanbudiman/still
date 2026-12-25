package auth

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/httpx"
)

// A domain match creates a request for manual verification, never a user.
// Reject ambiguous destinations rather than forwarding to multiple tenants.
const requestWorkspace = `SELECT w.id FROM workspaces w WHERE
	($1='join' AND w.join_domain=$3 AND w.join_domain<>''
	 AND NOT EXISTS(SELECT FROM users WHERE email=$2)
	 AND (SELECT count(*) FROM workspaces WHERE join_domain=$3)=1)
	OR ($1='reset' AND EXISTS(SELECT FROM users u JOIN memberships m ON u.id=m.user_id
	 WHERE u.email=$2 AND m.workspace_id=w.id AND m.active
	 AND (SELECT count(*) FROM memberships WHERE user_id=u.id)=1))`

func (h *handlers) requestAccess(w http.ResponseWriter, r *http.Request) {
	var in api.AccountRequestInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Kind != "join" && in.Kind != "reset" {
		httpx.Error(w, 400, "invalid_request", "Choose a join or reset request.")
		return
	}
	email := normalizeEmail(in.Email)
	if len(email) > 254 || strings.Count(email, "@") != 1 || !h.requestLimit.allow(r.RemoteAddr, email, time.Now()) {
		noContent(w)
		return
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		noContent(w)
		return
	}
	_, domain, _ := strings.Cut(email, "@")
	ctx := r.Context()
	var workspace string
	err = h.pool.QueryRow(ctx, requestWorkspace, in.Kind, email, domain).Scan(&workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		noContent(w)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	err = h.identityTx(ctx, workspace, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO account_requests(workspace_id,kind,email)
			SELECT id,$1,$2 FROM (`+requestWorkspace+`) eligible WHERE id=$4
			ON CONFLICT(workspace_id,kind,email) DO NOTHING`, in.Kind, email, domain, workspace)
		return err
	})
	if err != nil {
		failed(w)
		return
	}
	noContent(w)
}

func (h *handlers) accept(w http.ResponseWriter, r *http.Request) {
	var in api.AcceptInvitationInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsRune(name, 0) {
		httpx.Error(w, 400, "invalid_request", "Enter a name of 1–100 characters.")
		return
	}
	h.redeem(w, r, "invite", name, in.Token, in.Password)
}

func (h *handlers) reset(w http.ResponseWriter, r *http.Request) {
	var in api.ResetPasswordInput
	if httpx.Decode(w, r, &in) {
		h.redeem(w, r, "reset", "", in.Token, in.Password)
	}
}

func (h *handlers) redeem(w http.ResponseWriter, r *http.Request, kind, name string, token, password *string) {
	if password == nil || !validPassword(*password) {
		httpx.Error(w, 400, "invalid_request", "Use a password of at least 12 characters and at most 1024 bytes.")
		return
	}
	if !validToken(token) {
		identityError(w, errHandoff)
		return
	}
	ctx := r.Context()
	digest := tokenHash(*token)
	if !h.allowLookup(w, r, digest) {
		return
	}
	var a access.Actor
	var email string
	err := h.pool.QueryRow(ctx, `SELECT workspace_id,email FROM account_handoffs WHERE kind=$1 AND token_hash=$2
		AND used_at IS NULL AND revoked_at IS NULL AND expires_at>statement_timestamp()`, kind, digest).Scan(&a.WorkspaceID, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		identityError(w, errHandoff)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	var hash string
	if !h.passwordWork(w, r, "redeem:"+email, func() { hash = HashPassword(*password) }) {
		return
	}
	err = h.identityTx(ctx, a.WorkspaceID, func(tx pgx.Tx) error {
		// Consume only a live, correctly scoped link whose issuer still has
		// authority. Any subsequent failure rolls back consumption too.
		var user, role *string
		err := tx.QueryRow(ctx, `UPDATE account_handoffs h SET used_at=statement_timestamp()
			WHERE h.workspace_id=$1 AND h.kind=$2 AND h.token_hash=$3 AND h.email=$4
			AND h.used_at IS NULL AND h.revoked_at IS NULL AND h.expires_at>statement_timestamp()
			AND EXISTS(SELECT FROM memberships i JOIN role_permissions p ON p.role=i.role
				WHERE i.workspace_id=h.workspace_id AND i.user_id=h.issued_by AND i.active
				AND i.role='admin' AND p.permission='workspace.admin')
			AND ((h.kind='invite' AND NOT EXISTS(SELECT FROM users WHERE email=h.email)) OR
				(h.kind='reset' AND EXISTS(SELECT FROM memberships m JOIN users u ON u.id=m.user_id
				 WHERE m.workspace_id=h.workspace_id AND m.user_id=h.user_id AND u.email=h.email
				 AND m.auth_version=h.auth_version AND m.active
				 AND (SELECT count(*) FROM memberships WHERE user_id=u.id)=1)))
			RETURNING h.user_id::text,h.role`, a.WorkspaceID, kind, digest, email).Scan(&user, &role)
		if err != nil {
			return err
		}
		if kind == "reset" {
			a.UserID = *user
			if _, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, a.UserID, hash); err != nil {
				return err
			}
			if err = revokeCredentials(ctx, tx, a); err != nil {
				return err
			}
			if err = revokeTokens(ctx, tx, a); err != nil {
				return err
			}
			return audit(ctx, tx, a, "password.reset")
		}
		err = tx.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES($1,$2,$3)
			ON CONFLICT(email) DO NOTHING RETURNING id`, email, name, hash).Scan(&a.UserID)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES($1,$2,$3)`, a.WorkspaceID, a.UserID, *role); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE projects SET revision=revision+1 WHERE workspace_id=$1 AND visibility='workspace'`, a.WorkspaceID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM account_requests WHERE workspace_id=$1 AND email=$2 AND kind='join'`, a.WorkspaceID, email); err != nil {
			return err
		}
		return audit(ctx, tx, a, "invitation.accept")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		identityError(w, errHandoff)
		return
	}
	if err != nil {
		identityError(w, err)
		return
	}
	noContent(w)
}
