package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/httpx"
)

const routeWebhookMaxBody = 25 << 20

var routeWebhookSlots = make(chan struct{}, 8)

func routeWebhookUnauthorized(w http.ResponseWriter) {
	httpx.Error(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature.")
}

func routeVerifySignature(header, secret string, body []byte) bool {
	if !strings.HasPrefix(header, "sha256=") {
		return false
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil || len(provided) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(provided, mac.Sum(nil))
}

func routeWebhook(d routeDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case routeWebhookSlots <- struct{}{}:
			defer func() { <-routeWebhookSlots }()
		default:
			httpx.Error(w, http.StatusServiceUnavailable, "busy", "Webhook service is busy. Try again shortly.")
			return
		}
		signatures := r.Header.Values("X-Hub-Signature-256")
		delivery := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery"))
		event := strings.TrimSpace(r.Header.Get("X-GitHub-Event"))
		targetType := strings.TrimSpace(r.Header.Get("X-GitHub-Hook-Installation-Target-Type"))
		targetID := strings.TrimSpace(r.Header.Get("X-GitHub-Hook-Installation-Target-ID"))
		if len(signatures) != 1 || signatures[0] == "" {
			routeWebhookUnauthorized(w)
			return
		}
		if targetType != "integration" || delivery == "" || len(delivery) > 100 || event == "" || targetID == "" {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Missing or invalid webhook headers.")
			return
		}
		appID, err := strconv.ParseInt(targetID, 10, 64)
		if err != nil || appID < 1 {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Missing or invalid webhook headers.")
			return
		}
		if r.ContentLength > routeWebhookMaxBody {
			httpx.Error(w, http.StatusRequestEntityTooLarge, "payload_too_large", "The webhook body is too large.")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, routeWebhookMaxBody))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				httpx.Error(w, http.StatusRequestEntityTooLarge, "payload_too_large", "The webhook body is too large.")
				return
			}
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Could not read the webhook body.")
			return
		}
		ctx := r.Context()
		var workspaceID string
		var secretCiphertext []byte
		err = d.pool.QueryRow(ctx, `SELECT workspace_id, webhook_secret_ciphertext
			FROM github_connections WHERE app_id=$1`, appID).Scan(&workspaceID, &secretCiphertext)
		if errors.Is(err, pgx.ErrNoRows) {
			routeWebhookUnauthorized(w)
			return
		}
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if len(secretCiphertext) == 0 {
			routeWebhookUnauthorized(w)
			return
		}
		secret, err := Open(workspaceID, "webhook-secret", secretCiphertext)
		if err != nil {
			routeWebhookUnauthorized(w)
			return
		}
		if !routeVerifySignature(signatures[0], secret, body) {
			routeWebhookUnauthorized(w)
			return
		}
		var payload struct {
			Repository *struct {
				ID int64 `json:"id"`
			} `json:"repository"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &payload); err != nil {
				httpx.Error(w, http.StatusBadRequest, "invalid_request", "Expected a valid GitHub webhook payload.")
				return
			}
		}
		err = pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `INSERT INTO github_deliveries(workspace_id, delivery_id)
				VALUES($1,$2) ON CONFLICT DO NOTHING`, workspaceID, delivery)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			if _, err := tx.Exec(ctx, `UPDATE github_connections SET last_delivery_at=statement_timestamp()
				WHERE workspace_id=$1`, workspaceID); err != nil {
				return err
			}
			if payload.Repository != nil && payload.Repository.ID > 0 {
				if _, err := tx.Exec(ctx, `UPDATE github_repositories r SET requested_at=statement_timestamp()
					WHERE r.workspace_id=$1 AND r.external_id=$2 AND `+linkedRepo,
					workspaceID, payload.Repository.ID); err != nil {
					return err
				}
			}
			switch event {
			case "installation", "installation_repositories", "repository":
				if _, err := tx.Exec(ctx, `UPDATE github_connections SET requested_at=statement_timestamp() WHERE workspace_id=$1`, workspaceID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
