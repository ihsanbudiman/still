package assistant

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/llm"
)

var errEncryptionKeyUnavailable = errors.New("configure STILL_TOTP_KEY on the server before saving an API key")

func aiKeyAEAD() cipher.AEAD {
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

func aiKeyScope(workspaceID string) []byte {
	return []byte("still/ai/v1/" + workspaceID + "/api-key")
}

func sealAPIKey(workspaceID, apiKey string) ([]byte, error) {
	aead := aiKeyAEAD()
	if aead == nil {
		return nil, errEncryptionKeyUnavailable
	}
	return aead.Seal(nil, nil, []byte(apiKey), aiKeyScope(workspaceID)), nil
}

func openAPIKey(workspaceID string, ciphertext []byte) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	aead := aiKeyAEAD()
	if aead == nil {
		return "", errEncryptionKeyUnavailable
	}
	plain, err := aead.Open(nil, nil, ciphertext, aiKeyScope(workspaceID))
	if err != nil {
		return "", errEncryptionKeyUnavailable
	}
	return string(plain), nil
}

// VerifyDeploymentKey checks that every workspace AI provider key saved in
// PostgreSQL can be decrypted with STILL_TOTP_KEY before serving traffic.
// Never propagate key material, secrets or individual workspace identifiers.
func VerifyDeploymentKey(ctx context.Context, pool *pgxpool.Pool) error {
	unreadable := errors.New("could not read saved AI provider credentials")
	rows, err := pool.Query(ctx, `SELECT workspace_id, api_key_ciphertext FROM ai_settings WHERE api_key_ciphertext IS NOT NULL`)
	if err != nil {
		return unreadable
	}
	defer rows.Close()
	for rows.Next() {
		var workspaceID string
		var sealed []byte
		if err := rows.Scan(&workspaceID, &sealed); err != nil {
			return unreadable
		}
		if _, err := openAPIKey(workspaceID, sealed); err != nil {
			return errors.New("cannot decrypt saved AI provider credentials; restore the matching STILL_TOTP_KEY and database backup")
		}
	}
	if rows.Err() != nil {
		return unreadable
	}
	return nil
}

type cachedProvider struct {
	digest   [sha256.Size]byte
	provider llm.Provider
}

type providerCache struct {
	mu      sync.RWMutex
	entries map[string]cachedProvider
}

func newProviderCache() *providerCache {
	return &providerCache{entries: map[string]cachedProvider{}}
}

func providerCacheDigest(provider, baseURL string, keyCiphertext []byte) [sha256.Size]byte {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d:%s\n%d:%s\n%d:", len(provider), provider, len(baseURL), baseURL, len(keyCiphertext))
	_, _ = h.Write(keyCiphertext)
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}

func (c *providerCache) get(workspaceID string, digest [sha256.Size]byte) (llm.Provider, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	entry, ok := c.entries[workspaceID]
	c.mu.RUnlock()
	if !ok || entry.digest != digest {
		return nil, false
	}
	return entry.provider, true
}

func (c *providerCache) put(workspaceID string, digest [sha256.Size]byte, provider llm.Provider) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries[workspaceID] = cachedProvider{digest: digest, provider: provider}
	c.mu.Unlock()
}

func (c *providerCache) evict(workspaceID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.entries, workspaceID)
	c.mu.Unlock()
}

func effectiveConfigFromValues(provider, baseURL string, models []string, hasDBKey bool, envCfg *llm.Config, envProvider llm.Provider) (*llm.Config, api.AiConfigSource, bool) {
	if provider != "" {
		return &llm.Config{
			Provider: provider,
			BaseURL:  baseURL,
			Models:   slices.Clone(models),
		}, api.AiConfigSourceAdmin, hasDBKey
	}
	if envCfg != nil && envProvider != nil {
		return envCfg, api.AiConfigSourceEnv, envCfg.APIKey != ""
	}
	return nil, api.AiConfigSourceNone, false
}

// effectiveConfig returns the active provider metadata without decrypting the
// API key or allocating an HTTP client.
func (d Deps) effectiveConfig(s Settings) (*llm.Config, api.AiConfigSource, bool) {
	return effectiveConfigFromValues(s.Provider, s.BaseURL, s.Models, len(s.APIKeyCiphertext) > 0, d.Config, d.Provider)
}

// resolveProvider returns the active config and provider client for workspaceID.
// When the workspace has an admin-configured provider in PostgreSQL, it takes
// precedence over the server environment configuration.
func (d Deps) resolveProvider(workspaceID string, s Settings) (*llm.Config, llm.Provider, error) {
	if s.Provider == "" {
		if d.cache != nil {
			d.cache.evict(workspaceID)
		}
		if d.Config != nil && d.Provider != nil {
			return d.Config, d.Provider, nil
		}
		return nil, nil, nil
	}
	meta := &llm.Config{
		Provider: s.Provider,
		BaseURL:  s.BaseURL,
		Models:   slices.Clone(s.Models),
	}
	digest := providerCacheDigest(s.Provider, s.BaseURL, s.APIKeyCiphertext)
	if cached, ok := d.cache.get(workspaceID, digest); ok {
		return meta, cached, nil
	}
	apiKey, err := openAPIKey(workspaceID, s.APIKeyCiphertext)
	if err != nil {
		return nil, nil, err
	}
	p, err := llm.New(llm.Config{
		Provider: s.Provider,
		BaseURL:  s.BaseURL,
		APIKey:   apiKey,
		Models:   meta.Models,
	})
	if err != nil {
		return nil, nil, err
	}
	d.cache.put(workspaceID, digest, p)
	return meta, p, nil
}

func hasControlChar(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
