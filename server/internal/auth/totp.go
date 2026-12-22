package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"still/internal/access"
	"still/internal/api"
)

const proofLifetime = 5 * time.Minute

func totpKey(encoded string) cipher.AEAD {
	key, err := hex.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil
	}
	return aead
}

// VerifyDeploymentKey checks every enrolled account before serving a restored
// database. Never propagate key material, seed data or individual identities.
func VerifyDeploymentKey(ctx context.Context, pool *pgxpool.Pool) error {
	h := handlers{key: totpKey(os.Getenv("STILL_TOTP_KEY"))}
	unreadable := errors.New("could not read enrolled two-step sign-in factors")
	rows, err := pool.Query(ctx, `SELECT workspace_id,user_id,key_version,secret_ciphertext FROM totp_factors`)
	if err != nil {
		return unreadable
	}
	defer rows.Close()
	for rows.Next() {
		var a access.Actor
		var version int
		var sealed []byte
		if err := rows.Scan(&a.WorkspaceID, &a.UserID, &version, &sealed); err != nil {
			return unreadable
		}
		if _, err := h.openSeed(sealed, seedScope(a, "factor", nil)); version != 1 || err != nil {
			return errors.New("cannot decrypt enrolled two-step sign-in factors; restore the matching STILL_TOTP_KEY and database backup")
		}
	}
	if rows.Err() != nil {
		return unreadable
	}
	return nil
}

// UUIDs are canonical database values. Pending seeds are additionally
// bound to the individual challenge or cookie digest and re-sealed on use.
func seedScope(a access.Actor, purpose string, binding []byte) []byte {
	return append([]byte("still/totp/v1/"+a.WorkspaceID+"/"+a.UserID+"/"+purpose+"/"), binding...)
}

func (h *handlers) newSetup(email string, scope []byte) (api.TotpSetup, []byte, error) {
	if h.key == nil {
		return api.TotpSetup{}, nil, errUnavailable
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Still", AccountName: email})
	if err != nil {
		return api.TotpSetup{}, nil, err
	}
	setup := api.TotpSetup{Secret: key.Secret(), Uri: key.URL(), ExpiresAt: time.Now().UTC().Add(proofLifetime)}
	return setup, h.key.Seal(nil, nil, []byte(setup.Secret), scope), nil
}

func (h *handlers) openSeed(ciphertext, scope []byte) (string, error) {
	if h.key == nil {
		return "", errUnavailable
	}
	secret, err := h.key.Open(nil, nil, ciphertext, scope)
	if err != nil {
		return "", errUnavailable
	}
	return string(secret), nil
}

// Ask the library to validate each window separately so the precise step,
// including any tolerated clock skew, is the one consumed in PostgreSQL.
func acceptedStep(secret, code string, now time.Time, last int64) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	opts := totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}
	for _, delta := range []time.Duration{30 * time.Second, 0, -30 * time.Second} {
		at := now.Add(delta)
		step := at.Unix() / 30
		if step <= last {
			continue
		}
		if ok, err := totp.ValidateCustom(code, secret, at, opts); err == nil && ok {
			return step, true
		}
	}
	return 0, false
}

func replaceCodes(ctx context.Context, tx pgx.Tx, a access.Actor) ([]string, error) {
	codes := make([]string, 10)
	hashes := make([][]byte, len(codes))
	for i := range codes {
		codes[i] = rand.Text()
		hashes[i] = tokenHash(codes[i])
	}
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE workspace_id=$1 AND user_id=$2`, a.WorkspaceID, a.UserID); err != nil {
		return nil, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO recovery_codes(workspace_id,user_id,code_hash)
		SELECT $1,$2,unnest($3::bytea[])`, a.WorkspaceID, a.UserID, hashes)
	return codes, err
}

// A nil kit means a failed proof. No credential rows are changed then; the
// caller commits just the attempt counter, not a session or a factor.
func (h *handlers) enroll(ctx context.Context, tx pgx.Tx, a access.Actor, ciphertext, scope []byte, code string, replacing bool) ([]string, error) {
	secret, err := h.openSeed(ciphertext, scope)
	if err != nil {
		return nil, err
	}
	step, ok := acceptedStep(secret, code, time.Now(), 0)
	if !ok {
		return nil, nil
	}
	sealed := h.key.Seal(nil, nil, []byte(secret), seedScope(a, "factor", nil))
	action := "totp.enable"
	query := `INSERT INTO totp_factors(workspace_id,user_id,secret_ciphertext,last_step) VALUES($1,$2,$3,$4)`
	if replacing {
		action = "totp.replace"
		query = `UPDATE totp_factors SET secret_ciphertext=$3,last_step=$4,key_version=1,enabled_at=statement_timestamp()
			WHERE workspace_id=$1 AND user_id=$2`
	}
	tag, err := tx.Exec(ctx, query, a.WorkspaceID, a.UserID, sealed, step)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, errSession
	}
	if err = audit(ctx, tx, a, action); err != nil {
		return nil, err
	}
	return replaceCodes(ctx, tx, a)
}

type factorKind int

const (
	invalidFactor factorKind = iota
	appFactor
	recoveryFactor
)

func (h *handlers) verifyFactor(ctx context.Context, tx pgx.Tx, a access.Actor, code string) (factorKind, error) {
	var ciphertext []byte
	var last int64
	err := tx.QueryRow(ctx, `SELECT secret_ciphertext,last_step FROM totp_factors WHERE workspace_id=$1 AND user_id=$2 AND key_version=1`, a.WorkspaceID, a.UserID).Scan(&ciphertext, &last)
	if err != nil {
		return invalidFactor, err
	}
	secret, err := h.openSeed(ciphertext, seedScope(a, "factor", nil))
	if err != nil {
		return invalidFactor, err
	}
	if len(code) == 6 {
		step, ok := acceptedStep(secret, code, time.Now(), last)
		if !ok {
			return invalidFactor, nil
		}
		tag, err := tx.Exec(ctx, `UPDATE totp_factors SET last_step=$3 WHERE workspace_id=$1 AND user_id=$2 AND last_step<$3`, a.WorkspaceID, a.UserID, step)
		if err != nil || tag.RowsAffected() != 1 {
			return invalidFactor, err
		}
		return appFactor, nil
	}
	tag, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE workspace_id=$1 AND user_id=$2 AND code_hash=$3`, a.WorkspaceID, a.UserID, tokenHash(strings.ToUpper(code)))
	if err != nil || tag.RowsAffected() != 1 {
		return invalidFactor, err
	}
	return recoveryFactor, audit(ctx, tx, a, "recovery.use")
}
