package agents

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrKeyUnavailable = errors.New("the agent connection cannot be read with STILL_TOTP_KEY")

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

// What a ciphertext is for. legacyUse is an InstaBox key from before there were
// other sandbox services.
const (
	legacyUse      = "instabox-key"
	credentialsUse = "sandbox-credentials"
)

func providerKeyUse(id string) string { return "provider-key/" + id }

// The scope ties a ciphertext to one workspace and one use.
func secretScope(workspaceID, use string) []byte {
	return []byte("still/agents/v1/" + workspaceID + "/" + use)
}

func seal(workspaceID, use, value string) ([]byte, error) {
	aead := secretAEAD()
	if aead == nil {
		return nil, ErrKeyUnavailable
	}
	return aead.Seal(nil, nil, []byte(value), secretScope(workspaceID, use)), nil
}

func open(workspaceID, use string, sealed []byte) (string, error) {
	aead := secretAEAD()
	if aead == nil {
		return "", ErrKeyUnavailable
	}
	plain, err := aead.Open(nil, nil, sealed, secretScope(workspaceID, use))
	if err != nil {
		return "", ErrKeyUnavailable
	}
	return string(plain), nil
}

// VerifyDeploymentKey checks that every saved key of a sandbox service or an AI
// provider can be decrypted before serving traffic. Never include key material or workspace identifiers
// in errors.
func VerifyDeploymentKey(ctx context.Context, pool *pgxpool.Pool) error {
	unreadable := errors.New("could not read saved agent credentials")
	rows, err := pool.Query(ctx, `SELECT workspace_id,'',credentials_ciphertext FROM agent_settings WHERE credentials_ciphertext IS NOT NULL
		UNION ALL SELECT workspace_id,id,api_key_ciphertext FROM agent_providers WHERE api_key_ciphertext IS NOT NULL`)
	if err != nil {
		return unreadable
	}
	defer rows.Close()
	for rows.Next() {
		var workspaceID, provider string
		var sealed []byte
		if err := rows.Scan(&workspaceID, &provider, &sealed); err != nil {
			return unreadable
		}
		if provider == "" {
			_, err = openCredentials(workspaceID, sealed)
		} else {
			_, err = open(workspaceID, providerKeyUse(provider), sealed)
		}
		if err != nil {
			return errors.New("cannot decrypt saved agent credentials; restore the matching STILL_TOTP_KEY and database backup")
		}
	}
	if rows.Err() != nil {
		return unreadable
	}
	return nil
}
