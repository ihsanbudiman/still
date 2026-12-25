// Package llmtest provides a scripted fake model server for tests.
package llmtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"still/internal/llm"
)

type Turn struct {
	Text     []string
	Calls    []llm.ToolCall
	Stop     string
	Status   int
	Delay    time.Duration
	Truncate bool
	Usage    llm.Usage
}

type Request struct {
	Method  string
	Path    string
	Headers http.Header
	Body    map[string]any
	RawBody []byte
}

// Handler is the fake server without a testing dependency. Set BaseURL when
// serving it directly; New sets it from the httptest listener.
type Handler struct {
	mu       sync.Mutex
	turns    []Turn
	requests []Request
	BaseURL  string
	fail     func(format string, args ...any)
}

func NewHandler() *Handler { return &Handler{} }

func (h *Handler) Push(t Turn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.turns = append(h.turns, t)
}

func (h *Handler) Requests() []Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Request, len(h.requests))
	copy(out, h.requests)
	return out
}

func (h *Handler) Config(provider string) llm.Config {
	base := strings.TrimRight(h.BaseURL, "/")
	if provider == "openai" {
		base += "/v1"
	}
	return llm.Config{
		Provider: provider,
		BaseURL:  base,
		APIKey:   "test-key",
		Models:   []string{"test-model"},
	}
}

func (h *Handler) failf(format string, args ...any) {
	if h.fail != nil {
		h.fail(format, args...)
	}
}

func (h *Handler) popTurn() (Turn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.turns) == 0 {
		return Turn{}, false
	}
	t := h.turns[0]
	h.turns = h.turns[1:]
	return t, true
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rawBody, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	var decoded map[string]any
	_ = json.Unmarshal(rawBody, &decoded)
	h.mu.Lock()
	h.requests = append(h.requests, Request{
		Method:  r.Method,
		Path:    r.URL.Path,
		Headers: r.Header.Clone(),
		Body:    decoded,
		RawBody: rawBody,
	})
	h.mu.Unlock()

	if r.Method != http.MethodPost {
		h.failf("llmtest: unexpected method %s %s", r.Method, r.URL.Path)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	provider := ""
	switch {
	case strings.HasSuffix(r.URL.Path, "/v1/messages") || strings.HasSuffix(r.URL.Path, "/messages"):
		provider = "anthropic"
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		provider = "openai"
	default:
		h.failf("llmtest: unexpected path %s", r.URL.Path)
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	turn, ok := h.popTurn()
	if !ok {
		h.failf("llmtest: unscripted request %s %s", r.Method, r.URL.Path)
		writeError(w, http.StatusInternalServerError, "unscripted request")
		return
	}
	if turn.Status != 0 && turn.Status != http.StatusOK {
		if !wait(r.Context(), turn.Delay) {
			return
		}
		if turn.Status >= 300 && turn.Status < 400 {
			w.Header().Set("Location", "/redirected")
		}
		writeError(w, turn.Status, errorMessage(turn.Status))
		return
	}
	if turn.Stop == "" {
		if len(turn.Calls) > 0 {
			turn.Stop = "tools"
		} else {
			turn.Stop = "end"
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	if provider == "anthropic" {
		h.serveAnthropic(w, flusher, r.Context(), turn)
	} else {
		h.serveOpenAI(w, flusher, r.Context(), turn)
	}
}

func errorMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid request"
	case http.StatusUnauthorized, http.StatusForbidden:
		return "unauthorized"
	case http.StatusTooManyRequests:
		return "rate limited"
	default:
		if status >= 500 {
			return "server error"
		}
		return "fake error"
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": message},
	})
}

func wait(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func writeEvent(w http.ResponseWriter, flusher http.Flusher, event string, data []byte) bool {
	var buf bytes.Buffer
	if event != "" {
		fmt.Fprintf(&buf, "event: %s\n", event)
	}
	buf.WriteString("data: ")
	buf.Write(data)
	buf.WriteString("\n\n")
	b := buf.Bytes()
	split := splitPoint(b)
	if split > 0 && split < len(b) {
		if _, err := w.Write(b[:split]); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		if _, err := w.Write(b[split:]); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	if _, err := w.Write(b); err != nil {
		return false
	}
	if flusher != nil {
		flusher.Flush()
	}
	return true
}

// splitPoint splits inside the first multibyte rune when present, or in the
// middle otherwise, so readers see partial lines and split UTF-8.
func splitPoint(b []byte) int {
	for i := 0; i < len(b); i++ {
		if b[i] >= 0x80 {
			if i+1 < len(b) {
				return i + 1
			}
			break
		}
	}
	if len(b) < 2 {
		return len(b)
	}
	return len(b) / 2
}

func (h *Handler) writeJSON(w http.ResponseWriter, flusher http.Flusher, event string, value any) bool {
	data, err := json.Marshal(value)
	if err != nil {
		h.failf("llmtest: encode event: %v", err)
		return false
	}
	return writeEvent(w, flusher, event, data)
}

func (h *Handler) serveAnthropic(w http.ResponseWriter, flusher http.Flusher, ctx context.Context, turn Turn) {
	if !wait(ctx, turn.Delay) {
		return
	}
	if !h.writeJSON(w, flusher, "message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            "msg_fake",
			"type":          "message",
			"role":          "assistant",
			"model":         "fake-model",
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  turn.Usage.Input,
				"output_tokens": 0,
			},
		},
	}) {
		return
	}
	index := 0
	if len(turn.Text) > 0 {
		if !wait(ctx, turn.Delay) {
			return
		}
		if !h.writeJSON(w, flusher, "content_block_start", map[string]any{
			"type":  "content_block_start",
			"index": index,
			"content_block": map[string]any{
				"type": "text",
				"text": "",
			},
		}) {
			return
		}
		for _, text := range turn.Text {
			if !wait(ctx, turn.Delay) {
				return
			}
			if !h.writeJSON(w, flusher, "content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{
					"type": "text_delta",
					"text": text,
				},
			}) {
				return
			}
		}
		if !wait(ctx, turn.Delay) {
			return
		}
		if !h.writeJSON(w, flusher, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": index,
		}) {
			return
		}
		index++
	}
	for _, call := range turn.Calls {
		args := strings.TrimSpace(string(call.Arguments))
		if args == "" {
			args = "{}"
		}
		if !wait(ctx, turn.Delay) {
			return
		}
		if !h.writeJSON(w, flusher, "content_block_start", map[string]any{
			"type":  "content_block_start",
			"index": index,
			"content_block": map[string]any{
				"type":  "tool_use",
				"id":    call.ID,
				"name":  call.Name,
				"input": map[string]any{},
			},
		}) {
			return
		}
		for _, fragment := range splitFragments(args) {
			if !wait(ctx, turn.Delay) {
				return
			}
			if !h.writeJSON(w, flusher, "content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{
					"type":         "input_json_delta",
					"partial_json": fragment,
				},
			}) {
				return
			}
		}
		if !wait(ctx, turn.Delay) {
			return
		}
		if !h.writeJSON(w, flusher, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": index,
		}) {
			return
		}
		index++
	}
	if turn.Truncate {
		return
	}
	if !wait(ctx, turn.Delay) {
		return
	}
	if !h.writeJSON(w, flusher, "message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   wireStop("anthropic", turn.Stop),
			"stop_sequence": nil,
		},
		"usage": map[string]any{
			"output_tokens": turn.Usage.Output,
		},
	}) {
		return
	}
	if !wait(ctx, turn.Delay) {
		return
	}
	h.writeJSON(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

func (h *Handler) serveOpenAI(w http.ResponseWriter, flusher http.Flusher, ctx context.Context, turn Turn) {
	base := map[string]any{
		"id":      "chatcmpl_fake",
		"object":  "chat.completion.chunk",
		"created": 0,
		"model":   "fake-model",
	}
	writeChunk := func(delta map[string]any, finish any) bool {
		chunk := map[string]any{
			"id":      base["id"],
			"object":  base["object"],
			"created": base["created"],
			"model":   base["model"],
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
		return h.writeJSON(w, flusher, "", chunk)
	}
	for _, text := range turn.Text {
		if !wait(ctx, turn.Delay) {
			return
		}
		if !writeChunk(map[string]any{"content": text}, nil) {
			return
		}
	}
	for i, call := range turn.Calls {
		args := strings.TrimSpace(string(call.Arguments))
		if args == "" {
			args = "{}"
		}
		fragments := splitFragments(args)
		for j, fragment := range fragments {
			if !wait(ctx, turn.Delay) {
				return
			}
			callDelta := map[string]any{"index": i}
			if j == 0 {
				callDelta["id"] = call.ID
				callDelta["type"] = "function"
				callDelta["function"] = map[string]any{
					"name":      call.Name,
					"arguments": fragment,
				}
			} else {
				callDelta["function"] = map[string]any{"arguments": fragment}
			}
			if !writeChunk(map[string]any{"tool_calls": []any{callDelta}}, nil) {
				return
			}
		}
	}
	if turn.Truncate {
		return
	}
	if !wait(ctx, turn.Delay) {
		return
	}
	if !writeChunk(map[string]any{}, wireStop("openai", turn.Stop)) {
		return
	}
	if turn.Usage.Input != 0 || turn.Usage.Output != 0 {
		if !wait(ctx, turn.Delay) {
			return
		}
		if !h.writeJSON(w, flusher, "", map[string]any{
			"id":      base["id"],
			"object":  base["object"],
			"created": base["created"],
			"model":   base["model"],
			"choices": []any{},
			"usage": map[string]any{
				"prompt_tokens":     turn.Usage.Input,
				"completion_tokens": turn.Usage.Output,
			},
		}) {
			return
		}
	}
	if !wait(ctx, turn.Delay) {
		return
	}
	writeEvent(w, flusher, "", []byte("[DONE]"))
}

func splitFragments(s string) []string {
	runes := []rune(s)
	if len(runes) <= 2 {
		return []string{s}
	}
	parts := 3
	if len(runes) < 6 {
		parts = 2
	}
	size := (len(runes) + parts - 1) / parts
	var out []string
	for i := 0; i < len(runes); i += size {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[i:end]))
	}
	return out
}

func wireStop(provider, stop string) string {
	switch stop {
	case "", "end":
		if provider == "anthropic" {
			return "end_turn"
		}
		return "stop"
	case "tools":
		if provider == "anthropic" {
			return "tool_use"
		}
		return "tool_calls"
	case "length":
		if provider == "anthropic" {
			return "max_tokens"
		}
		return "length"
	case "refused":
		if provider == "anthropic" {
			return "refusal"
		}
		return "content_filter"
	case "end_turn", "stop_sequence":
		if provider == "anthropic" {
			return stop
		}
		return "stop"
	case "tool_use":
		if provider == "anthropic" {
			return stop
		}
		return "tool_calls"
	case "max_tokens":
		if provider == "anthropic" {
			return stop
		}
		return "length"
	case "tool_calls":
		if provider == "anthropic" {
			return "tool_use"
		}
		return stop
	case "refusal", "content_filter":
		if provider == "anthropic" {
			return "refusal"
		}
		return "content_filter"
	default:
		return stop
	}
}
