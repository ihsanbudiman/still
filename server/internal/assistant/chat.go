package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/llm"
)

const (
	chatMaxRunsTotal   = 16
	chatMaxRunsPerUser = 2
	chatPingEvery      = 15 * time.Second
)

type chatServer struct {
	d              Deps
	statusFn       func(context.Context, access.Actor) (api.AssistantStatus, error)
	reserveFn      func(context.Context, access.Actor) error
	recordUsageFn  func(context.Context, access.Actor, string, string, llm.Usage) error
	loadSettingsFn func(context.Context, querier, string) (Settings, error)
	limiter        *chatLimiter
}

func newChatServer(d Deps) *chatServer {
	return &chatServer{
		d:              d,
		statusFn:       d.status,
		reserveFn:      d.reserve,
		recordUsageFn:  d.recordUsage,
		loadSettingsFn: loadSettings,
		limiter:        &chatLimiter{perUser: map[string]int{}, maxTotal: chatMaxRunsTotal, maxUser: chatMaxRunsPerUser},
	}
}

func registerChat(mux *http.ServeMux, d Deps) {
	newChatServer(d).register(mux)
}

func (s *chatServer) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/assistant", auth.RequireBrowser(s.d.Pool, s.getAssistant))
	mux.HandleFunc("GET /api/v1/assistant/conversations", auth.RequireBrowser(s.d.Pool, s.listConversations))
	mux.HandleFunc("GET /api/v1/assistant/conversations/{id}", auth.RequireBrowser(s.d.Pool, s.getConversation))
	mux.HandleFunc("DELETE /api/v1/assistant/conversations/{id}", auth.RequireBrowser(s.d.Pool, s.deleteConversation))
	mux.HandleFunc("POST /api/v1/assistant/messages", auth.RequireBrowser(s.d.Pool, s.sendMessage))
	mux.HandleFunc("POST /api/v1/assistant/conversations/{id}/continue", auth.RequireBrowser(s.d.Pool, s.continueConversation))
	mux.HandleFunc("POST /api/v1/assistant/actions/{id}/decision", auth.RequireBrowser(s.d.Pool, s.decideAction))
}

type chatLimiter struct {
	mu       sync.Mutex
	total    int
	perUser  map[string]int
	maxTotal int
	maxUser  int
}

func (l *chatLimiter) acquire(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= l.maxTotal || l.perUser[user] >= l.maxUser {
		return false
	}
	l.total++
	l.perUser[user]++
	return true
}

func (l *chatLimiter) release(user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total > 0 {
		l.total--
	}
	if l.perUser[user] > 0 {
		l.perUser[user]--
		if l.perUser[user] == 0 {
			delete(l.perUser, user)
		}
	}
}

// chatRunLease outlasts one run. It only matters when a crash skips the release.
const chatRunLease = chatRunTimeout + time.Minute

// claimRun lets one run at a time use a conversation. It is a short lease in the
// row, not a held lock, so a long answer never occupies a database connection.
func (s *chatServer) claimRun(ctx context.Context, actor access.Actor, conversationID string) (release func(), claimed bool, err error) {
	var until time.Time
	err = s.d.Pool.QueryRow(ctx, `UPDATE ai_conversations
		SET running_until=clock_timestamp()+$4::bigint*interval '1 second'
		WHERE workspace_id=$1 AND user_id=$2 AND id=$3
		AND (running_until IS NULL OR running_until<clock_timestamp())
		RETURNING running_until`,
		actor.WorkspaceID, actor.UserID, conversationID, int64(chatRunLease/time.Second)).Scan(&until)
	if chatIsNoRows(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = s.d.Pool.Exec(ctx, `UPDATE ai_conversations SET running_until=NULL
			WHERE id=$1 AND running_until=$2`, conversationID, until)
	}, true, nil
}

// claimConversation loads the caller's conversation and claims it, or answers
// the request itself.
func (s *chatServer) claimConversation(w http.ResponseWriter, r *http.Request, actor access.Actor, id string) (chatConversation, func(), bool) {
	conv, err := chatLoadConversation(r.Context(), s.d.Pool, actor.WorkspaceID, actor.UserID, id)
	if chatIsNoRows(err) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return conv, nil, false
	}
	var release func()
	claimed := false
	if err == nil {
		release, claimed, err = s.claimRun(r.Context(), actor, id)
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return conv, nil, false
	}
	if !claimed {
		httpx.Error(w, http.StatusConflict, "busy", "The assistant is busy. Try again shortly.")
		return conv, nil, false
	}
	return conv, release, true
}

type chatStream struct {
	w        http.ResponseWriter
	rc       *http.ResponseController
	mu       sync.Mutex
	closed   bool
	stopOnce sync.Once
	stop     chan struct{}
	wg       sync.WaitGroup
}

func newChatStream(w http.ResponseWriter) *chatStream {
	s := &chatStream{w: w, rc: http.NewResponseController(w), stop: make(chan struct{})}
	s.wg.Add(1)
	go s.pingLoop()
	return s
}

func (s *chatStream) pingLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(chatPingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			_ = s.writeRaw([]byte(": ping\n\n"))
		}
	}
}

func (s *chatStream) stopPings() {
	s.stopOnce.Do(func() {
		close(s.stop)
		s.wg.Wait()
	})
}

func (s *chatStream) close() { s.stopPings() }

func (s *chatStream) writeRaw(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("stream closed")
	}
	_ = s.rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := s.w.Write(data); err != nil {
		s.closed = true
		return err
	}
	if flusher, ok := s.w.(http.Flusher); ok {
		flusher.Flush()
	} else {
		_ = s.rc.Flush()
	}
	return nil
}

func (s *chatStream) writeEvent(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "event: %s\ndata: %s\n\n", name, data)
	return s.writeRaw(buf.Bytes())
}

func (s *chatStream) conversation(id, title string) error {
	return s.writeEvent("conversation", map[string]string{"id": id, "title": title})
}

func (s *chatStream) text(delta string) error {
	return s.writeEvent("text", map[string]string{"delta": delta})
}

func (s *chatStream) step(id, tool, title, status string) error {
	return s.writeEvent("step", map[string]string{"id": id, "tool": tool, "title": title, "status": status})
}

func (s *chatStream) action(action api.AssistantAction) error {
	return s.writeEvent("action", action)
}

func (s *chatStream) done(messageID, stop string) error {
	s.stopPings()
	return s.writeEvent("done", map[string]string{"messageId": messageID, "stop": stop})
}

func (s *chatStream) errorEvent(code, message string, retryable bool) error {
	s.stopPings()
	return s.writeEvent("error", map[string]any{"code": code, "message": message, "retryable": retryable})
}

func (s *chatServer) getAssistant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	status, err := s.statusFn(ctx, auth.Actor(ctx))
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	httpx.JSON(w, http.StatusOK, status)
}

func chatCursor(updatedAt time.Time, id string) string {
	raw := updatedAt.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func chatDecodeCursor(raw string) (time.Time, string, bool) {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false
	}
	text := string(data)
	at := strings.LastIndex(text, "|")
	if at <= 0 {
		return time.Time{}, "", false
	}
	ts, err := time.Parse(time.RFC3339Nano, text[:at])
	if err != nil {
		return time.Time{}, "", false
	}
	id := text[at+1:]
	if !chatUUID(id) {
		return time.Time{}, "", false
	}
	return ts, id, true
}

func (s *chatServer) listConversations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor := auth.Actor(ctx)
	query := r.URL.Query()
	for key, values := range query {
		if key != "before" && key != "limit" {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid query.")
			return
		}
		if len(values) > 1 {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid query.")
			return
		}
	}
	limit := 50
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Choose a limit of 1–100.")
			return
		}
		limit = n
	}
	var beforeTime *time.Time
	var beforeID string
	if raw := query.Get("before"); raw != "" {
		ts, id, ok := chatDecodeCursor(raw)
		if !ok {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid cursor.")
			return
		}
		beforeTime = &ts
		beforeID = id
	}
	var rowsRows interface {
		Next() bool
		Scan(...any) error
		Err() error
		Close()
	}
	var err error
	if beforeTime != nil {
		rows, e := s.d.Pool.Query(ctx, `SELECT id,title,provider,model,created_at,updated_at
			FROM ai_conversations WHERE workspace_id=$1 AND user_id=$2
			AND (updated_at,id) < ($3,$4::uuid)
			ORDER BY updated_at DESC,id DESC LIMIT $5`,
			actor.WorkspaceID, actor.UserID, *beforeTime, beforeID, limit+1)
		if e != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		rowsRows = rows
	} else {
		rows, e := s.d.Pool.Query(ctx, `SELECT id,title,provider,model,created_at,updated_at
			FROM ai_conversations WHERE workspace_id=$1 AND user_id=$2
			ORDER BY updated_at DESC,id DESC LIMIT $3`,
			actor.WorkspaceID, actor.UserID, limit+1)
		if e != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		rowsRows = rows
	}
	defer rowsRows.Close()
	items := []api.Conversation{}
	for rowsRows.Next() {
		var conv chatConversation
		if err := rowsRows.Scan(&conv.ID, &conv.Title, &conv.Provider, &conv.Model, &conv.CreatedAt, &conv.UpdatedAt); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		items = append(items, api.Conversation{
			Id: conv.ID, Title: conv.Title, Provider: conv.Provider, Model: conv.Model,
			CreatedAt: conv.CreatedAt, UpdatedAt: conv.UpdatedAt,
			Messages: []api.AssistantMessage{}, Actions: []api.AssistantAction{},
		})
	}
	if err = rowsRows.Err(); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	page := api.ConversationPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[limit-1]
		next := chatCursor(last.UpdatedAt, last.Id)
		page.NextBefore = &next
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (s *chatServer) getConversation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor := auth.Actor(ctx)
	id := r.PathValue("id")
	if !chatUUID(id) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	conv, err := chatLoadConversation(ctx, s.d.Pool, actor.WorkspaceID, actor.UserID, id)
	if chatIsNoRows(err) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	messages, err := chatLoadMessages(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	actions, err := chatLoadActions(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	httpx.JSON(w, http.StatusOK, api.Conversation{
		Id: conv.ID, Title: conv.Title, Provider: conv.Provider, Model: conv.Model,
		CreatedAt: conv.CreatedAt, UpdatedAt: conv.UpdatedAt,
		Messages: chatDisplayMessages(messages, actions),
		Actions:  chatDisplayActions(actions),
	})
}

func (s *chatServer) deleteConversation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !chatUUID(id) {
		httpx.Error(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	var input api.EmptyAction
	change.Write(w, r, s.d.Pool, change.Mutation{
		Input: &input, ActorScoped: true, Permission: "project.read", Status: http.StatusOK,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			tag, err := tx.DB().Exec(ctx, `DELETE FROM ai_conversations WHERE workspace_id=$1 AND user_id=$2 AND id=$3`,
				tx.Actor.WorkspaceID, tx.Actor.UserID, id)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, change.NotFound
			}
			return api.BatchResult{AffectedCount: 1}, nil
		},
	})
}

func chatValidContext(ref *api.ContextRef) bool {
	if ref == nil {
		return true
	}
	if ref.Id == "" || len(ref.Id) > 200 || !utf8.ValidString(ref.Id) || strings.IndexFunc(ref.Id, func(r rune) bool {
		return unicode.IsControl(r) || chatIsBidiControl(r)
	}) >= 0 {
		return false
	}
	switch ref.Kind {
	case api.ContextRefKindProject:
		return chatProjectKey(ref.Id) || chatUUID(ref.Id)
	case api.ContextRefKindIssue:
		return chatIssueKey(ref.Id) || chatUUID(ref.Id)
	case api.ContextRefKindDoc:
		return chatUUID(ref.Id)
	default:
		return false
	}
}

func chatConversationTitle(text string) string {
	first := text
	if at := strings.IndexAny(first, "\r\n"); at >= 0 {
		first = first[:at]
	}
	var b strings.Builder
	for _, r := range first {
		if unicode.IsControl(r) || chatIsBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	title := strings.TrimSpace(b.String())
	if title == "" {
		title = "New conversation"
	}
	runes := []rune(title)
	if len(runes) > 80 {
		title = strings.TrimSpace(string(runes[:80]))
	}
	if title == "" {
		title = "New conversation"
	}
	return title
}

func chatStatusError(st api.AssistantStatus) (int, string, string) {
	if st.Reason != nil {
		reason := string(*st.Reason)
		switch reason {
		case string(api.Disabled):
			return http.StatusConflict, reason, "The assistant is disabled."
		case string(api.NotConfigured):
			return http.StatusConflict, reason, "The assistant is not configured."
		case string(api.DailyLimit):
			return http.StatusTooManyRequests, reason, "You have reached today's message limit."
		case string(api.MonthlyLimit):
			return http.StatusTooManyRequests, reason, "The workspace has reached this month's token limit."
		default:
			return http.StatusConflict, reason, "The assistant is unavailable."
		}
	}
	if !st.Configured {
		return http.StatusConflict, "not_configured", "The assistant is not configured."
	}
	if !st.Enabled {
		return http.StatusConflict, "disabled", "The assistant is disabled."
	}
	return 0, "", ""
}

// chatEnabledError guards continue. Its message was already counted, so the
// daily limit does not stop it; the monthly token limit does.
func chatEnabledError(st api.AssistantStatus) (int, string, string) {
	if st.Reason != nil {
		reason := string(*st.Reason)
		if reason == string(api.Disabled) {
			return http.StatusConflict, reason, "The assistant is disabled."
		}
		if reason == string(api.NotConfigured) {
			return http.StatusConflict, reason, "The assistant is not configured."
		}
		if reason == string(api.MonthlyLimit) {
			return http.StatusTooManyRequests, reason, "The workspace has reached this month's token limit."
		}
	}
	if !st.Configured {
		return http.StatusConflict, "not_configured", "The assistant is not configured."
	}
	if !st.Enabled {
		return http.StatusConflict, "disabled", "The assistant is disabled."
	}
	return 0, "", ""
}

func (s *chatServer) resolve(ctx context.Context, workspaceID string) (*llm.Config, llm.Provider, error) {
	if s.loadSettingsFn == nil {
		return s.d.Config, s.d.Provider, nil
	}
	settings, err := s.loadSettingsFn(ctx, s.d.Pool, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	return s.d.resolveProvider(workspaceID, settings)
}

func modelAvailable(cfg *llm.Config, provider, model string) bool {
	if cfg == nil || provider == "" || model == "" {
		return false
	}
	if cfg.Provider != provider {
		return false
	}
	for _, allowed := range cfg.Models {
		if allowed == model {
			return true
		}
	}
	return false
}

func (s *chatServer) mapReserveError(ctx context.Context, actor access.Actor, err error) (int, string, string) {
	switch {
	case errors.Is(err, errLimitDaily):
		return http.StatusTooManyRequests, "daily_limit", "You have reached today's message limit."
	case errors.Is(err, errLimitMonthly):
		return http.StatusTooManyRequests, "monthly_limit", "The workspace has reached this month's token limit."
	case errors.Is(err, errDisabled):
		return http.StatusConflict, "disabled", "The assistant is disabled."
	case errors.Is(err, errNotConfigured):
		return http.StatusConflict, "not_configured", "The assistant is not configured."
	}
	if st, e := s.statusFn(ctx, actor); e == nil && st.Reason != nil {
		reason := string(*st.Reason)
		if reason == string(api.DailyLimit) || reason == string(api.MonthlyLimit) || reason == string(api.Disabled) || reason == string(api.NotConfigured) {
			code, msg, _ := chatStatusError(st)
			return code, reason, msg
		}
	}
	return http.StatusInternalServerError, "internal_error", "Request failed."
}

func (s *chatServer) startStream(w http.ResponseWriter, r *http.Request, provider llm.Provider, actor access.Actor, principal auth.Principal, conv chatConversation, stored []chatStoredMessage, ref *api.ContextRef) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	out := newChatStream(w)
	defer out.close()
	if err := out.conversation(conv.ID, conv.Title); err != nil {
		return
	}
	streamCtx, cancel := httpx.StreamContext(r.Context())
	defer cancel()
	s.runEngine(streamCtx, out, provider, actor, principal, conv, stored, ref)
}

func (s *chatServer) sendMessage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor := auth.Actor(ctx)
	principal, ok := auth.PrincipalFrom(ctx)
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Sign in to continue.")
		return
	}
	var in api.SendAssistantMessageInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" || utf8.RuneCountInString(text) > 8000 {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Enter a message of 1–8000 characters.")
		return
	}
	if strings.ContainsRune(text, 0) {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "The message contains a character that cannot be saved.")
		return
	}
	if !chatValidContext(in.Context) {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid context.")
		return
	}
	var existingID string
	if in.ConversationId != nil {
		if !chatUUID(*in.ConversationId) {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid conversation.")
			return
		}
		existingID = *in.ConversationId
	}
	if !s.limiter.acquire(actor.UserID) {
		httpx.Error(w, http.StatusTooManyRequests, "busy", "Too many assistant runs are active. Try again shortly.")
		return
	}
	defer s.limiter.release(actor.UserID)

	st, err := s.statusFn(ctx, actor)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	if code, errCode, message := chatStatusError(st); code != 0 {
		httpx.Error(w, code, errCode, message)
		return
	}
	cfg, activeProvider, err := s.resolve(ctx, actor.WorkspaceID)
	if err != nil {
		if errors.Is(err, errEncryptionKeyUnavailable) {
			httpx.Error(w, http.StatusConflict, "not_configured", "The assistant is not configured.")
			return
		}
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	if cfg == nil || activeProvider == nil {
		httpx.Error(w, http.StatusConflict, "not_configured", "The assistant is not configured.")
		return
	}

	var conv chatConversation
	if existingID != "" {
		var release func()
		var ok bool
		conv, release, ok = s.claimConversation(w, r, actor, existingID)
		if !ok {
			return
		}
		defer release()
		pending, err := chatPendingActionCount(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if pending > 0 {
			httpx.Error(w, http.StatusConflict, "actions_pending", "Decide on the pending actions before sending another message.")
			return
		}
		if !modelAvailable(cfg, conv.Provider, conv.Model) {
			httpx.Error(w, http.StatusConflict, "model_unavailable", "This conversation's model is no longer available. Start a new conversation.")
			return
		}
	} else {
		provider := st.Provider
		if provider == "" {
			provider = cfg.Provider
		}
		if !modelAvailable(cfg, provider, st.Model) {
			httpx.Error(w, http.StatusConflict, "model_unavailable", "This model is not available. Start a new conversation.")
			return
		}
	}

	if err := s.reserveFn(ctx, actor); err != nil {
		code, errCode, message := s.mapReserveError(ctx, actor, err)
		httpx.Error(w, code, errCode, message)
		return
	}

	if existingID != "" {
		// Decisions the model has not seen yet go before the new question:
		// providers refuse a call without a result.
		if err := s.storeDecisions(ctx, actor, conv.ID); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		if _, err := chatAppendMessage(ctx, s.d.Pool, actor.WorkspaceID, conv.ID,
			llm.Message{Role: llm.RoleUser, Text: text}, in.Context); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
	} else {
		provider := st.Provider
		if provider == "" {
			provider = cfg.Provider
		}
		created, _, err := chatCreateConversation(ctx, s.d.Pool, actor.WorkspaceID, actor.UserID,
			chatConversationTitle(text), provider, st.Model, llm.Message{Role: llm.RoleUser, Text: text}, in.Context)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		conv = created
		release, claimed, err := s.claimRun(ctx, actor, conv.ID)
		if err != nil || !claimed {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		defer release()
	}
	stored, err := chatLoadMessages(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	ref := in.Context
	if ref == nil {
		ref = chatLastUserContext(stored)
	}
	s.startStream(w, r, activeProvider, actor, principal, conv, stored, ref)
}

func (s *chatServer) storeDecisions(ctx context.Context, actor access.Actor, conversationID string) error {
	messages, err := chatLoadMessages(ctx, s.d.Pool, actor.WorkspaceID, conversationID)
	if err != nil {
		return err
	}
	actions, err := chatLoadActions(ctx, s.d.Pool, actor.WorkspaceID, conversationID)
	if err != nil {
		return err
	}
	plan := chatPlanContinue(messages, actions)
	if !plan.insert {
		return nil
	}
	_, err = chatInsertToolMessage(ctx, s.d.Pool, actor.WorkspaceID, conversationID, plan.results)
	return err
}

type chatContinuePlan struct {
	allowed bool
	reason  string
	results []llm.ToolResult
	insert  bool
}

func chatActionResultForModel(a chatStoredAction) llm.ToolResult {
	content := ""
	isError := true
	switch a.Status {
	case "rejected":
		content = "The user rejected this change."
	case "done":
		content = "The change was saved."
		isError = false
	case "partial":
		content = "The change was only partly saved."
	case "failed":
		content = "The change failed."
	}
	if len(a.Result) > 0 {
		var result chatActionOutcome
		if json.Unmarshal(a.Result, &result) == nil {
			if result.Message != "" {
				content = result.Message
			}
			if len(result.Completed) > 0 {
				content += " Completed: " + strings.Join(result.Completed, ", ") + "."
			}
			if len(result.NotRun) > 0 {
				content += " Not attempted: " + strings.Join(result.NotRun, ", ") + "."
			}
			if result.Output != "" {
				content += "\n" + result.Output
			}
			if a.Status == "done" {
				isError = false
			} else {
				isError = true
			}
		}
	}
	return llm.ToolResult{CallID: a.CallID, Content: content, IsError: isError}
}

func chatPlanContinue(messages []chatStoredMessage, actions []chatStoredAction) chatContinuePlan {
	if len(messages) == 0 {
		return chatContinuePlan{reason: "nothing_to_continue"}
	}
	for _, a := range actions {
		if a.Status == "pending" || a.Status == "running" {
			return chatContinuePlan{reason: "actions_pending"}
		}
	}
	last := messages[len(messages)-1]
	if last.Content.Role == llm.RoleUser {
		return chatContinuePlan{allowed: true}
	}
	ai := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Content.Role == llm.RoleAssistant {
			ai = i
			break
		}
	}
	if ai < 0 {
		return chatContinuePlan{reason: "nothing_to_continue"}
	}
	assistant := messages[ai]
	var acts []chatStoredAction
	for _, a := range actions {
		if a.MessageID == assistant.ID {
			acts = append(acts, a)
		}
	}
	switch last.Content.Role {
	case llm.RoleAssistant:
		if len(acts) == 0 {
			return chatContinuePlan{reason: "nothing_to_continue"}
		}
	case llm.RoleTool:
		// Read results or action results waiting for the next model call.
	default:
		return chatContinuePlan{reason: "nothing_to_continue"}
	}
	if len(acts) == 0 {
		return chatContinuePlan{allowed: true}
	}
	existing := map[string]bool{}
	for _, m := range messages {
		if m.Seq <= assistant.Seq || m.Content.Role != llm.RoleTool {
			continue
		}
		for _, r := range m.Content.Results {
			existing[r.CallID] = true
		}
	}
	byCall := map[string]chatStoredAction{}
	for _, a := range acts {
		byCall[a.CallID] = a
	}
	var results []llm.ToolResult
	for _, call := range assistant.Content.Calls {
		a, ok := byCall[call.ID]
		if !ok || existing[call.ID] {
			continue
		}
		results = append(results, chatActionResultForModel(a))
	}
	return chatContinuePlan{allowed: true, results: results, insert: len(results) > 0}
}

func chatLastUserContext(messages []chatStoredMessage) *api.ContextRef {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Content.Role == llm.RoleUser && messages[i].Context != nil {
			ref := *messages[i].Context
			return &ref
		}
	}
	return nil
}

func (s *chatServer) continueConversation(w http.ResponseWriter, r *http.Request) {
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
	if !s.limiter.acquire(actor.UserID) {
		httpx.Error(w, http.StatusTooManyRequests, "busy", "Too many assistant runs are active. Try again shortly.")
		return
	}
	defer s.limiter.release(actor.UserID)
	conv, release, ok := s.claimConversation(w, r, actor, id)
	if !ok {
		return
	}
	defer release()
	st, err := s.statusFn(ctx, actor)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	if code, errCode, message := chatEnabledError(st); code != 0 {
		httpx.Error(w, code, errCode, message)
		return
	}
	cfg, activeProvider, err := s.resolve(ctx, actor.WorkspaceID)
	if err != nil {
		if errors.Is(err, errEncryptionKeyUnavailable) {
			httpx.Error(w, http.StatusConflict, "not_configured", "The assistant is not configured.")
			return
		}
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	if cfg == nil || activeProvider == nil {
		httpx.Error(w, http.StatusConflict, "not_configured", "The assistant is not configured.")
		return
	}
	if !modelAvailable(cfg, conv.Provider, conv.Model) {
		httpx.Error(w, http.StatusConflict, "model_unavailable", "This conversation's model is no longer available. Start a new conversation.")
		return
	}
	messages, err := chatLoadMessages(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	actions, err := chatLoadActions(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
		return
	}
	plan := chatPlanContinue(messages, actions)
	if !plan.allowed {
		if plan.reason == "actions_pending" {
			httpx.Error(w, http.StatusConflict, "actions_pending", "Decide on the pending actions before continuing.")
		} else {
			httpx.Error(w, http.StatusConflict, "nothing_to_continue", "There is nothing to continue.")
		}
		return
	}
	if plan.insert {
		if _, err := chatInsertToolMessage(ctx, s.d.Pool, actor.WorkspaceID, conv.ID, plan.results); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
		messages, err = chatLoadMessages(ctx, s.d.Pool, actor.WorkspaceID, conv.ID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "internal_error", "Request failed.")
			return
		}
	}
	ref := chatLastUserContext(messages)
	s.startStream(w, r, activeProvider, actor, principal, conv, messages, ref)
}
