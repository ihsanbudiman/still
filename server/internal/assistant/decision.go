package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/tools"
)

// chatActionOutcome is the stored result. Output is for the model's next turn,
// so it can use the key of what it just created; the card never shows it.
type chatActionOutcome struct {
	api.AssistantActionResult
	Output string `json:"output,omitempty"`
}

const chatMaxActionOutput = 8000

// chatActionStale is longer than any run, so an older one was interrupted.
const chatActionStale = 3 * time.Minute

type chatRunningMarker struct {
	RunningAt time.Time `json:"runningAt"`
}

func chatRunningSince(a chatStoredAction) time.Time {
	if len(a.Result) > 0 {
		var marker chatRunningMarker
		if json.Unmarshal(a.Result, &marker) == nil && !marker.RunningAt.IsZero() {
			return marker.RunningAt
		}
	}
	return a.CreatedAt
}

func chatToolVisibleToRole(name, role string) bool {
	_, ok := tools.Find(name)
	if !ok {
		return false
	}
	scopes := chatScopesFor(role)
	return slices.ContainsFunc(tools.Visible(role, scopes...), func(t tools.Tool) bool { return t.Name == name })
}

func chatIsConflict(err *tools.Error) bool {
	if err == nil {
		return false
	}
	if err.Status == http.StatusConflict {
		return true
	}
	code := strings.ToLower(err.Code)
	return strings.Contains(code, "conflict") || strings.HasPrefix(code, "stale") || code == "out_of_date" || code == "version_conflict"
}

func (s *chatServer) decisionEnabled(ctx context.Context, tx pgx.Tx, actor access.Actor) (int, string, string) {
	if s.loadSettingsFn == nil {
		return http.StatusConflict, "disabled", "The assistant is disabled."
	}
	settings, err := s.loadSettingsFn(ctx, tx, actor.WorkspaceID)
	if err != nil {
		return http.StatusInternalServerError, "internal_error", "Request failed."
	}
	cfg, _, _ := s.d.effectiveConfig(settings)
	if cfg == nil || (settings.Provider != "" && len(settings.APIKeyCiphertext) > 0 && aiKeyAEAD() == nil) {
		return http.StatusConflict, "not_configured", "The assistant is not configured."
	}
	if !settings.usable(cfg) {
		return http.StatusConflict, "disabled", "The assistant is disabled."
	}
	return 0, "", ""
}

func (s *chatServer) decideAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor := auth.Actor(ctx)
	principal, ok := auth.PrincipalFrom(ctx)
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Sign in to continue.")
		return
	}
	id := r.PathValue("id")
	if !chatUUID(id) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	var in api.AssistantDecisionInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Decision != api.Approve && in.Decision != api.Reject {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Choose approve or reject.")
		return
	}
	tx, err := s.d.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	defer tx.Rollback(ctx)

	var a chatStoredAction
	var argsRaw, previewRaw, resultRaw string
	var ownerID string
	err = tx.QueryRow(ctx, `SELECT a.id,a.conversation_id,a.message_id,a.call_id,a.tool,a.arguments::text,a.risk,a.preview::text,
		a.status,coalesce(a.result::text,''),a.created_at,a.decided_at,c.user_id
		FROM ai_actions a JOIN ai_conversations c ON c.id=a.conversation_id AND c.workspace_id=a.workspace_id
		WHERE a.id=$1 AND a.workspace_id=$2 AND c.user_id=$3
		FOR UPDATE OF a`, id, actor.WorkspaceID, actor.UserID).
		Scan(&a.ID, &a.ConversationID, &a.MessageID, &a.CallID, &a.Tool, &argsRaw, &a.Risk, &previewRaw,
			&a.Status, &resultRaw, &a.CreatedAt, &a.DecidedAt, &ownerID)
	if chatIsNoRows(err) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	a.Arguments = json.RawMessage(argsRaw)
	a.Preview = json.RawMessage(previewRaw)
	if resultRaw != "" && resultRaw != "null" {
		a.Result = json.RawMessage(resultRaw)
	}
	var currentRole string
	var active bool
	err = tx.QueryRow(ctx, `SELECT role,active FROM memberships WHERE workspace_id=$1 AND user_id=$2`,
		actor.WorkspaceID, actor.UserID).Scan(&currentRole, &active)
	if chatIsNoRows(err) || (err == nil && !active) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}

	switch a.Status {
	case "rejected":
		if in.Decision == api.Reject {
			httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
			return
		}
		httpx.Error(w, http.StatusConflict, "already_decided", "This action was already decided.")
		return
	case "done", "partial", "failed":
		if in.Decision == api.Approve {
			httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
			return
		}
		httpx.Error(w, http.StatusConflict, "already_decided", "This action was already decided.")
		return
	case "running":
		stale := time.Now().UTC().Sub(chatRunningSince(a)) >= chatActionStale
		if in.Decision == api.Reject {
			if !stale {
				httpx.Error(w, http.StatusConflict, "already_decided", "This action was already decided.")
				return
			}
			// The server stopped during this change. Closing it must work even
			// while the assistant is off, or the conversation stays blocked.
			data, _ := json.Marshal(api.AssistantActionResult{
				Message:   "This change was interrupted. Some of it may have been saved. Check the current state.",
				Completed: []string{}, NotRun: []string{},
			})
			var decidedAt time.Time
			err := tx.QueryRow(ctx, `UPDATE ai_actions SET status='failed', result=$3::jsonb, decided_at=statement_timestamp()
				WHERE id=$1 AND workspace_id=$2 AND status='running' RETURNING decided_at`,
				a.ID, actor.WorkspaceID, string(data)).Scan(&decidedAt)
			if err == nil {
				err = tx.Commit(ctx)
			}
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
				return
			}
			a.Status, a.Result, a.DecidedAt = "failed", data, &decidedAt
			httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
			return
		}
		if code, errCode, message := s.decisionEnabled(ctx, tx, actor); code != 0 {
			httpx.Error(w, code, errCode, message)
			return
		}
		if !stale {
			httpx.Error(w, http.StatusConflict, "busy", "This action is already running.")
			return
		}
		if !chatToolVisibleToRole(a.Tool, currentRole) {
			outcome := api.AssistantActionResult{
				Message: "You no longer have permission to run this change.", Partial: false,
				Completed: []string{}, NotRun: []string{},
			}
			data, _ := json.Marshal(outcome)
			var decidedAt time.Time
			err := tx.QueryRow(ctx, `UPDATE ai_actions SET status='failed', result=$3::jsonb, decided_at=statement_timestamp()
				WHERE id=$1 AND workspace_id=$2 AND status='running' RETURNING decided_at`,
				a.ID, actor.WorkspaceID, string(data)).Scan(&decidedAt)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
				return
			}
			if err := tx.Commit(ctx); err != nil {
				httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
				return
			}
			a.Status = "failed"
			a.Result = data
			a.DecidedAt = &decidedAt
			httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
			return
		}
		marker, _ := json.Marshal(chatRunningMarker{RunningAt: time.Now().UTC()})
		if _, err := tx.Exec(ctx, `UPDATE ai_actions SET result=$3::jsonb, decided_at=NULL WHERE id=$1 AND workspace_id=$2 AND status='running'`,
			a.ID, actor.WorkspaceID, string(marker)); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		a.Status = "running"
		a.Result = marker
		a.DecidedAt = nil
		s.runApprovedAction(w, r, actor, principal, currentRole, a)
		return
	case "pending":
	default:
		httpx.Error(w, http.StatusConflict, "already_decided", "This action was already decided.")
		return
	}

	if in.Decision == api.Reject {
		outcome := api.AssistantActionResult{
			Message: "The user rejected this change.", Partial: false,
			Completed: []string{}, NotRun: []string{},
		}
		data, _ := json.Marshal(outcome)
		var decidedAt time.Time
		err := tx.QueryRow(ctx, `UPDATE ai_actions SET status='rejected', result=$3::jsonb, decided_at=statement_timestamp()
			WHERE id=$1 AND workspace_id=$2 AND status='pending' RETURNING decided_at`,
			a.ID, actor.WorkspaceID, string(data)).Scan(&decidedAt)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		a.Status = "rejected"
		a.Result = data
		a.DecidedAt = &decidedAt
		httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
		return
	}

	if code, errCode, message := s.decisionEnabled(ctx, tx, actor); code != 0 {
		httpx.Error(w, code, errCode, message)
		return
	}
	if !chatToolVisibleToRole(a.Tool, currentRole) {
		outcome := api.AssistantActionResult{
			Message: "You no longer have permission to run this change.", Partial: false,
			Completed: []string{}, NotRun: []string{},
		}
		data, _ := json.Marshal(outcome)
		var decidedAt time.Time
		err := tx.QueryRow(ctx, `UPDATE ai_actions SET status='failed', result=$3::jsonb, decided_at=statement_timestamp()
			WHERE id=$1 AND workspace_id=$2 AND status='pending' RETURNING decided_at`,
			a.ID, actor.WorkspaceID, string(data)).Scan(&decidedAt)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		a.Status = "failed"
		a.Result = data
		a.DecidedAt = &decidedAt
		httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
		return
	}
	marker, _ := json.Marshal(chatRunningMarker{RunningAt: time.Now().UTC()})
	if _, err := tx.Exec(ctx, `UPDATE ai_actions SET status='running', result=$3::jsonb, decided_at=NULL WHERE id=$1 AND workspace_id=$2 AND status='pending'`,
		a.ID, actor.WorkspaceID, string(marker)); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	a.Status = "running"
	a.Result = marker
	a.DecidedAt = nil
	s.runApprovedAction(w, r, actor, principal, currentRole, a)
}

func (s *chatServer) runApprovedAction(w http.ResponseWriter, r *http.Request, actor access.Actor, principal auth.Principal, role string, a chatStoredAction) {
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	var result tools.Result
	if s.d.Exec == nil {
		result = tools.Result{Err: &tools.Error{Code: "internal_error", Message: "Tools are unavailable."}}
	} else {
		result = s.d.Exec.Run(runCtx, tools.Call{
			Tool: a.Tool, Arguments: a.Arguments, Principal: principal,
			Scopes: chatScopesFor(role), Origin: change.Assistant, Key: a.ID,
		})
	}
	status := "done"
	message := "The change was saved."
	if result.Err != nil {
		message = result.Err.Message
		status = "failed"
		if result.Partial {
			status = "partial"
		}
		if chatIsConflict(result.Err) {
			message = strings.TrimSpace(message) + " Read the latest state again and propose a new change."
		}
	}
	completed := append([]string{}, result.Completed...)
	if completed == nil {
		completed = []string{}
	}
	notRun := append([]string{}, result.NotRun...)
	if notRun == nil {
		notRun = []string{}
	}
	outcome := chatActionOutcome{
		AssistantActionResult: api.AssistantActionResult{
			Message: message, Partial: result.Partial || status == "partial",
			Completed: completed, NotRun: notRun,
		},
	}
	if result.Err == nil && len([]rune(string(result.Content))) <= chatMaxActionOutput {
		outcome.Output = string(result.Content)
	}
	data, _ := json.Marshal(outcome)
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer saveCancel()
	var decidedAt time.Time
	err := s.d.Pool.QueryRow(saveCtx, `UPDATE ai_actions SET status=$3, result=$4::jsonb, decided_at=statement_timestamp()
		WHERE id=$1 AND workspace_id=$2 AND status='running' RETURNING decided_at`,
		a.ID, actor.WorkspaceID, status, string(data)).Scan(&decidedAt)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	a.Status = status
	a.Result = data
	a.DecidedAt = &decidedAt
	httpx.JSON(w, http.StatusOK, chatActionFromStored(a))
}
