package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/httpx"
)

func (h *handlers) startChallenge(ctx context.Context, tx pgx.Tx, a access.Actor, email string, version int64, enroll bool) (api.LoginChallenge, error) {
	var result api.LoginChallenge
	if h.key == nil {
		return result, errUnavailable
	}
	result.Challenge = randomToken()
	hash := tokenHash(result.Challenge)
	result.ExpiresAt = time.Now().UTC().Add(proofLifetime)
	var ciphertext []byte
	if enroll {
		setup, sealed, err := h.newSetup(email, seedScope(a, "challenge", hash))
		if err != nil {
			return result, err
		}
		result.Enrollment = &setup
		result.ExpiresAt = setup.ExpiresAt
		ciphertext = sealed
	}
	if _, err := tx.Exec(ctx, `DELETE FROM login_challenges WHERE workspace_id=$1 AND user_id=$2
		AND (expires_at<=statement_timestamp() OR attempts>=5 OR auth_version<>$3)`, a.WorkspaceID, a.UserID, version); err != nil {
		return result, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO login_challenges(token_hash,workspace_id,user_id,auth_version,enrollment_ciphertext,expires_at)
		VALUES($1,$2,$3,$4,$5,$6)`, hash, a.WorkspaceID, a.UserID, version, ciphertext, result.ExpiresAt)
	return result, err
}

func (h *handlers) challenge(w http.ResponseWriter, r *http.Request) {
	var in api.CompleteChallengeInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !validToken(in.Challenge) || !validCode(in.Code) {
		identityError(w, errProof)
		return
	}
	ctx := r.Context()
	hash := tokenHash(*in.Challenge)
	if !h.allowLookup(w, r, hash) {
		return
	}
	var a access.Actor
	err := h.pool.QueryRow(ctx, `SELECT workspace_id,user_id FROM login_challenges
		WHERE token_hash=$1 AND attempts<5 AND expires_at>statement_timestamp()`, hash).Scan(&a.WorkspaceID, &a.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		identityError(w, errProof)
		return
	}
	if err != nil {
		failed(w)
		return
	}
	if !h.factorLimit.allow(r.RemoteAddr, a.UserID, time.Now()) {
		throttled(w)
		return
	}
	var session issuedSession
	var result api.ChallengeResult
	code := strings.TrimSpace(*in.Code)
	err = h.identityTx(ctx, a.WorkspaceID, func(tx pgx.Tx) error {
		// Recheck the account, policy, factor state and expiry after any
		// wait. Increment in the same transaction as proof verification.
		var sealed []byte
		err := tx.QueryRow(ctx, `UPDATE login_challenges c SET attempts=c.attempts+1
			FROM memberships m JOIN workspaces w ON w.id=m.workspace_id
			LEFT JOIN totp_factors f USING(workspace_id,user_id)
			WHERE c.token_hash=$1 AND c.workspace_id=$2 AND c.user_id=$3
			AND c.workspace_id=m.workspace_id AND c.user_id=m.user_id AND m.active
			AND c.auth_version=m.auth_version AND c.expires_at>statement_timestamp() AND c.attempts<5 AND c.key_version=1
			AND (SELECT count(*) FROM memberships WHERE user_id=m.user_id AND active)=1
			AND ((c.enrollment_ciphertext IS NULL AND f.user_id IS NOT NULL) OR
			     (c.enrollment_ciphertext IS NOT NULL AND w.require_totp AND f.user_id IS NULL))
			RETURNING c.enrollment_ciphertext`, hash, a.WorkspaceID, a.UserID).Scan(&sealed)
		if err != nil {
			return err
		}
		var recovered bool
		if sealed != nil {
			codes, err := h.enroll(ctx, tx, a, sealed, seedScope(a, "challenge", hash), code, false)
			if err != nil || codes == nil {
				return err
			}
			result.RecoveryCodes = &codes
			if err = revokeCredentials(ctx, tx, a); err != nil {
				return err
			}
		} else {
			verified, err := h.verifyFactor(ctx, tx, a, code)
			if err != nil || verified == invalidFactor {
				return err
			}
			recovered = verified == recoveryFactor
			if _, err = tx.Exec(ctx, `DELETE FROM login_challenges WHERE token_hash=$1`, hash); err != nil {
				return err
			}
		}
		session, err = issueSession(ctx, tx, a, true, recovered)
		if err != nil {
			return err
		}
		result.Me, err = readProfile(tx.QueryRow(ctx, profile+profileWhere, a.WorkspaceID, a.UserID), session.tag)
		if err != nil {
			return err
		}
		return audit(ctx, tx, a, "login.mfa")
	})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && session.token == "") {
		identityError(w, errProof)
		return
	}
	if err != nil {
		identityError(w, err)
		return
	}
	http.SetCookie(w, h.sessionCookie(session.token, int(lifetime.Seconds())))
	httpx.JSON(w, http.StatusOK, result)
}

func validCode(code *string) bool {
	return code != nil && len(*code) <= 64 && strings.TrimSpace(*code) != ""
}
