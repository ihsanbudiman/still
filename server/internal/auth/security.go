package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/httpx"
)

// Check the deadline against database time, including after any lock wait.
// A retry without a fresh recovery code must never extend this window.
const replacementUntil = `CASE WHEN s.recovery_verified_at <= statement_timestamp()
	AND s.recovery_verified_at > statement_timestamp()-interval '5 minutes'
	THEN s.recovery_verified_at+interval '5 minutes' END`

func (h *handlers) security(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := Actor(ctx)
	session := capturedSession(ctx)
	state := api.AccountSecurity{Available: h.key != nil, SessionTag: session.tag}
	err := h.sessionRead(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT u.email,w.require_totp,f.user_id IS NOT NULL,
			(SELECT count(*) FROM recovery_codes WHERE workspace_id=m.workspace_id AND user_id=m.user_id),
			`+replacementUntil+`
			FROM memberships m JOIN users u ON u.id=m.user_id JOIN workspaces w ON w.id=m.workspace_id
			JOIN sessions s USING(workspace_id,user_id)
			LEFT JOIN totp_factors f USING(workspace_id,user_id)
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND s.token_hash=$3`, a.WorkspaceID, a.UserID, session.hash).
			Scan(&state.Email, &state.Required, &state.Enabled, &state.RecoveryCount, &state.ReplacementUntil)
	})
	if err != nil {
		identityError(w, err)
		return
	}
	httpx.JSON(w, 200, state)
}

func (h *handlers) setup(w http.ResponseWriter, r *http.Request) {
	var in api.PasswordProof
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Code != nil && !validCode(in.Code) {
		identityError(w, errProof)
		return
	}
	h.modify(w, r, "totp.setup", in.Password, in.Code, nil)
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
	var setup api.TotpSetup
	var codes []string
	var session issuedSession
	err := h.sessionTx(ctx, func(tx pgx.Tx) error {
		var email string
		var required, enrolled bool
		var until *time.Time
		err := tx.QueryRow(ctx, `SELECT u.email,w.require_totp,f.user_id IS NOT NULL,`+replacementUntil+`
			FROM memberships m JOIN workspaces w ON w.id=m.workspace_id JOIN users u ON u.id=m.user_id
			JOIN sessions s USING(workspace_id,user_id)
			LEFT JOIN totp_factors f USING(workspace_id,user_id)
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND u.password_hash=$3 AND s.token_hash=$4
			AND (SELECT count(*) FROM memberships WHERE user_id=u.id)=1`, a.WorkspaceID, a.UserID, hash, capturedSession(ctx).hash).
			Scan(&email, &required, &enrolled, &until)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSession
		}
		if err != nil {
			return err
		}
		if action == "totp.setup" {
			setup, err = h.startSetup(ctx, tx, email, proof, enrolled, until != nil)
			return err
		}
		if action == "totp.enable" {
			codes, err = h.confirmSetup(ctx, tx, proof, enrolled)
			if err != nil || codes == nil {
				return err // Commit just the attempt counter for a failed proof.
			}
			enrolled = true
		} else {
			if (!enrolled && action != "password.change") || (required && action == "totp.disable") {
				return errPolicy
			}
			if enrolled {
				if proof == "" {
					return errProof
				}
				verified, err := h.verifyFactor(ctx, tx, a, proof)
				if err != nil {
					return err
				}
				if verified == invalidFactor {
					return errProof
				}
			}
			switch action {
			case "totp.disable":
				_, err = tx.Exec(ctx, `DELETE FROM totp_factors WHERE workspace_id=$1 AND user_id=$2`, a.WorkspaceID, a.UserID)
				enrolled = false
			case "recovery.rotate":
				codes, err = replaceCodes(ctx, tx, a)
			case "password.change":
				_, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, a.UserID, replacement)
				if err == nil {
					err = revokeTokens(ctx, tx, a)
				}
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
		session, err = issueSession(ctx, tx, a, enrolled, false)
		return err
	})
	if err != nil {
		identityError(w, err)
		return
	}
	if action == "totp.setup" {
		httpx.JSON(w, 200, setup)
		return
	}
	if session.token == "" {
		identityError(w, errProof)
		return
	}
	http.SetCookie(w, h.sessionCookie(session.token, int(lifetime.Seconds())))
	if codes != nil {
		httpx.JSON(w, 200, api.RecoveryKit{RecoveryCodes: codes, SessionTag: session.tag})
		return
	}
	noContent(w)
}

func setupScope(ctx context.Context, replacing bool) []byte {
	purpose := "setup"
	if replacing {
		purpose = "replace"
	}
	return seedScope(Actor(ctx), purpose, capturedSession(ctx).hash)
}

func (h *handlers) startSetup(ctx context.Context, tx pgx.Tx, email, proof string, replacing, recentRecovery bool) (api.TotpSetup, error) {
	session := capturedSession(ctx)
	if replacing && proof == "" && !recentRecovery {
		return api.TotpSetup{}, errProof
	}
	if replacing && proof != "" {
		verified, err := h.verifyFactor(ctx, tx, Actor(ctx), proof)
		if err != nil {
			return api.TotpSetup{}, err
		}
		if verified == invalidFactor {
			return api.TotpSetup{}, errProof
		}
		if verified == recoveryFactor {
			// The response might be lost after consuming the last recovery code.
			if _, err = tx.Exec(ctx, `UPDATE sessions SET recovery_verified_at=statement_timestamp() WHERE token_hash=$1`, session.hash); err != nil {
				return api.TotpSetup{}, err
			}
		}
	}
	setup, sealed, err := h.newSetup(email, setupScope(ctx, replacing))
	if err != nil {
		return api.TotpSetup{}, err
	}
	setup.SessionTag = &session.tag
	_, err = tx.Exec(ctx, `INSERT INTO totp_setups(session_hash,secret_ciphertext,expires_at,replacing) VALUES($1,$2,$3,$4)
		ON CONFLICT(session_hash) DO UPDATE SET secret_ciphertext=EXCLUDED.secret_ciphertext,
		expires_at=EXCLUDED.expires_at,replacing=EXCLUDED.replacing,key_version=1,attempts=0`, session.hash, sealed, setup.ExpiresAt, replacing)
	return setup, err
}

func (h *handlers) confirmSetup(ctx context.Context, tx pgx.Tx, proof string, enrolled bool) ([]string, error) {
	// The server derives the required setup kind from the live factor. Both
	// the pending row and its sealed seed must match this session and kind.
	var sealed []byte
	err := tx.QueryRow(ctx, `UPDATE totp_setups SET attempts=attempts+1 WHERE session_hash=$1 AND replacing=$2
		AND expires_at>statement_timestamp() AND attempts<5 AND key_version=1 RETURNING secret_ciphertext`,
		capturedSession(ctx).hash, enrolled).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProof
	}
	if err != nil {
		return nil, err
	}
	return h.enroll(ctx, tx, Actor(ctx), sealed, setupScope(ctx, enrolled), proof, enrolled)
}
