package github

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrKeyUnavailable = errors.New("configure STILL_TOTP_KEY on the server before saving GitHub credentials")

var errSecretField = errors.New("invalid GitHub secret field")

func secretAEAD() cipher.AEAD {
	key, err := hex.DecodeString(os.Getenv("STILL_TOTP_KEY"))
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

func secretScope(workspaceID, field string) []byte {
	return []byte("still/github/v1/" + workspaceID + "/" + field)
}

func validField(field string) bool {
	return field == "private-key" || field == "webhook-secret"
}

func Seal(workspaceID, field, value string) ([]byte, error) {
	if !validField(field) {
		return nil, errSecretField
	}
	aead := secretAEAD()
	if aead == nil {
		return nil, ErrKeyUnavailable
	}
	return aead.Seal(nil, nil, []byte(value), secretScope(workspaceID, field)), nil
}

func Open(workspaceID, field string, sealed []byte) (string, error) {
	if !validField(field) {
		return "", errSecretField
	}
	if len(sealed) == 0 {
		return "", nil
	}
	aead := secretAEAD()
	if aead == nil {
		return "", ErrKeyUnavailable
	}
	plain, err := aead.Open(nil, nil, sealed, secretScope(workspaceID, field))
	if err != nil {
		return "", ErrKeyUnavailable
	}
	return string(plain), nil
}

// VerifyDeploymentKey checks that every saved GitHub credential can be
// decrypted with STILL_TOTP_KEY before serving traffic. Never include key
// material, secrets or workspace identifiers in errors.
func VerifyDeploymentKey(ctx context.Context, pool *pgxpool.Pool) error {
	unreadable := errors.New("could not read saved GitHub credentials")
	rows, err := pool.Query(ctx, `SELECT workspace_id, private_key_ciphertext, webhook_secret_ciphertext
		FROM github_connections WHERE private_key_ciphertext IS NOT NULL OR webhook_secret_ciphertext IS NOT NULL`)
	if err != nil {
		return unreadable
	}
	defer rows.Close()
	for rows.Next() {
		var workspaceID string
		var key, secret []byte
		if err := rows.Scan(&workspaceID, &key, &secret); err != nil {
			return unreadable
		}
		if len(key) > 0 {
			if _, err := Open(workspaceID, "private-key", key); err != nil {
				return errors.New("cannot decrypt saved GitHub credentials; restore the matching STILL_TOTP_KEY and database backup")
			}
		}
		if len(secret) > 0 {
			if _, err := Open(workspaceID, "webhook-secret", secret); err != nil {
				return errors.New("cannot decrypt saved GitHub credentials; restore the matching STILL_TOTP_KEY and database backup")
			}
		}
	}
	if rows.Err() != nil {
		return unreadable
	}
	return nil
}
