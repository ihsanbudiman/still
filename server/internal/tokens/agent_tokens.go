package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/auth"
	"still/internal/store"
	"still/internal/tools"
)

const (
	// AgentSecretPrefix marks a short-lived, session-scoped MCP token for a
	// coding agent session.
	AgentSecretPrefix = "still_agt_"
	agentSecretLen    = len(AgentSecretPrefix) + secretBodyLen
)

// AgentSessionScope restricts an agent session token to one active session and
// its issue.
type AgentSessionScope struct {
	SessionID string
	ProjectID string
	IssueID   string
	IssueKey  string
}

// MintAgentSession creates a short-lived MCP credential bound to an active
// agent session. It is only called server-side by the agent runner.
func MintAgentSession(ctx context.Context, pool *pgxpool.Pool, sessionID string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.New("tokens: agent session token TTL must be positive")
	}
	var workspaceID, projectID, issueID, userID string
	err := pool.QueryRow(ctx, `SELECT workspace_id, project_id, issue_id, delegated_by
		FROM agent_sessions
		WHERE id = $1 AND finished_at IS NULL`, sessionID).
		Scan(&workspaceID, &projectID, &issueID, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalid
	}
	if err != nil {
		return "", fmt.Errorf("tokens: lookup agent session: %w", err)
	}
	secret, err := newAgentSecret()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(secret))
	expiresAt := time.Now().UTC().Add(ttl)
	_, err = store.New(pool).InsertAgentSessionToken(ctx, store.InsertAgentSessionTokenParams{
		WorkspaceID: workspaceID,
		ProjectID:   projectID,
		IssueID:     issueID,
		SessionID:   sessionID,
		UserID:      userID,
		Hash:        sum[:],
		ExpiresAt:   pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if err != nil {
		return "", fmt.Errorf("tokens: insert agent session token: %w", err)
	}
	return secret, nil
}

// RevokeAgentSession revokes every active session-scoped MCP token for a session.
func RevokeAgentSession(ctx context.Context, db store.DBTX, sessionID string) error {
	return store.New(db).RevokeAgentSessionTokens(ctx, sessionID)
}

// SweepExpiredAgentSessions deletes long-expired and long-revoked session tokens.
func SweepExpiredAgentSessions(ctx context.Context, db store.DBTX) error {
	return store.New(db).SweepExpiredAgentSessionTokens(ctx)
}

func newAgentSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("tokens: generate agent secret: %w", err)
	}
	return AgentSecretPrefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func validAgentSecret(secret string) bool {
	if len(secret) != agentSecretLen || !strings.HasPrefix(secret, AgentSecretPrefix) {
		return false
	}
	body := secret[len(AgentSecretPrefix):]
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || len(raw) != 32 {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(raw) == body
}

func authenticateAgentSession(ctx context.Context, pool *pgxpool.Pool, secret string) (Token, error) {
	if !validAgentSecret(secret) {
		return Token{}, ErrInvalid
	}
	sum := sha256.Sum256([]byte(secret))
	row, err := store.New(pool).AuthenticateAgentSessionToken(ctx, sum[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, ErrInvalid
	}
	if err != nil {
		return Token{}, fmt.Errorf("tokens: authenticate agent session lookup: %w", err)
	}
	if !row.TokenLive || !row.SessionLive || !row.Active {
		return Token{}, ErrInvalid
	}
	if row.RequireTotp && !row.HasFactor {
		return Token{}, ErrInvalid
	}
	check := func(ctx context.Context, db auth.Querier) (bool, error) {
		var ok bool
		err := db.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM agent_session_tokens t
			JOIN agent_sessions s ON s.project_id = t.project_id AND s.id = t.session_id
			JOIN issues i ON i.project_id = t.project_id AND i.id = t.issue_id
			WHERE t.workspace_id = $1 AND t.user_id = $2 AND t.id = $3
			  AND t.revoked_at IS NULL AND t.expires_at > statement_timestamp()
			  AND s.finished_at IS NULL AND i.deleted_at IS NULL
		)`, row.WorkspaceID, row.UserID, row.ID).Scan(&ok)
		return ok, err
	}
	// Agent session tokens may only ever hold read and write scopes, never admin.
	scopes := effectiveScopes([]string{string(tools.ScopeRead), string(tools.ScopeWrite)}, row.Role)
	return Token{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		UserID:      row.UserID,
		Role:        row.Role,
		Scopes:      scopes,
		Principal:   auth.CredentialPrincipal(row.WorkspaceID, row.UserID, check),
		AgentSession: &AgentSessionScope{
			SessionID: row.SessionID,
			ProjectID: row.ProjectID,
			IssueID:   row.IssueID,
			IssueKey:  row.IssueKey,
		},
	}, nil
}
