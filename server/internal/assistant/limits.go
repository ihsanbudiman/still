package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/llm"
)

// Settings is the workspace's AI configuration row, with defaults when absent.
type Settings struct {
	Enabled              bool
	Model                string
	Provider             string
	BaseURL              string
	APIKeyCiphertext     []byte
	Models               []string
	CheckedFingerprint   string // Latest passed check, of any model.
	EnabledFingerprint   string // Check that the live model was enabled with.
	CheckedAt            *time.Time
	DailyMessagesPerUser int
	MonthlyTokens        int64
	TokenMaxDays         int
	Version              int64
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

var (
	errLimitDaily    = errors.New("assistant daily message limit reached")
	errLimitMonthly  = errors.New("assistant monthly token limit reached")
	errNotConfigured = errors.New("assistant is not configured")
	errDisabled      = errors.New("assistant is disabled")
)

func settingsDefaults() Settings {
	return Settings{
		DailyMessagesPerUser: 100,
		MonthlyTokens:        5_000_000,
		TokenMaxDays:         90,
		Version:              1,
	}
}

func loadSettings(ctx context.Context, db querier, workspaceID string) (Settings, error) {
	out := settingsDefaults()
	var fingerprint, enabled *string
	err := db.QueryRow(ctx, `SELECT enabled,model,provider,base_url,api_key_ciphertext,models,
		checked_fingerprint,enabled_fingerprint,checked_at,
		daily_messages_per_user,monthly_tokens,token_max_days,version
		FROM ai_settings WHERE workspace_id=$1`, workspaceID).
		Scan(&out.Enabled, &out.Model, &out.Provider, &out.BaseURL, &out.APIKeyCiphertext, &out.Models,
			&fingerprint, &enabled, &out.CheckedAt,
			&out.DailyMessagesPerUser, &out.MonthlyTokens, &out.TokenMaxDays, &out.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return settingsDefaults(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	if fingerprint != nil {
		out.CheckedFingerprint = *fingerprint
	}
	if enabled != nil {
		out.EnabledFingerprint = *enabled
	}
	if out.Models == nil {
		out.Models = []string{}
	}
	return out, nil
}

// settingsEffectiveBaseURL mirrors llm.New's default and trailing-slash
// handling, then normalises the URL so equivalent configs fingerprint alike.
func settingsEffectiveBaseURL(provider, baseURL string) string {
	provider = strings.TrimSpace(provider)
	base := strings.TrimSpace(baseURL)
	if base == "" {
		switch provider {
		case "anthropic":
			base = "https://api.anthropic.com"
		case "openai":
			base = "https://api.openai.com/v1"
		}
	}
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return base
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func settingsFingerprint(provider, baseURL, model string) string {
	provider = strings.TrimSpace(provider)
	base := settingsEffectiveBaseURL(provider, baseURL)
	model = strings.TrimSpace(model)
	var b strings.Builder
	b.WriteString("still-ai-check-v1\n")
	for _, field := range []string{provider, base, model} {
		fmt.Fprintf(&b, "%d:%s\n", len(field), field)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func settingsHost(cfg *llm.Config) string {
	if cfg == nil {
		return ""
	}
	base := settingsEffectiveBaseURL(cfg.Provider, cfg.BaseURL)
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Host
}

func settingsModelAllowed(cfg *llm.Config, model string) bool {
	if cfg == nil || model == "" {
		return false
	}
	for _, allowed := range cfg.Models {
		if allowed == model {
			return true
		}
	}
	return false
}

func (s Settings) checked(cfg *llm.Config, model string) bool {
	if cfg == nil || model == "" {
		return false
	}
	current := settingsFingerprint(cfg.Provider, cfg.BaseURL, model)
	return s.CheckedFingerprint == current || s.EnabledFingerprint == current
}

// usable reports whether the assistant may run at all, limits aside.
func (s Settings) usable(cfg *llm.Config) bool {
	return s.Enabled && settingsModelAllowed(cfg, s.Model) && s.checked(cfg, s.Model)
}

func settingsLocation(timezone string) (*time.Location, error) {
	return time.LoadLocation(timezone)
}

func settingsDayBounds(now time.Time, loc *time.Location) (time.Time, time.Time) {
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

func settingsMonthBounds(now time.Time, loc *time.Location) (time.Time, time.Time) {
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 1, 0)
}

func settingsReason(reason api.AssistantStatusReason) *api.AssistantStatusReason {
	return &reason
}

func (d Deps) status(ctx context.Context, actor access.Actor) (api.AssistantStatus, error) {
	settings, err := loadSettings(ctx, d.Pool, actor.WorkspaceID)
	if err != nil {
		return api.AssistantStatus{}, err
	}
	var timezone string
	var now time.Time
	if err := d.Pool.QueryRow(ctx, `SELECT timezone, statement_timestamp() FROM workspaces WHERE id=$1`, actor.WorkspaceID).
		Scan(&timezone, &now); err != nil {
		return api.AssistantStatus{}, err
	}
	loc, err := settingsLocation(timezone)
	if err != nil {
		return api.AssistantStatus{}, err
	}
	dayStart, dayEnd := settingsDayBounds(now, loc)
	monthStart, monthEnd := settingsMonthBounds(now, loc)

	var daily int
	if err := d.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(messages),0) FROM ai_usage
		WHERE workspace_id=$1 AND user_id=$2 AND created_at >= $3 AND created_at < $4`,
		actor.WorkspaceID, actor.UserID, dayStart, dayEnd).Scan(&daily); err != nil {
		return api.AssistantStatus{}, err
	}
	var monthly int64
	if err := d.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(input_tokens+output_tokens),0) FROM ai_usage
		WHERE workspace_id=$1 AND created_at >= $2 AND created_at < $3`,
		actor.WorkspaceID, monthStart, monthEnd).Scan(&monthly); err != nil {
		return api.AssistantStatus{}, err
	}

	cfg, _, _ := d.effectiveConfig(settings)
	provider := ""
	if cfg != nil {
		provider = cfg.Provider
	}
	configured := cfg != nil && (settings.Provider == "" || len(settings.APIKeyCiphertext) == 0 || aiKeyAEAD() != nil)
	left := settings.DailyMessagesPerUser - daily
	if left < 0 {
		left = 0
	}
	out := api.AssistantStatus{
		Enabled:           settings.Enabled,
		Configured:        configured,
		Provider:          provider,
		Model:             settings.Model,
		MessagesLeftToday: left,
	}
	switch {
	case !configured:
		out.Reason = settingsReason(api.NotConfigured)
	case !settings.usable(cfg):
		out.Reason = settingsReason(api.Disabled)
	case monthly >= settings.MonthlyTokens:
		out.Reason = settingsReason(api.MonthlyLimit)
	case daily >= settings.DailyMessagesPerUser:
		out.Reason = settingsReason(api.DailyLimit)
	}
	return out, nil
}

// reserve checks and counts one user message atomically against the daily and
// monthly limits. A per-user advisory transaction lock serialises concurrent
// reserves and is released before the model call. The monthly limit counts
// input and output tokens of the whole workspace: a request may begin while
// below the limit and may exceed it while it runs.
func (d Deps) reserve(ctx context.Context, actor access.Actor) error {
	return pgx.BeginTxFunc(ctx, d.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			actor.WorkspaceID+":"+actor.UserID); err != nil {
			return err
		}
		settings, err := loadSettings(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		cfg, _, _ := d.effectiveConfig(settings)
		if cfg == nil || (settings.Provider != "" && len(settings.APIKeyCiphertext) > 0 && aiKeyAEAD() == nil) {
			return errNotConfigured
		}
		if !settings.usable(cfg) {
			return errDisabled
		}
		var timezone string
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT timezone, statement_timestamp() FROM workspaces WHERE id=$1`, actor.WorkspaceID).
			Scan(&timezone, &now); err != nil {
			return err
		}
		loc, err := settingsLocation(timezone)
		if err != nil {
			return err
		}
		dayStart, dayEnd := settingsDayBounds(now, loc)
		monthStart, monthEnd := settingsMonthBounds(now, loc)

		var monthly int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(input_tokens+output_tokens),0) FROM ai_usage
			WHERE workspace_id=$1 AND created_at >= $2 AND created_at < $3`,
			actor.WorkspaceID, monthStart, monthEnd).Scan(&monthly); err != nil {
			return err
		}
		if monthly >= settings.MonthlyTokens {
			return errLimitMonthly
		}
		var daily int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(messages),0) FROM ai_usage
			WHERE workspace_id=$1 AND user_id=$2 AND created_at >= $3 AND created_at < $4`,
			actor.WorkspaceID, actor.UserID, dayStart, dayEnd).Scan(&daily); err != nil {
			return err
		}
		if daily >= settings.DailyMessagesPerUser {
			return errLimitDaily
		}
		_, err = tx.Exec(ctx, `INSERT INTO ai_usage(workspace_id,user_id,messages) VALUES($1,$2,1)`,
			actor.WorkspaceID, actor.UserID)
		return err
	})
}

func (d Deps) recordUsage(ctx context.Context, actor access.Actor, provider, model string, u llm.Usage) error {
	input, output := u.Input, u.Output
	if input < 0 {
		input = 0
	}
	if output < 0 {
		output = 0
	}
	_, err := d.Pool.Exec(ctx, `INSERT INTO ai_usage(workspace_id,user_id,provider,model,input_tokens,output_tokens,messages)
		VALUES($1,$2,$3,$4,$5,$6,0)`,
		actor.WorkspaceID, actor.UserID, provider, model, input, output)
	return err
}
