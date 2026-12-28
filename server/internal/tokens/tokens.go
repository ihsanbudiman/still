// Package tokens issues and authenticates personal access tokens.
package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/idempotency"
	"still/internal/store"
	"still/internal/tools"
)

const (
	secretPrefix     = "still_pat_"
	secretBodyLen    = 43
	secretLen        = len(secretPrefix) + secretBodyLen
	displayPrefixLen = len(secretPrefix) + 6
	maxActiveTokens  = 20
	maxListedTokens  = 500
)

// ErrInvalid is returned for every unusable token, without saying why.
var ErrInvalid = errors.New("invalid personal token")

// Token is an authenticated personal or agent-session token and the principal it acts for.
type Token struct {
	ID           string
	WorkspaceID  string
	UserID       string
	Role         string
	Scopes       []tools.Scope
	Principal    auth.Principal
	AgentSession *AgentSessionScope
}

type authRow struct {
	id, workspaceID, userID string
	scopes                  []string
	role                    string
	live, active            bool
	requireTotp, factor     bool
}

// Authenticate checks a personal or agent session token and returns the principal it acts for.
func Authenticate(ctx context.Context, pool *pgxpool.Pool, secret string) (Token, error) {
	if strings.HasPrefix(secret, AgentSecretPrefix) {
		return authenticateAgentSession(ctx, pool, secret)
	}
	if !validSecret(secret) {
		return Token{}, ErrInvalid
	}
	sum := sha256.Sum256([]byte(secret))
	var row authRow
	err := pool.QueryRow(ctx, `SELECT t.id,t.workspace_id,t.user_id,t.scopes,
		t.revoked_at IS NULL AND t.expires_at > statement_timestamp(),
		m.role,m.active,w.require_totp,
		EXISTS(SELECT FROM totp_factors f WHERE f.workspace_id=m.workspace_id AND f.user_id=m.user_id)
		FROM personal_tokens t
		JOIN memberships m ON m.workspace_id=t.workspace_id AND m.user_id=t.user_id
		JOIN workspaces w ON w.id=t.workspace_id
		WHERE t.hash=$1`, sum[:]).
		Scan(&row.id, &row.workspaceID, &row.userID, &row.scopes, &row.live, &row.role, &row.active,
			&row.requireTotp, &row.factor)
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, ErrInvalid
	}
	if err != nil {
		return Token{}, fmt.Errorf("tokens: authenticate lookup: %w", err)
	}
	// Deactivation and a new password revoke the row itself, in their own
	// transactions.
	if !row.live || !row.active {
		return Token{}, ErrInvalid
	}
	if row.requireTotp && !row.factor {
		return Token{}, ErrInvalid
	}
	check := func(ctx context.Context, db auth.Querier) (bool, error) {
		var ok bool
		err := db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM personal_tokens
			WHERE workspace_id=$1 AND user_id=$2 AND id=$3
			AND revoked_at IS NULL AND expires_at>statement_timestamp())`,
			row.workspaceID, row.userID, row.id).Scan(&ok)
		return ok, err
	}
	touch(ctx, pool, row.workspaceID, row.id)
	return Token{
		ID:          row.id,
		WorkspaceID: row.workspaceID,
		UserID:      row.userID,
		Role:        row.role,
		Scopes:      effectiveScopes(row.scopes, row.role),
		Principal:   auth.CredentialPrincipal(row.workspaceID, row.userID, check),
	}, nil
}

func validSecret(secret string) bool {
	if len(secret) != secretLen || !strings.HasPrefix(secret, secretPrefix) {
		return false
	}
	body := secret[len(secretPrefix):]
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || len(raw) != 32 {
		return false
	}
	// Reject non-canonical encodings and embedded newlines accepted by the decoder.
	return base64.RawURLEncoding.EncodeToString(raw) == body
}

func effectiveScopes(stored []string, role string) []tools.Scope {
	set := make(map[string]bool, len(stored))
	for _, s := range stored {
		set[s] = true
	}
	out := make([]tools.Scope, 0, 3)
	if set[string(tools.ScopeRead)] {
		out = append(out, tools.ScopeRead)
	}
	if set[string(tools.ScopeWrite)] && role != "viewer" {
		out = append(out, tools.ScopeWrite)
	}
	if set[string(tools.ScopeAdmin)] && role == "admin" {
		out = append(out, tools.ScopeAdmin)
	}
	return out
}

// Best-effort telemetry, like auth.touch: never wait on a locked row and never
// fail the authentication that already succeeded.
func touch(ctx context.Context, pool *pgxpool.Pool, workspaceID, id string) {
	_, _ = pool.Exec(ctx, `WITH available AS (
		SELECT id FROM workspaces WHERE id=$1 FOR SHARE SKIP LOCKED),
	due AS (
		SELECT t.id FROM personal_tokens t JOIN available ON available.id=t.workspace_id
		WHERE t.id=$2 AND (t.last_used_at IS NULL OR t.last_used_at<statement_timestamp()-interval '5 minutes')
		FOR UPDATE OF t SKIP LOCKED)
	UPDATE personal_tokens t SET last_used_at=statement_timestamp()
	FROM due WHERE t.id=due.id`, workspaceID, id)
}

// Register mounts the account and administrative token routes.
func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	mux.HandleFunc("GET /api/v1/account/tokens", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		listMyTokens(w, r, pool)
	}))
	mux.HandleFunc("POST /api/v1/account/tokens", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		createToken(w, r, pool)
	}))
	mux.HandleFunc("DELETE /api/v1/account/tokens/{id}", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		revokeToken(w, r, pool, false)
	}))
	mux.HandleFunc("GET /api/v1/admin/tokens", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		listAllTokens(w, r, pool)
	}))
	mux.HandleFunc("DELETE /api/v1/admin/tokens/{id}", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		revokeToken(w, r, pool, true)
	}))
}

func listMyTokens(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		rows, err := tx.DB().Query(ctx, `SELECT id,name,prefix,scopes,created_at,expires_at,last_used_at,revoked_at
			FROM personal_tokens
			WHERE workspace_id=$1 AND user_id=$2
			AND ((revoked_at IS NULL AND expires_at>statement_timestamp())
				OR revoked_at>=statement_timestamp()-interval '90 days'
				OR (revoked_at IS NULL AND expires_at>statement_timestamp()-interval '90 days'))
			ORDER BY created_at DESC,id DESC`, tx.Actor.WorkspaceID, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []api.Token{}
		for rows.Next() {
			var t api.Token
			var scopes []string
			if err := rows.Scan(&t.Id, &t.Name, &t.Prefix, &scopes, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt); err != nil {
				return nil, err
			}
			t.Scopes = apiScopes(scopes)
			out = append(out, t)
		}
		return out, rows.Err()
	})
}

func listAllTokens(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", "workspace.admin"); err != nil {
			return nil, err
		}
		rows, err := tx.DB().Query(ctx, `SELECT t.id,t.name,t.prefix,t.scopes,t.created_at,t.expires_at,
			t.last_used_at,t.revoked_at,u.id,u.name
			FROM personal_tokens t JOIN users u ON u.id=t.user_id
			WHERE t.workspace_id=$1
			ORDER BY (t.revoked_at IS NULL AND t.expires_at>statement_timestamp()) DESC,
				t.created_at DESC,t.id DESC
			LIMIT $2`, tx.Actor.WorkspaceID, maxListedTokens)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []api.Token{}
		for rows.Next() {
			var t api.Token
			var scopes []string
			var owner api.Person
			if err := rows.Scan(&t.Id, &t.Name, &t.Prefix, &scopes, &t.CreatedAt, &t.ExpiresAt,
				&t.LastUsedAt, &t.RevokedAt, &owner.Id, &owner.Name); err != nil {
				return nil, err
			}
			t.Scopes = apiScopes(scopes)
			t.Owner = &owner
			out = append(out, t)
		}
		return out, rows.Err()
	})
}

func createToken(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	var in api.CreateTokenInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	retry, keyErr := idempotency.New(r, &in)
	ctx := r.Context()
	actor := auth.Actor(ctx)
	var status int
	var response json.RawMessage
	var first *api.CreatedToken
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		current, err := auth.Current(ctx, tx)
		if err != nil {
			return err
		}
		if !current {
			return change.Unauthorized
		}
		if keyErr != nil {
			return keyErr
		}
		// Serialize token creation per person so the active-token limit holds.
		var role string
		err = tx.QueryRow(ctx, `SELECT role FROM memberships
			WHERE workspace_id=$1 AND user_id=$2 AND active FOR UPDATE`,
			actor.WorkspaceID, actor.UserID).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			return change.Unauthorized
		}
		if err != nil {
			return err
		}
		current, err = auth.Current(ctx, tx)
		if err != nil {
			return err
		}
		if !current {
			return change.Unauthorized
		}
		row, err := retry.Claim(ctx, store.New(tx), actor)
		if err != nil {
			return err
		}
		if row.Status.Valid {
			if row.ProjectID != nil {
				return change.NotFound
			}
			status, response = int(row.Status.Int32), row.Response
			return nil
		}
		created, receipt, err := applyCreateToken(ctx, tx, actor, role, in)
		if err != nil {
			return err
		}
		status = http.StatusCreated
		first = &created
		response, err = idempotency.Save(ctx, store.New(tx), row, "", status, receipt)
		return err
	})
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	if first != nil {
		httpx.JSON(w, status, *first)
		return
	}
	change.Respond(w, status, response, nil)
}

func applyCreateToken(ctx context.Context, tx pgx.Tx, actor access.Actor, role string, in api.CreateTokenInput) (api.CreatedToken, api.CreatedToken, error) {
	var none api.CreatedToken
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return none, none, change.Invalid("Enter a token name of 1–80 characters without control characters.")
	}
	scopes, err := normalizeScopes(in.Scopes)
	if err != nil {
		return none, none, err
	}
	hasWrite, hasAdmin := false, false
	for _, s := range scopes {
		if s == string(tools.ScopeWrite) {
			hasWrite = true
		}
		if s == string(tools.ScopeAdmin) {
			hasAdmin = true
		}
	}
	if hasAdmin && role != "admin" {
		return none, none, change.Forbidden
	}
	if role == "viewer" && hasWrite {
		return none, none, change.Forbidden
	}
	maxDays, err := tokenMaxDays(ctx, tx, actor.WorkspaceID)
	if err != nil {
		return none, none, err
	}
	if in.ExpiresInDays < 1 || in.ExpiresInDays > maxDays {
		return none, none, change.Invalid(fmt.Sprintf("Choose an expiry between 1 and %d days.", maxDays))
	}
	var active int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM personal_tokens
		WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL AND expires_at>statement_timestamp()`,
		actor.WorkspaceID, actor.UserID).Scan(&active)
	if err != nil {
		return none, none, err
	}
	if active >= maxActiveTokens {
		return none, none, change.Conflict("token_limit", "You can have at most 20 active tokens. Revoke one before creating another.")
	}
	var ownerName, ownerEmail string
	if err := tx.QueryRow(ctx, `SELECT name,email FROM users WHERE id=$1`, actor.UserID).Scan(&ownerName, &ownerEmail); err != nil {
		return none, none, err
	}
	secret, err := newSecret()
	if err != nil {
		return none, none, err
	}
	sum := sha256.Sum256([]byte(secret))
	var id string
	var createdAt, expiresAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,scopes,expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,statement_timestamp()+$7::int*interval '1 day')
		RETURNING id,created_at,expires_at`,
		actor.WorkspaceID, actor.UserID, name, secret[:displayPrefixLen], sum[:], scopes, in.ExpiresInDays).
		Scan(&id, &createdAt, &expiresAt)
	if err != nil {
		return none, none, err
	}
	info := auditInfo{
		ID: id, Name: name, Prefix: secret[:displayPrefixLen], Scopes: scopes, ExpiresAt: expiresAt,
		OwnerID: actor.UserID, OwnerName: ownerName, OwnerEmail: ownerEmail,
	}
	if err := recordTokenAudit(ctx, tx, actor, "token.created", info); err != nil {
		return none, none, err
	}
	view := api.CreatedToken{
		Id: id, Name: name, Prefix: info.Prefix, Scopes: apiScopes(scopes),
		CreatedAt: createdAt, ExpiresAt: expiresAt,
	}
	first := view
	first.Secret = &secret
	return first, view, nil
}

func normalizeScopes(in *[]api.TokenScope) ([]string, error) {
	if in == nil {
		return []string{string(tools.ScopeRead)}, nil
	}
	if len(*in) < 1 || len(*in) > 3 {
		return nil, change.Invalid("Choose 1 to 3 scopes: read, write or admin.")
	}
	seen := map[api.TokenScope]bool{}
	for _, s := range *in {
		if !s.Valid() {
			return nil, change.Invalid("Choose valid token scopes: read, write or admin.")
		}
		if seen[s] {
			return nil, change.Invalid("Choose each token scope only once.")
		}
		seen[s] = true
	}
	out := make([]string, 0, len(seen))
	for _, s := range []api.TokenScope{api.TokenScopeRead, api.TokenScopeWrite, api.TokenScopeAdmin} {
		if seen[s] {
			out = append(out, string(s))
		}
	}
	return out, nil
}

func tokenMaxDays(ctx context.Context, tx pgx.Tx, workspaceID string) (int, error) {
	var days int
	err := tx.QueryRow(ctx, `SELECT token_max_days FROM ai_settings WHERE workspace_id=$1`, workspaceID).Scan(&days)
	if errors.Is(err, pgx.ErrNoRows) {
		return 90, nil
	}
	if err != nil {
		return 0, err
	}
	return days, nil
}

func newSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("tokens: generate secret: %w", err)
	}
	return secretPrefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func apiScopes(stored []string) []api.TokenScope {
	set := make(map[string]bool, len(stored))
	for _, s := range stored {
		set[s] = true
	}
	out := make([]api.TokenScope, 0, len(stored))
	for _, s := range []api.TokenScope{api.TokenScopeRead, api.TokenScopeWrite, api.TokenScopeAdmin} {
		if set[string(s)] {
			out = append(out, s)
		}
	}
	return out
}

type auditInfo struct {
	ID, Name, Prefix               string
	Scopes                         []string
	ExpiresAt                      time.Time
	OwnerID, OwnerName, OwnerEmail string
	RevokedAt                      *time.Time
}

func recordTokenAudit(ctx context.Context, tx pgx.Tx, actor access.Actor, action string, info auditInfo) error {
	detail := fmt.Sprintf("%s (%s); scopes %s; expires %s; owner %s <%s>",
		info.Name, info.Prefix, strings.Join(info.Scopes, ","),
		info.ExpiresAt.UTC().Format(time.RFC3339), info.OwnerName, info.OwnerEmail)
	if utf8.RuneCountInString(detail) > 500 {
		detail = string([]rune(detail)[:500])
	}
	after := map[string]any{
		"tokenId": info.ID, "name": info.Name, "prefix": info.Prefix,
		"scopes": info.Scopes, "expiresAt": info.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"ownerId": info.OwnerID, "ownerName": info.OwnerName, "ownerEmail": info.OwnerEmail,
	}
	if info.RevokedAt != nil {
		after["revokedAt"] = info.RevokedAt.UTC().Format(time.RFC3339Nano)
	}
	data, err := json.Marshal(after)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,after_state)
		VALUES ($1,NULL,$2,$3,'security',$4,$5,$6,$7::jsonb)`,
		actor.WorkspaceID, actor.UserID, change.Source(ctx, "api"), action, info.Name, detail, data)
	return err
}

func revokeToken(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, admin bool) {
	var input struct{}
	if !httpx.Decode(w, r, &input) {
		return
	}
	retry, keyErr := idempotency.New(r, &input)
	ctx := r.Context()
	actor := auth.Actor(ctx)
	id := strings.ToLower(r.PathValue("id"))
	var status int
	var response json.RawMessage
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Role changes lock the workspace too, so the checks below stay true.
		if _, err := tx.Exec(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR SHARE`, actor.WorkspaceID); err != nil {
			return err
		}
		current, err := auth.Current(ctx, tx)
		if err != nil {
			return err
		}
		if !current {
			return change.Unauthorized
		}
		if admin {
			if err := checkAdmin(ctx, tx, actor); err != nil {
				return err
			}
		}
		if keyErr != nil {
			return keyErr
		}
		if !change.ValidID(id) {
			return change.NotFound
		}
		query := `SELECT t.id,t.name,t.prefix,t.scopes,t.expires_at,t.revoked_at,
			t.user_id,t.workspace_id,u.name,u.email
			FROM personal_tokens t JOIN users u ON u.id=t.user_id
			WHERE t.workspace_id=$1 AND t.id=$2`
		args := []any{actor.WorkspaceID, id}
		if !admin {
			query += ` AND t.user_id=$3`
			args = append(args, actor.UserID)
		}
		query += ` FOR UPDATE OF t`
		var info auditInfo
		var workspaceID string
		var revokedAt *time.Time
		err = tx.QueryRow(ctx, query, args...).Scan(&info.ID, &info.Name, &info.Prefix, &info.Scopes,
			&info.ExpiresAt, &revokedAt, &info.OwnerID, &workspaceID, &info.OwnerName, &info.OwnerEmail)
		if errors.Is(err, pgx.ErrNoRows) {
			return change.NotFound
		}
		if err != nil {
			return err
		}
		current, err = auth.Current(ctx, tx)
		if err != nil {
			return err
		}
		if !current {
			return change.Unauthorized
		}
		if admin {
			if err := checkAdmin(ctx, tx, actor); err != nil {
				return err
			}
		}
		row, err := retry.Claim(ctx, store.New(tx), actor)
		if err != nil {
			return err
		}
		if row.Status.Valid {
			if row.ProjectID != nil {
				return change.NotFound
			}
			status, response = int(row.Status.Int32), row.Response
			return nil
		}
		var body api.BatchResult
		if revokedAt != nil {
			body = api.BatchResult{AffectedCount: 0}
		} else {
			var now time.Time
			err = tx.QueryRow(ctx, `UPDATE personal_tokens SET revoked_at=statement_timestamp(),revoked_by=$3
				WHERE workspace_id=$1 AND id=$2 RETURNING revoked_at`, actor.WorkspaceID, id, actor.UserID).Scan(&now)
			if err != nil {
				return err
			}
			info.RevokedAt = &now
			if err := recordTokenAudit(ctx, tx, actor, "token.revoked", info); err != nil {
				return err
			}
			body = api.BatchResult{AffectedCount: 1}
		}
		status = http.StatusOK
		response, err = idempotency.Save(ctx, store.New(tx), row, "", status, body)
		return err
	})
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	change.Respond(w, status, response, nil)
}

func checkAdmin(ctx context.Context, tx pgx.Tx, actor access.Actor) error {
	status, err := access.Check(ctx, tx, actor, "", "workspace.admin")
	if err != nil {
		return err
	}
	switch status {
	case 0:
		return nil
	case http.StatusForbidden:
		return change.Forbidden
	default:
		return change.NotFound
	}
}
