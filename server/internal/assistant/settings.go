package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/idempotency"
	"still/internal/llm"
	"still/internal/store"
)

var settingsCheckBusy atomic.Bool

var errSettingsCheckRollback = errors.New("rollback check lookup")

func registerSettings(mux *http.ServeMux, d Deps) {
	mux.HandleFunc("GET /api/v1/admin/ai", settingsGet(d))
	mux.HandleFunc("PATCH /api/v1/admin/ai", settingsPatch(d))
	mux.HandleFunc("POST /api/v1/admin/ai/check", settingsCheck(d))
	mux.HandleFunc("GET /api/v1/admin/ai/usage", settingsUsageGet(d))
}

func settingsGet(d Deps) http.HandlerFunc {
	return auth.RequireBrowser(d.Pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, d.Pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := tx.Check(ctx, "", "workspace.admin"); err != nil {
				return nil, err
			}
			return settingsView(ctx, tx.DB(), d, tx.Actor.WorkspaceID)
		})
	})
}

func settingsPatch(d Deps) http.HandlerFunc {
	return auth.RequireBrowser(d.Pool, func(w http.ResponseWriter, r *http.Request) {
		var input api.UpdateAiSettingsInput
		change.Write(w, r, d.Pool, change.Mutation{
			Input: &input, Permission: "workspace.admin", Status: http.StatusOK,
			ExclusiveWorkspace: true, ActorScoped: true,
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return settingsUpdate(ctx, tx, d, input)
			},
		})
	})
}

func settingsUsageGet(d Deps) http.HandlerFunc {
	return auth.RequireBrowser(d.Pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, d.Pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := tx.Check(ctx, "", "workspace.admin"); err != nil {
				return nil, err
			}
			return settingsUsage(ctx, tx, d)
		})
	})
}

func settingsCheck(d Deps) http.HandlerFunc {
	return auth.RequireBrowser(d.Pool, func(w http.ResponseWriter, r *http.Request) {
		var input api.CheckAiModelInput
		if !httpx.Decode(w, r, &input) {
			return
		}
		retry, keyErr := idempotency.New(r, input)
		status, body, found, settings, err := settingsCheckLookup(r.Context(), d.Pool, retry, keyErr)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if found {
			change.Respond(w, status, json.RawMessage(body), nil)
			return
		}

		model := strings.TrimSpace(input.Model)
		if model == "" || len(model) > 200 {
			change.Respond(w, 0, nil, change.Invalid("Choose a model."))
			return
		}
		cfg, provider, err := d.resolveProvider(auth.Actor(r.Context()).WorkspaceID, settings)
		if err != nil {
			if errors.Is(err, errEncryptionKeyUnavailable) {
				change.Respond(w, 0, nil, change.Conflict("not_configured", "Configure the AI provider before checking a model."))
				return
			}
			change.Respond(w, 0, nil, err)
			return
		}
		if cfg == nil || provider == nil {
			change.Respond(w, 0, nil, change.Conflict("not_configured", "Configure the AI provider before checking a model."))
			return
		}
		if !settingsModelAllowed(cfg, model) {
			change.Respond(w, 0, nil, change.Invalid("Choose an allowed model."))
			return
		}
		if !settingsCheckBusy.CompareAndSwap(false, true) {
			change.Respond(w, 0, nil, change.Conflict("busy", "A model check is already running. Try again shortly."))
			return
		}
		defer settingsCheckBusy.Store(false)

		// The provider check can take up to 60 seconds; extend this response's
		// write deadline rather than raising the server's global timeout.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		checkCtx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		err = llm.Check(checkCtx, provider, model)
		cancel()
		if err != nil {
			message := "The AI provider check failed."
			if providerErr, ok := llm.AsError(err); ok {
				message = providerErr.Message
			} else if errors.Is(err, context.DeadlineExceeded) {
				message = "The AI provider did not answer in time."
			}
			httpx.Error(w, http.StatusBadGateway, "check_failed", message)
			return
		}
		fingerprint := settingsFingerprint(cfg.Provider, cfg.BaseURL, model)
		status, body, err = settingsCheckCommit(r.Context(), d, retry, cfg.Provider, model, fingerprint)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		change.Respond(w, status, json.RawMessage(body), nil)
	})
}

func settingsView(ctx context.Context, db querier, d Deps, workspaceID string) (api.AiSettings, error) {
	settings, err := loadSettings(ctx, db, workspaceID)
	if err != nil {
		return api.AiSettings{}, err
	}
	cfg, source, keyConfigured := d.effectiveConfig(settings)
	configured := cfg != nil && (settings.Provider == "" || len(settings.APIKeyCiphertext) == 0 || aiKeyAEAD() != nil)
	out := api.AiSettings{
		Enabled:              settings.Enabled,
		Model:                settings.Model,
		DailyMessagesPerUser: settings.DailyMessagesPerUser,
		MonthlyTokens:        settings.MonthlyTokens,
		TokenMaxDays:         settings.TokenMaxDays,
		Version:              settings.Version,
		Configured:           configured,
		ConfigSource:         source,
		KeyConfigured:        keyConfigured,
		Models:               []string{},
		Checked:              configured && settings.checked(cfg, settings.Model),
	}
	if cfg != nil {
		provider := cfg.Provider
		baseURL := cfg.BaseURL
		host := settingsHost(cfg)
		out.Provider = &provider
		out.BaseUrl = &baseURL
		out.Host = &host
		if len(cfg.Models) > 0 {
			out.Models = append([]string(nil), cfg.Models...)
		}
	}
	// The time belongs to the latest check, which may be of another model.
	if out.Checked && settings.CheckedFingerprint == settingsFingerprint(cfg.Provider, cfg.BaseURL, settings.Model) {
		out.CheckedAt = settings.CheckedAt
	}
	return out, nil
}

func settingsUpdate(ctx context.Context, tx *change.Tx, d Deps, in api.UpdateAiSettingsInput) (any, error) {
	in.Model = strings.TrimSpace(in.Model)
	if len(in.Model) > 200 || hasControlChar(in.Model) {
		return nil, change.Invalid("Choose an allowed model.")
	}
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the settings version.")
	}
	if in.DailyMessagesPerUser < 1 {
		return nil, change.Invalid("Daily messages per user must be at least 1.")
	}
	if in.MonthlyTokens < 1 {
		return nil, change.Invalid("Monthly tokens must be at least 1.")
	}
	if in.TokenMaxDays < 1 || in.TokenMaxDays > 365 {
		return nil, change.Invalid("Token lifetime must be between 1 and 365 days.")
	}
	before, err := loadSettings(ctx, tx.DB(), tx.Actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if before.Version != in.ExpectedVersion {
		return nil, settingsStale()
	}

	nextProvider := before.Provider
	nextBaseURL := before.BaseURL
	nextModels := slices.Clone(before.Models)
	if nextModels == nil {
		nextModels = []string{}
	}
	nextKey := before.APIKeyCiphertext
	keyAction := ""
	if in.ProviderConfig != nil {
		pc := in.ProviderConfig
		provider := strings.TrimSpace(pc.Provider)
		baseURL := strings.TrimSpace(pc.BaseUrl)
		rawKey := ""
		if pc.ApiKey != nil {
			rawKey = strings.TrimSpace(*pc.ApiKey)
		}
		clearKey := pc.ClearApiKey != nil && *pc.ClearApiKey
		if provider == "" {
			if baseURL != "" || len(pc.Models) > 0 || rawKey != "" {
				return nil, change.Invalid("Clear base URL, models and API key when removing the provider.")
			}
			if len(before.APIKeyCiphertext) > 0 {
				keyAction = "removed"
			}
			nextProvider = ""
			nextBaseURL = ""
			nextModels = []string{}
			nextKey = nil
		} else {
			if provider != "anthropic" && provider != "openai" {
				return nil, change.Invalid("Choose Anthropic or OpenAI.")
			}
			if len(baseURL) > 500 {
				return nil, change.Invalid("Base URL must be at most 500 characters.")
			}
			if baseURL != "" {
				if err := llm.ValidateBaseURL(baseURL); err != nil {
					return nil, change.Invalid("Base URL " + err.Error() + ".")
				}
			}
			if len(pc.Models) == 0 || len(pc.Models) > 50 {
				return nil, change.Invalid("Enter between 1 and 50 allowed models.")
			}
			seen := make(map[string]bool, len(pc.Models))
			cleanModels := make([]string, 0, len(pc.Models))
			for _, raw := range pc.Models {
				m := strings.TrimSpace(raw)
				if m == "" || len(m) > 200 || hasControlChar(m) {
					return nil, change.Invalid("Each allowed model must be 1–200 characters without control characters.")
				}
				if seen[m] {
					return nil, change.Invalid("Allowed models must not contain duplicates.")
				}
				seen[m] = true
				cleanModels = append(cleanModels, m)
			}
			if clearKey && rawKey != "" {
				return nil, change.Invalid("Cannot set and clear the API key at the same time.")
			}
			if len(rawKey) > 2048 || hasControlChar(rawKey) {
				return nil, change.Invalid("Enter a valid API key.")
			}
			if rawKey != "" {
				sealed, err := sealAPIKey(tx.Actor.WorkspaceID, rawKey)
				if err != nil {
					if errors.Is(err, errEncryptionKeyUnavailable) {
						return nil, change.Conflict("encryption_key_required", "Configure STILL_TOTP_KEY on the server before saving an API key.")
					}
					return nil, err
				}
				nextKey = sealed
				keyAction = "updated"
			} else if clearKey {
				if len(before.APIKeyCiphertext) > 0 {
					keyAction = "removed"
				}
				nextKey = nil
			}
			nextProvider = provider
			nextBaseURL = baseURL
			nextModels = cleanModels
		}
	}

	effectiveCfg, _, _ := effectiveConfigFromValues(nextProvider, nextBaseURL, nextModels, len(nextKey) > 0, d.Config, d.Provider)
	effectiveConfigured := effectiveCfg != nil && (nextProvider == "" || len(nextKey) == 0 || aiKeyAEAD() != nil)

	if in.Enabled && !effectiveConfigured {
		return nil, change.Conflict("check_required", "Check this model before enabling the assistant.")
	}
	if in.Model != "" && !settingsModelAllowed(effectiveCfg, in.Model) && !(!in.Enabled && in.Model == before.Model) {
		return nil, change.Invalid("Choose an allowed model.")
	}
	if in.Enabled {
		if in.Model == "" || !before.checked(effectiveCfg, in.Model) {
			return nil, change.Conflict("check_required", "Check this model before enabling the assistant.")
		}
	}
	var enabledWith *string
	if in.Enabled {
		fingerprint := settingsFingerprint(effectiveCfg.Provider, effectiveCfg.BaseURL, in.Model)
		enabledWith = &fingerprint
	}
	var keyArg any
	if len(nextKey) > 0 {
		keyArg = nextKey
	}
	tag, err := tx.DB().Exec(ctx, `INSERT INTO ai_settings(workspace_id,enabled,model,
		provider,base_url,api_key_ciphertext,models,
		daily_messages_per_user,monthly_tokens,token_max_days,enabled_fingerprint,version,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$12,2,statement_timestamp())
		ON CONFLICT (workspace_id) DO UPDATE SET
			enabled=EXCLUDED.enabled, model=EXCLUDED.model,
			provider=EXCLUDED.provider, base_url=EXCLUDED.base_url,
			api_key_ciphertext=EXCLUDED.api_key_ciphertext, models=EXCLUDED.models,
			daily_messages_per_user=EXCLUDED.daily_messages_per_user,
			monthly_tokens=EXCLUDED.monthly_tokens,
			token_max_days=EXCLUDED.token_max_days,
			enabled_fingerprint=EXCLUDED.enabled_fingerprint,
			version=ai_settings.version+1, updated_at=statement_timestamp()
		WHERE ai_settings.version=$11`,
		tx.Actor.WorkspaceID, in.Enabled, in.Model,
		nextProvider, nextBaseURL, keyArg, nextModels,
		in.DailyMessagesPerUser, in.MonthlyTokens, in.TokenMaxDays,
		in.ExpectedVersion, enabledWith)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, settingsStale()
	}
	after, err := loadSettings(ctx, tx.DB(), tx.Actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if before.Provider != after.Provider {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.provider", "provider",
			fmt.Sprintf("Provider: %q → %q", before.Provider, after.Provider), before.Provider, after.Provider); err != nil {
			return nil, err
		}
	}
	if before.BaseURL != after.BaseURL {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.base_url", "baseUrl",
			fmt.Sprintf("Base URL: %q → %q", before.BaseURL, after.BaseURL), before.BaseURL, after.BaseURL); err != nil {
			return nil, err
		}
	}
	if !slices.Equal(before.Models, after.Models) {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.models", "models",
			fmt.Sprintf("Allowed models: %q → %q", strings.Join(before.Models, ", "), strings.Join(after.Models, ", ")),
			strings.Join(before.Models, ","), strings.Join(after.Models, ",")); err != nil {
			return nil, err
		}
	}
	if keyAction != "" {
		detail := "API key updated"
		if keyAction == "removed" {
			detail = "API key removed"
		}
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.api_key", "keyConfigured",
			detail, len(before.APIKeyCiphertext) > 0, len(after.APIKeyCiphertext) > 0); err != nil {
			return nil, err
		}
	}
	if before.Enabled != after.Enabled {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.enabled", "enabled",
			fmt.Sprintf("Enabled: %t → %t", before.Enabled, after.Enabled), before.Enabled, after.Enabled); err != nil {
			return nil, err
		}
	}
	if before.Model != after.Model {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.model", "model",
			fmt.Sprintf("Model: %q → %q", before.Model, after.Model), before.Model, after.Model); err != nil {
			return nil, err
		}
	}
	if before.DailyMessagesPerUser != after.DailyMessagesPerUser {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.daily_messages_per_user", "dailyMessagesPerUser",
			fmt.Sprintf("Daily messages per user: %d → %d", before.DailyMessagesPerUser, after.DailyMessagesPerUser),
			before.DailyMessagesPerUser, after.DailyMessagesPerUser); err != nil {
			return nil, err
		}
	}
	if before.MonthlyTokens != after.MonthlyTokens {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.monthly_tokens", "monthlyTokens",
			fmt.Sprintf("Monthly tokens: %d → %d", before.MonthlyTokens, after.MonthlyTokens),
			before.MonthlyTokens, after.MonthlyTokens); err != nil {
			return nil, err
		}
	}
	if before.TokenMaxDays != after.TokenMaxDays {
		if err := settingsAudit(ctx, tx.DB(), tx.Actor, "assistant.token_max_days", "tokenMaxDays",
			fmt.Sprintf("Token max days: %d → %d", before.TokenMaxDays, after.TokenMaxDays),
			before.TokenMaxDays, after.TokenMaxDays); err != nil {
			return nil, err
		}
	}
	return settingsView(ctx, tx.DB(), d, tx.Actor.WorkspaceID)
}

func settingsUsage(ctx context.Context, tx *change.Tx, d Deps) (any, error) {
	var timezone string
	var now time.Time
	if err := tx.DB().QueryRow(ctx, `SELECT timezone, statement_timestamp() FROM workspaces WHERE id=$1`, tx.Actor.WorkspaceID).
		Scan(&timezone, &now); err != nil {
		return nil, err
	}
	loc, err := settingsLocation(timezone)
	if err != nil {
		return nil, err
	}
	start, end := settingsMonthBounds(now, loc)
	settings, err := loadSettings(ctx, tx.DB(), tx.Actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	out := api.AiUsage{
		Month:         now.In(loc).Format("2006-01"),
		MonthlyTokens: settings.MonthlyTokens,
		People:        []api.AiUsagePerson{},
	}
	if err := tx.DB().QueryRow(ctx, `SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0)
		FROM ai_usage WHERE workspace_id=$1 AND created_at >= $2 AND created_at < $3`,
		tx.Actor.WorkspaceID, start, end).Scan(&out.InputTokens, &out.OutputTokens); err != nil {
		return nil, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT u.id, u.name,
		COALESCE(SUM(x.messages),0)::int, COALESCE(SUM(x.input_tokens),0), COALESCE(SUM(x.output_tokens),0)
		FROM memberships m JOIN users u ON u.id=m.user_id AND u.kind='person'
		LEFT JOIN ai_usage x ON x.workspace_id=m.workspace_id AND x.user_id=m.user_id
			AND x.created_at >= $2 AND x.created_at < $3
		WHERE m.workspace_id=$1
		GROUP BY u.id, u.name
		ORDER BY (COALESCE(SUM(x.input_tokens),0)+COALESCE(SUM(x.output_tokens),0)) DESC, u.name, u.id`,
		tx.Actor.WorkspaceID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var person api.AiUsagePerson
		if err := rows.Scan(&person.User.Id, &person.User.Name, &person.Messages,
			&person.InputTokens, &person.OutputTokens); err != nil {
			return nil, err
		}
		out.People = append(out.People, person)
	}
	return out, rows.Err()
}

func settingsStale() error {
	return change.Conflict("version_conflict", "The settings have changed. Refresh and try again.")
}

func settingsAuthorize(ctx context.Context, tx pgx.Tx) error {
	current, err := auth.Current(ctx, tx)
	if err != nil {
		return err
	}
	if !current {
		return change.Unauthorized
	}
	status, err := access.Check(ctx, tx, auth.Actor(ctx), "", "workspace.admin")
	if err != nil {
		return err
	}
	switch status {
	case 0:
		return nil
	case http.StatusForbidden:
		return change.Forbidden
	case http.StatusNotFound:
		return change.NotFound
	default:
		return errors.New("unexpected permission status")
	}
}

func settingsLockAndAuthorize(ctx context.Context, tx pgx.Tx) error {
	var id string
	if err := tx.QueryRow(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`,
		auth.Actor(ctx).WorkspaceID).Scan(&id); err != nil {
		return err
	}
	return settingsAuthorize(ctx, tx)
}

func settingsAudit(ctx context.Context, db pgx.Tx, actor access.Actor, action, setting, detail string, oldValue, newValue any) error {
	_, err := db.Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
		VALUES($1,NULL,$2,$3,'workspace',$4,'Assistant settings',$5,
			jsonb_build_object('setting',$6::text,'value',$7::text),
			jsonb_build_object('detail',$5::text,'setting',$6::text,'value',$8::text))`,
		actor.WorkspaceID, actor.UserID, change.Source(ctx, "api"), action, detail, setting,
		fmt.Sprint(oldValue), fmt.Sprint(newValue))
	return err
}

func settingsAuditCheck(ctx context.Context, db pgx.Tx, actor access.Actor, provider, model string) error {
	detail := fmt.Sprintf("Checked model: %s (%s)", model, provider)
	_, err := db.Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
		VALUES($1,NULL,$2,$3,'workspace','assistant.model_checked','Assistant settings',$4,
			jsonb_build_object('checked',false),
			jsonb_build_object('detail',$4::text,'model',$5::text,'provider',$6::text))`,
		actor.WorkspaceID, actor.UserID, change.Source(ctx, "api"), detail, model, provider)
	return err
}

func settingsCheckLookup(ctx context.Context, pool *pgxpool.Pool, retry idempotency.Request, keyErr error) (int, []byte, bool, Settings, error) {
	var status int
	var body []byte
	var found bool
	var settings Settings
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := settingsAuthorize(ctx, tx); err != nil {
			return err
		}
		if keyErr != nil {
			return keyErr
		}
		row, err := retry.Claim(ctx, store.New(tx), auth.Actor(ctx))
		if err != nil {
			return err
		}
		if row.Status.Valid {
			status = int(row.Status.Int32)
			body = append([]byte(nil), row.Response...)
			found = true
			return errSettingsCheckRollback
		}
		settings, err = loadSettings(ctx, tx, auth.Actor(ctx).WorkspaceID)
		if err != nil {
			return err
		}
		return errSettingsCheckRollback
	})
	if errors.Is(err, errSettingsCheckRollback) {
		err = nil
	}
	return status, body, found, settings, err
}

func settingsCheckCommit(ctx context.Context, d Deps, retry idempotency.Request, provider, model, fingerprint string) (int, []byte, error) {
	var status int
	var body []byte
	err := pgx.BeginTxFunc(ctx, d.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := settingsLockAndAuthorize(ctx, tx); err != nil {
			return err
		}
		q := store.New(tx)
		row, err := retry.Claim(ctx, q, auth.Actor(ctx))
		if err != nil {
			return err
		}
		if row.Status.Valid {
			status = int(row.Status.Int32)
			body = append([]byte(nil), row.Response...)
			return nil
		}
		// A check is not a settings form edit. Update only the check columns
		// and keep version unchanged (a missing row keeps the default version
		// 1), so an open settings form does not conflict after a check.
		if _, err := tx.Exec(ctx, `INSERT INTO ai_settings(workspace_id,checked_fingerprint,checked_at,version)
			VALUES($1,$2,statement_timestamp(),1)
			ON CONFLICT (workspace_id) DO UPDATE SET
				checked_fingerprint=EXCLUDED.checked_fingerprint,
				checked_at=EXCLUDED.checked_at`,
			auth.Actor(ctx).WorkspaceID, fingerprint); err != nil {
			return err
		}
		if err := settingsAuditCheck(ctx, tx, auth.Actor(ctx), provider, model); err != nil {
			return err
		}
		view, err := settingsView(ctx, tx, d, auth.Actor(ctx).WorkspaceID)
		if err != nil {
			return err
		}
		status = http.StatusOK
		body, err = idempotency.Save(ctx, q, row, "", status, view)
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	return status, body, nil
}
