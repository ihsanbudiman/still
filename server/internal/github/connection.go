package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/idempotency"
	"still/internal/store"
)

type routeDB interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type routeConnRow struct {
	exists        bool
	version       int64
	appID         *int64
	appName       string
	appURL        string
	privateKey    []byte
	webhookSecret []byte
	syncedAt      *time.Time
	lastDelivery  *time.Time
	errorCode     string
}

func routeConnectionRow(ctx context.Context, db routeDB, workspaceID string) (routeConnRow, error) {
	row := routeConnRow{version: 1}
	err := db.QueryRow(ctx, `SELECT version, app_id, app_name, app_url, private_key_ciphertext,
		webhook_secret_ciphertext, synced_at, last_delivery_at, error_code
		FROM github_connections WHERE workspace_id=$1`, workspaceID).
		Scan(&row.version, &row.appID, &row.appName, &row.appURL, &row.privateKey,
			&row.webhookSecret, &row.syncedAt, &row.lastDelivery, &row.errorCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil
	}
	if err != nil {
		return routeConnRow{}, err
	}
	row.exists = true
	return row, nil
}

func routeConnectionView(ctx context.Context, db routeDB, origin string, actor access.Actor, workspaceID string) (api.GithubConnection, error) {
	out := api.GithubConnection{
		WebhookUrl:   strings.TrimRight(origin, "/") + "/api/v1/github/webhook",
		Repositories: []api.GithubRepository{},
		Version:      1,
	}
	var appID *int64
	var appName, appURL, errorCode string
	var connectedBy, connectedName *string
	var connectedAt, lastDelivery, syncedAt *time.Time
	var webhookConfigured bool
	err := db.QueryRow(ctx, `SELECT c.version, c.app_id, c.app_name, c.app_url, c.connected_by, u.name,
		c.connected_at, c.webhook_secret_ciphertext IS NOT NULL, c.last_delivery_at, c.synced_at, c.error_code
		FROM github_connections c LEFT JOIN users u ON u.id=c.connected_by
		WHERE c.workspace_id=$1`, workspaceID).
		Scan(&out.Version, &appID, &appName, &appURL, &connectedBy, &connectedName,
			&connectedAt, &webhookConfigured, &lastDelivery, &syncedAt, &errorCode)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return api.GithubConnection{}, err
	}
	if err == nil && appID != nil {
		out.Connected = true
		out.AppId = appID
		out.AppName = &appName
		out.AppUrl = &appURL
		if connectedBy != nil && connectedName != nil {
			out.ConnectedBy = &api.Person{Id: *connectedBy, Name: *connectedName}
		}
		out.ConnectedAt = connectedAt
		out.WebhookSecretConfigured = webhookConfigured
		out.LastDeliveryAt = lastDelivery
		out.SyncedAt = syncedAt
		if errorCode != "" {
			message := Message(errorCode)
			out.Error = &message
		}
	}
	// Projects hidden from this administrator are counted, never named.
	rows, err := db.Query(ctx, `SELECT r.id, r.full_name, r.url, r.default_branch, r.available,
		coalesce(jsonb_agg(jsonb_build_object(
			'project', jsonb_build_object('id', p.id, 'key', p.key, 'name', p.name),
			'baseBranch', pr.base_branch) ORDER BY lower(p.name), p.id)
			FILTER (WHERE p.visibility='workspace' OR mine.user_id IS NOT NULL), '[]'),
		count(p.id) FILTER (WHERE p.visibility<>'workspace' AND mine.user_id IS NULL),
		r.synced_at, r.error_code, r.version
		FROM github_repositories r
		LEFT JOIN github_project_repositories pr ON pr.workspace_id=r.workspace_id AND pr.repository_id=r.id
		LEFT JOIN projects p ON p.id=pr.project_id
		LEFT JOIN project_access mine ON mine.project_id=p.id AND mine.user_id=$2
		WHERE r.workspace_id=$1
		GROUP BY r.id
		ORDER BY lower(r.full_name), r.id`, workspaceID, actor.UserID)
	if err != nil {
		return api.GithubConnection{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item api.GithubRepository
		var code string
		if err := rows.Scan(&item.Id, &item.FullName, &item.Url, &item.DefaultBranch, &item.Available,
			&item.Links, &item.RestrictedProjects, &item.SyncedAt, &code, &item.Version); err != nil {
			return api.GithubConnection{}, err
		}
		if code != "" {
			message := Message(code)
			item.Error = &message
		}
		out.Repositories = append(out.Repositories, item)
	}
	return out, rows.Err()
}

func routeReadConnectionView(ctx context.Context, d routeDeps, actor access.Actor, workspaceID string) (api.GithubConnection, error) {
	var out api.GithubConnection
	err := pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = routeConnectionView(ctx, tx, d.origin, actor, workspaceID)
		return err
	})
	return out, err
}

func routeRefreshConnection(ctx context.Context, d routeDeps, workspaceID string) {
	if d.service == nil {
		return
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	_ = d.service.RefreshConnection(refreshCtx, workspaceID)
}

func routeUpdateReceipt(ctx context.Context, pool *pgxpool.Pool, actor access.Actor, key string, view any) {
	data, err := json.Marshal(view)
	if err != nil {
		return
	}
	_, _ = pool.Exec(ctx, `UPDATE idempotency_keys SET response=$4
		WHERE workspace_id=$1 AND user_id=$2 AND key=$3 AND status IS NOT NULL`,
		actor.WorkspaceID, actor.UserID, key, data)
}

func routeConnectionGet(d routeDeps) http.HandlerFunc {
	return auth.RequireBrowser(d.pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, d.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := tx.Check(ctx, "", "workspace.admin"); err != nil {
				return nil, err
			}
			return routeConnectionView(ctx, tx.DB(), d.origin, tx.Actor, tx.Actor.WorkspaceID)
		})
	})
}

func routeConnectionSave(d routeDeps) http.HandlerFunc {
	return auth.RequireBrowser(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.SaveGithubConnectionInput
		if !httpx.Decode(w, r, &in) {
			return
		}
		retry, keyErr := idempotency.New(r, &in)
		status, body, found, err := routeLookupWorkspaceReceipt(r.Context(), d.pool, retry, keyErr)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if found {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}
		view, err := routeSaveConnection(r, w, d, in, retry)
		if err != nil {
			var problem routeGitHubProblem
			if errors.As(err, &problem) {
				routeRespondGitHubError(w, problem.err)
				return
			}
			change.Respond(w, 0, nil, err)
			return
		}
		if view == nil {
			return
		}
		httpx.JSON(w, http.StatusOK, view)
	})
}

func routeValidateConnectionInput(in api.SaveGithubConnectionInput) (string, string, bool, error) {
	if in.AppId < 1 || in.ExpectedVersion < 1 {
		return "", "", false, change.Invalid("Provide the GitHub App ID and connection version.")
	}
	if in.PrivateKey != nil && utf8.RuneCountInString(*in.PrivateKey) > 10000 {
		return "", "", false, change.Invalid("The private key is too large.")
	}
	if in.WebhookSecret != nil {
		if utf8.RuneCountInString(*in.WebhookSecret) > 500 || strings.ContainsRune(*in.WebhookSecret, 0) {
			return "", "", false, change.Invalid("Enter a webhook secret of at most 500 characters.")
		}
	}
	provided := ""
	if in.PrivateKey != nil {
		provided = strings.TrimSpace(*in.PrivateKey)
	}
	secret := ""
	if in.WebhookSecret != nil {
		secret = *in.WebhookSecret
	}
	clear := in.ClearWebhookSecret != nil && *in.ClearWebhookSecret
	if clear && secret != "" {
		return "", "", false, change.Invalid("Cannot set and clear the webhook secret at the same time.")
	}
	return provided, secret, clear, nil
}

func routeSaveConnection(r *http.Request, w http.ResponseWriter, d routeDeps, in api.SaveGithubConnectionInput, retry idempotency.Request) (any, error) {
	ctx := r.Context()
	actor := auth.Actor(ctx)
	provided, secret, clearSecret, err := routeValidateConnectionInput(in)
	if err != nil {
		return nil, err
	}
	current, err := routeConnectionRow(ctx, d.pool, actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if current.version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
	}
	sameApp := current.appID != nil && *current.appID == in.AppId
	if !sameApp && provided == "" {
		return nil, change.Invalid("Enter the private key for this GitHub App.")
	}
	verifyKey := provided
	if verifyKey == "" {
		key, err := Open(actor.WorkspaceID, "private-key", current.privateKey)
		if err != nil {
			if errors.Is(err, ErrKeyUnavailable) {
				return nil, change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving GitHub credentials.")
			}
			return nil, err
		}
		verifyKey = key
	}
	nextPrivate := current.privateKey
	if provided != "" {
		sealed, err := Seal(actor.WorkspaceID, "private-key", provided)
		if err != nil {
			if errors.Is(err, ErrKeyUnavailable) {
				return nil, change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving GitHub credentials.")
			}
			return nil, err
		}
		nextPrivate = sealed
	}
	nextWebhook := current.webhookSecret
	if secret != "" {
		sealed, err := Seal(actor.WorkspaceID, "webhook-secret", secret)
		if err != nil {
			if errors.Is(err, ErrKeyUnavailable) {
				return nil, change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving GitHub credentials.")
			}
			return nil, err
		}
		nextWebhook = sealed
	} else if clearSecret || !sameApp {
		// A secret belongs to one App and must not verify another App's deliveries.
		nextWebhook = nil
	}
	client, err := NewClient(in.AppId, []byte(verifyKey), d.service.Options)
	if err != nil {
		if errors.Is(err, ErrBadKey) {
			return nil, change.Invalid("Enter a valid GitHub App private key.")
		}
		return nil, err
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
	checkCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	app, err := client.App(checkCtx)
	cancel()
	if err != nil {
		return nil, routeGitHubProblem{err: err}
	}
	if app.ID != in.AppId {
		return nil, change.Invalid("The private key does not belong to this GitHub App.")
	}
	appName := routeClip(app.Name, 200)
	appURL := routeClip(app.URL, 500)

	var status int
	var body []byte
	var receiptKey string
	applied := false
	err = pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := routeLockWorkspace(ctx, tx, actor); err != nil {
			return err
		}
		row, err := retry.Claim(ctx, store.New(tx), actor)
		if err != nil {
			return err
		}
		if row.Status.Valid {
			status = int(row.Status.Int32)
			body = append([]byte(nil), row.Response...)
			return nil
		}
		receiptKey = row.Key
		// The sync worker locks the connection before its repositories. Use the same order.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM github_connections WHERE workspace_id=$1 FOR UPDATE`, actor.WorkspaceID); err != nil {
			return err
		}
		cur, err := routeConnectionRow(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if cur.version != in.ExpectedVersion {
			return change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
		}
		appChanged := cur.appID != nil && *cur.appID != in.AppId
		if appChanged {
			if _, err := tx.Exec(ctx, `DELETE FROM github_repositories WHERE workspace_id=$1`, actor.WorkspaceID); err != nil {
				return err
			}
		}
		var nextSynced, nextDelivery any
		if !appChanged && cur.exists {
			if cur.syncedAt != nil {
				nextSynced = *cur.syncedAt
			}
			if cur.lastDelivery != nil {
				nextDelivery = *cur.lastDelivery
			}
		}
		var oldApp any
		if cur.appID != nil {
			oldApp = *cur.appID
		}
		tag, err := tx.Exec(ctx, `INSERT INTO github_connections(
			workspace_id, app_id, app_name, app_url, private_key_ciphertext, webhook_secret_ciphertext,
			connected_by, connected_at, synced_at, sync_due_at, requested_at, leased_until, attempts, error_code,
			last_delivery_at, version, updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,statement_timestamp(),$8,statement_timestamp(),statement_timestamp(),NULL,0,'',$9,2,statement_timestamp())
			ON CONFLICT (workspace_id) DO UPDATE SET
				app_id=EXCLUDED.app_id, app_name=EXCLUDED.app_name, app_url=EXCLUDED.app_url,
				private_key_ciphertext=EXCLUDED.private_key_ciphertext,
				webhook_secret_ciphertext=EXCLUDED.webhook_secret_ciphertext,
				connected_by=EXCLUDED.connected_by, connected_at=EXCLUDED.connected_at,
				synced_at=EXCLUDED.synced_at, sync_due_at=statement_timestamp(), requested_at=statement_timestamp(),
				leased_until=NULL, attempts=0, failures=0, error_code='', last_delivery_at=EXCLUDED.last_delivery_at,
				version=github_connections.version+1, updated_at=statement_timestamp()
			WHERE github_connections.version=$10`,
			actor.WorkspaceID, in.AppId, appName, appURL, nextPrivate, nextWebhook,
			actor.UserID, nextSynced, nextDelivery, in.ExpectedVersion)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return change.Conflict("app_id_taken", "This GitHub App is already connected to another workspace.")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
		}
		// Repositories that failed with the old credentials try again now.
		if _, err := tx.Exec(ctx, `UPDATE github_repositories SET sync_due_at=statement_timestamp(), failures=0
			WHERE workspace_id=$1 AND error_code<>''`, actor.WorkspaceID); err != nil {
			return err
		}
		detail := fmt.Sprintf("Updated GitHub App %q (#%d)", appName, in.AppId)
		if cur.appID == nil {
			detail = fmt.Sprintf("Connected GitHub App %q (#%d)", appName, in.AppId)
		} else if appChanged {
			detail = fmt.Sprintf("Changed GitHub App to %q (#%d)", appName, in.AppId)
		}
		before := map[string]any{"connected": cur.appID != nil, "appId": oldApp, "webhookSecretConfigured": len(cur.webhookSecret) > 0}
		after := map[string]any{"connected": true, "appId": in.AppId, "appName": appName, "webhookSecretConfigured": len(nextWebhook) > 0}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
			VALUES($1,NULL,$2,$3,'workspace','github.connection.saved','GitHub connection',$4,$5,$6)`,
			actor.WorkspaceID, actor.UserID, change.Source(ctx, "api"), detail, before, after); err != nil {
			return err
		}
		view, err := routeConnectionView(ctx, tx, d.origin, actor, actor.WorkspaceID)
		if err != nil {
			return err
		}
		status = http.StatusOK
		body, err = idempotency.Save(ctx, store.New(tx), row, "", status, view)
		if err != nil {
			return err
		}
		applied = true
		return nil
	})
	if err != nil {
		var problem routeGitHubProblem
		if errors.As(err, &problem) {
			routeRespondGitHubError(w, problem.err)
			return nil, nil
		}
		return nil, err
	}
	if !applied {
		change.Respond(w, status, json.RawMessage(body), nil)
		return nil, nil
	}
	routeRefreshConnection(ctx, d, actor.WorkspaceID)
	fresh, err := routeReadConnectionView(ctx, d, actor, actor.WorkspaceID)
	if err != nil {
		change.Respond(w, status, json.RawMessage(body), nil)
		return nil, nil
	}
	routeUpdateReceipt(ctx, d.pool, actor, receiptKey, fresh)
	return fresh, nil
}

func routeConnectionDelete(d routeDeps) http.HandlerFunc {
	return auth.RequireBrowser(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.GithubVersionInput
		change.Write(w, r, d.pool, change.Mutation{
			Input: &in, Permission: "workspace.admin", Status: http.StatusOK,
			ExclusiveWorkspace: true, ActorScoped: true,
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return routeDisconnectConnection(ctx, tx, d, in)
			},
		})
	})
}

func routeDisconnectConnection(ctx context.Context, tx *change.Tx, d routeDeps, in api.GithubVersionInput) (any, error) {
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the connection version.")
	}
	// The sync worker locks the connection before its repositories. Use the same order.
	if _, err := tx.DB().Exec(ctx, `SELECT 1 FROM github_connections WHERE workspace_id=$1 FOR UPDATE`, tx.Actor.WorkspaceID); err != nil {
		return nil, err
	}
	cur, err := routeConnectionRow(ctx, tx.DB(), tx.Actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if !cur.exists {
		if in.ExpectedVersion != 1 {
			return nil, change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
		}
		return routeConnectionView(ctx, tx.DB(), d.origin, tx.Actor, tx.Actor.WorkspaceID)
	}
	if cur.version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM github_repositories WHERE workspace_id=$1`, tx.Actor.WorkspaceID); err != nil {
		return nil, err
	}
	tag, err := tx.DB().Exec(ctx, `UPDATE github_connections SET
		app_id=NULL, app_name='', app_url='', private_key_ciphertext=NULL, webhook_secret_ciphertext=NULL,
		connected_by=NULL, connected_at=NULL, synced_at=NULL, sync_due_at=statement_timestamp(),
		requested_at=NULL, leased_until=NULL, attempts=0, failures=0, error_code='', last_delivery_at=NULL,
		version=version+1, updated_at=statement_timestamp()
		WHERE workspace_id=$1 AND version=$2`, tx.Actor.WorkspaceID, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
	}
	var oldApp any
	if cur.appID != nil {
		oldApp = *cur.appID
	}
	detail := "Disconnected GitHub"
	if cur.appID != nil {
		detail = fmt.Sprintf("Disconnected GitHub App %q (#%d)", cur.appName, *cur.appID)
	}
	before := map[string]any{"connected": cur.appID != nil, "appId": oldApp, "webhookSecretConfigured": len(cur.webhookSecret) > 0}
	after := map[string]any{"connected": false}
	if _, err := tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
		VALUES($1,NULL,$2,$3,'workspace','github.disconnected','GitHub connection',$4,$5,$6)`,
		tx.Actor.WorkspaceID, tx.Actor.UserID, change.Source(ctx, "api"), detail, before, after); err != nil {
		return nil, err
	}
	return routeConnectionView(ctx, tx.DB(), d.origin, tx.Actor, tx.Actor.WorkspaceID)
}

func routeConnectionSync(d routeDeps) http.HandlerFunc {
	return auth.RequireBrowser(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.GithubVersionInput
		if !httpx.Decode(w, r, &in) {
			return
		}
		retry, keyErr := idempotency.New(r, &in)
		status, body, found, err := routeLookupWorkspaceReceipt(r.Context(), d.pool, retry, keyErr)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if found {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}
		if in.ExpectedVersion < 1 {
			change.Respond(w, 0, nil, change.Invalid("Provide the connection version."))
			return
		}
		ctx := r.Context()
		actor := auth.Actor(ctx)
		cur, err := routeConnectionRow(ctx, d.pool, actor.WorkspaceID)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if cur.version != in.ExpectedVersion {
			change.Respond(w, 0, nil, change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again."))
			return
		}
		if cur.appID == nil {
			change.Respond(w, 0, nil, change.Conflict("not_connected", "Connect GitHub first."))
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		var receiptKey string
		applied := false
		err = pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			if err := routeLockWorkspace(ctx, tx, actor); err != nil {
				return err
			}
			row, err := retry.Claim(ctx, store.New(tx), actor)
			if err != nil {
				return err
			}
			if row.Status.Valid {
				status = int(row.Status.Int32)
				body = append([]byte(nil), row.Response...)
				return nil
			}
			receiptKey = row.Key
			cur, err := routeConnectionRow(ctx, tx, actor.WorkspaceID)
			if err != nil {
				return err
			}
			if cur.version != in.ExpectedVersion {
				return change.Conflict("version_conflict", "The GitHub connection has changed. Refresh and try again.")
			}
			if cur.appID == nil {
				return change.Conflict("not_connected", "Connect GitHub first.")
			}
			if _, err := tx.Exec(ctx, `UPDATE github_connections SET requested_at=statement_timestamp(),
				sync_due_at=statement_timestamp(), updated_at=statement_timestamp() WHERE workspace_id=$1`,
				actor.WorkspaceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE github_repositories r SET requested_at=statement_timestamp(),
				sync_due_at=statement_timestamp() WHERE r.workspace_id=$1 AND `+linkedRepo,
				actor.WorkspaceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
				VALUES($1,NULL,$2,$3,'workspace','github.connection.synced','GitHub connection','Requested GitHub sync',$4,$5)`,
				actor.WorkspaceID, actor.UserID, change.Source(ctx, "api"),
				map[string]any{"appId": *cur.appID}, map[string]any{"requested": true}); err != nil {
				return err
			}
			view, err := routeConnectionView(ctx, tx, d.origin, actor, actor.WorkspaceID)
			if err != nil {
				return err
			}
			status = http.StatusOK
			body, err = idempotency.Save(ctx, store.New(tx), row, "", status, view)
			if err != nil {
				return err
			}
			applied = true
			return nil
		})
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if !applied {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}
		routeRefreshConnection(ctx, d, actor.WorkspaceID)
		fresh, err := routeReadConnectionView(ctx, d, actor, actor.WorkspaceID)
		if err != nil {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}
		routeUpdateReceipt(ctx, d.pool, actor, receiptKey, fresh)
		httpx.JSON(w, status, fresh)
	})
}

func routeClip(value string, max int) string {
	if utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return string(runes[:max])
}

type routeGitHubProblem struct{ err error }

func (p routeGitHubProblem) Error() string { return "github request failed" }

func routeRespondGitHubError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrKeyUnavailable) {
		httpx.Error(w, http.StatusConflict, "encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving GitHub credentials.")
		return
	}
	if errors.Is(err, ErrNotConnected) {
		httpx.Error(w, http.StatusConflict, "not_connected", "Connect GitHub first.")
		return
	}
	var ghErr *Error
	if errors.As(err, &ghErr) {
		if ghErr.Code == "auth" || ghErr.Code == "not_found" {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", Message(ghErr.Code))
			return
		}
		httpx.Error(w, http.StatusBadGateway, "github_error", Message(ghErr.Code))
		return
	}
	httpx.Error(w, http.StatusBadGateway, "github_error", Message("unavailable"))
}

func routeGitHubExists(err error) bool {
	if errors.Is(err, ErrExists) {
		return true
	}
	var ghErr *Error
	return errors.As(err, &ghErr) && ghErr.Code == "exists"
}
