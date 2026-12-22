package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/httpx"
)

func (h *handlers) security(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := Actor(ctx)
	state := api.AccountSecurity{Available: h.key != nil}
	err := h.pool.QueryRow(ctx, `SELECT u.email,w.require_totp,f.user_id IS NOT NULL,
		(SELECT count(*) FROM recovery_codes WHERE workspace_id=m.workspace_id AND user_id=m.user_id)
		FROM memberships m JOIN users u ON u.id=m.user_id JOIN workspaces w ON w.id=m.workspace_id
		LEFT JOIN totp_factors f USING(workspace_id,user_id)
		WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active`, a.WorkspaceID, a.UserID).
		Scan(&state.Email, &state.Required, &state.Enabled, &state.RecoveryCount)
	if errors.Is(err, pgx.ErrNoRows) {
		unauthorized(w)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	httpx.JSON(w, 200, state)
}

func (h *handlers) setup(w http.ResponseWriter, r *http.Request) {
	var in api.PasswordProof
	if httpx.Decode(w, r, &in) {
		h.modify(w, r, "totp.setup", in.Password, nil, nil)
	}
}

func (h *handlers) factorAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in api.FactorProof
		if !httpx.Decode(w, r, &in) {
			return
		}
		if !validCode(in.Code) {
			identityError(w, errProof)
			return
		}
		h.modify(w, r, action, in.Password, in.Code, nil)
	}
}

func (h *handlers) changePassword(w http.ResponseWriter, r *http.Request) {
	var in api.ChangePasswordInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Password == nil || !validPassword(*in.Password) {
		httpx.Error(w, 400, "invalid_request", "Use a password of at least 12 characters and at most 1024 bytes.")
		return
	}
	h.modify(w, r, "password.change", in.CurrentPassword, in.Code, in.Password)
}

func (h *handlers) modify(w http.ResponseWriter, r *http.Request, action string, password, code, next *string) {
	if password == nil || *password == "" || len(*password) > 1024 {
		identityError(w, errProof)
		return
	}
	ctx := r.Context()
	a := Actor(ctx)
	var hash string
	if err := h.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1`, a.UserID).Scan(&hash); err != nil {
		failed(w)
		return
	}
	var valid bool
	var replacement string
	if !h.passwordWork(w, r, "proof:"+a.UserID, func() {
		valid = verifyPassword(hash, *password)
		if valid && next != nil {
			replacement = HashPassword(*next)
		}
	}) {
		return
	}
	if !valid {
		identityError(w, errProof)
		return
	}
	var proof string
	if validCode(code) {
		if !h.factorLimit.allow(r.RemoteAddr, a.UserID, time.Now()) {
			throttled(w)
			return
		}
		proof = strings.TrimSpace(*code)
	}
	var body any
	var token string
	err := h.sessionTx(ctx, func(tx pgx.Tx) error {
		var email string
		var required, enrolled bool
		err := tx.QueryRow(ctx, `SELECT u.email,w.require_totp,f.user_id IS NOT NULL
			FROM memberships m JOIN workspaces w ON w.id=m.workspace_id JOIN users u ON u.id=m.user_id
			LEFT JOIN totp_factors f USING(workspace_id,user_id)
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND u.password_hash=$3
			AND (SELECT count(*) FROM memberships WHERE user_id=u.id)=1`, a.WorkspaceID, a.UserID, hash).
			Scan(&email, &required, &enrolled)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSession
		}
		if err != nil {
			return err
		}
		if action == "totp.setup" || action == "totp.enable" {
			if enrolled {
				return errPolicy
			}
			binding := sessionHash(ctx)
			scope := seedScope(a, "setup", binding)
			if action == "totp.setup" {
				setup, sealed, err := h.newSetup(email, scope)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `INSERT INTO totp_setups(session_hash,secret_ciphertext,expires_at) VALUES($1,$2,$3)
					ON CONFLICT(session_hash) DO UPDATE SET secret_ciphertext=EXCLUDED.secret_ciphertext,
					expires_at=EXCLUDED.expires_at,key_version=1,attempts=0`, binding, sealed, setup.ExpiresAt)
				body = setup
				return err
			}
			var sealed []byte
			err = tx.QueryRow(ctx, `UPDATE totp_setups SET attempts=attempts+1 WHERE session_hash=$1
				AND expires_at>statement_timestamp() AND attempts<5 AND key_version=1 RETURNING secret_ciphertext`, binding).Scan(&sealed)
			if errors.Is(err, pgx.ErrNoRows) {
				return errProof
			}
			if err != nil {
				return err
			}
			codes, err := h.enroll(ctx, tx, a, sealed, scope, proof)
			if err != nil || codes == nil {
				return err
			} // commit just the failed attempt
			body = api.RecoveryKit{RecoveryCodes: codes}
			enrolled = true
		} else {
			if (!enrolled && action != "password.change") || (required && action == "totp.disable") {
				return errPolicy
			}
			if enrolled {
				if proof == "" {
					return errProof
				}
				ok, err := h.verifyFactor(ctx, tx, a, proof)
				if err != nil {
					return err
				}
				if !ok {
					return errProof
				}
			}
			switch action {
			case "totp.disable":
				_, err = tx.Exec(ctx, `DELETE FROM totp_factors WHERE workspace_id=$1 AND user_id=$2`, a.WorkspaceID, a.UserID)
				enrolled = false
			case "recovery.rotate":
				var codes []string
				codes, err = replaceCodes(ctx, tx, a)
				body = api.RecoveryKit{RecoveryCodes: codes}
			case "password.change":
				_, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, a.UserID, replacement)
			default:
				return errPolicy
			}
			if err != nil {
				return err
			}
			if err = audit(ctx, tx, a, action); err != nil {
				return err
			}
		}
		if err = revokeCredentials(ctx, tx, a); err != nil {
			return err
		}
		token, err = issueSession(ctx, tx, a, enrolled)
		return err
	})
	if err != nil {
		identityError(w, err)
		return
	}
	if action != "totp.setup" {
		if token == "" {
			identityError(w, errProof)
			return
		}
		http.SetCookie(w, h.sessionCookie(token, int(lifetime.Seconds())))
	}
	if body != nil {
		httpx.JSON(w, 200, body)
		return
	}
	noContent(w)
}
