package llm_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"still/internal/llm"
	"still/internal/llm/llmtest"
)

func startSSE(t *testing.T, fn func(w http.ResponseWriter, f http.Flusher)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		f, _ := w.(http.Flusher)
		fn(w, f)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeSSE(w http.ResponseWriter, f http.Flusher, event string, data any) {
	var raw string
	switch v := data.(type) {
	case string:
		raw = v
	default:
		b, _ := json.Marshal(v)
		raw = string(b)
	}
	if event != "" {
		fmt.Fprintf(w, "event: %s\n", event)
	}
	fmt.Fprintf(w, "data: %s\n\n", raw)
	if f != nil {
		f.Flush()
	}
}

func TestAnthropicCacheUsageAndThinking(t *testing.T) {
	srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
		writeSSE(w, f, "message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","usage":{"input_tokens":10,"cache_creation_input_tokens":5,"cache_read_input_tokens":3,"output_tokens":0}}}`)
		writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan "}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"more"}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-1"}}`)
		writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":0}`)
		writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque-data"}}`)
		writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":1}`)
		writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Hello"}}`)
		writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":2}`)
		writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"call_1","name":"lookup","input":{}}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"q\":"}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"\"x\"}"}}`)
		writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":3}`)
		writeSSE(w, f, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":7}}`)
		writeSSE(w, f, "message_stop", `{"type":"message_stop"}`)
	})
	p, err := llm.New(llm.Config{Provider: "anthropic", BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if resp.Message.Text != "Hello" || len(resp.Message.Calls) != 1 ||
		string(resp.Message.Calls[0].Arguments) != `{"q":"x"}` {
		t.Fatalf("message=%+v", resp.Message)
	}
	if resp.Stop != "tools" {
		t.Fatalf("stop=%q", resp.Stop)
	}
	if resp.Usage != (llm.Usage{Input: 18, Output: 7}) {
		t.Fatalf("usage=%+v", resp.Usage)
	}
	var opaque []map[string]any
	if err := json.Unmarshal(resp.Message.Opaque, &opaque); err != nil {
		t.Fatalf("opaque=%s: %v", resp.Message.Opaque, err)
	}
	if len(opaque) != 2 {
		t.Fatalf("opaque blocks=%d: %s", len(opaque), resp.Message.Opaque)
	}
	if opaque[0]["type"] != "thinking" || opaque[0]["thinking"] != "plan more" || opaque[0]["signature"] != "sig-1" {
		t.Fatalf("thinking block=%+v", opaque[0])
	}
	if opaque[1]["type"] != "redacted_thinking" || opaque[1]["data"] != "opaque-data" {
		t.Fatalf("redacted block=%+v", opaque[1])
	}
}

func TestAnthropicErrorEventReturnsPartial(t *testing.T) {
	srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
		writeSSE(w, f, "message_start", `{"type":"message_start","message":{"usage":{"input_tokens":1}}}`)
		writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`)
		writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":0}`)
		writeSSE(w, f, "error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
	})
	p, err := llm.New(llm.Config{Provider: "anthropic", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
	requireErrorCode(t, err, llm.CodeUnavailable, true)
	if resp.Message.Text != "partial" {
		t.Fatalf("partial text=%q", resp.Message.Text)
	}
}

func TestOpenAICRLFMissingUsageAndEmptyChoices(t *testing.T) {
	srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\r\n\r\n", b)
			if f != nil {
				f.Flush()
			}
		}
		send(map[string]any{"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "Hi"}, "finish_reason": nil,
		}}})
		send(map[string]any{"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": "lookup", "arguments": `{"q":`},
			}}},
			"finish_reason": nil,
		}}})
		send(map[string]any{"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index":    0,
				"function": map[string]any{"arguments": `"x"}`},
			}}},
			"finish_reason": nil,
		}}})
		send(map[string]any{"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls",
		}}})
		send(map[string]any{"choices": []any{}})
		fmt.Fprint(w, "data: [DONE]\r\n\r\n")
		if f != nil {
			f.Flush()
		}
	})
	p, err := llm.New(llm.Config{Provider: "openai", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if resp.Message.Text != "Hi" || len(resp.Message.Calls) != 1 ||
		resp.Message.Calls[0].ID != "call_1" || resp.Message.Calls[0].Name != "lookup" ||
		string(resp.Message.Calls[0].Arguments) != `{"q":"x"}` {
		t.Fatalf("message=%+v", resp.Message)
	}
	if resp.Stop != "tools" {
		t.Fatalf("stop=%q", resp.Stop)
	}
	if resp.Usage != (llm.Usage{}) {
		t.Fatalf("usage=%+v", resp.Usage)
	}
}

func TestIncompleteToolArgumentsRejected(t *testing.T) {
	t.Run("anthropic", func(t *testing.T) {
		srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
			writeSSE(w, f, "message_start", `{"type":"message_start","message":{"usage":{"input_tokens":1}}}`)
			writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`)
			writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":0}`)
			writeSSE(w, f, "content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_1","name":"lookup","input":{}}}`)
			writeSSE(w, f, "content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"a\":"}}`)
			writeSSE(w, f, "content_block_stop", `{"type":"content_block_stop","index":1}`)
			writeSSE(w, f, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}`)
			writeSSE(w, f, "message_stop", `{"type":"message_stop"}`)
		})
		p, err := llm.New(llm.Config{Provider: "anthropic", BaseURL: srv.URL})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
		requireErrorCode(t, err, llm.CodeBadResponse, false)
		if resp.Message.Text != "partial" || len(resp.Message.Calls) != 0 {
			t.Fatalf("resp=%+v", resp.Message)
		}
	})
	t.Run("openai", func(t *testing.T) {
		srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
			writeSSE(w, f, "", `{"choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":null}]}`)
			writeSSE(w, f, "", `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"a\":"}}]},"finish_reason":null}]}`)
			writeSSE(w, f, "", `{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
			writeSSE(w, f, "", `[DONE]`)
		})
		p, err := llm.New(llm.Config{Provider: "openai", BaseURL: srv.URL + "/v1"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
		requireErrorCode(t, err, llm.CodeBadResponse, false)
		if resp.Message.Text != "partial" || len(resp.Message.Calls) != 0 {
			t.Fatalf("resp=%+v", resp.Message)
		}
	})
}

func TestNonObjectToolArgumentsRejected(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai"} {
		t.Run(provider, func(t *testing.T) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{
				Calls: []llm.ToolCall{{
					ID:        "call_1",
					Name:      "lookup",
					Arguments: json.RawMessage(`[1,2]`),
				}},
				Stop: "tools",
			})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeBadResponse, false)
			if len(resp.Message.Calls) != 0 {
				t.Fatalf("returned invalid calls: %+v", resp.Message.Calls)
			}
		})
	}
}

func TestOpenAILineLimit(t *testing.T) {
	huge := `{"choices":[{"index":0,"delta":{"content":"` + strings.Repeat("a", 4<<20) + `"},"finish_reason":null}]}`
	srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", huge)
		if f != nil {
			f.Flush()
		}
	})
	p, err := llm.New(llm.Config{Provider: "openai", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.Stream(context.Background(), simpleRequest("hi"), nil)
	requireErrorCode(t, err, llm.CodeBadResponse, false)
}

func TestOpenAIStreamErrorChunk(t *testing.T) {
	srv := startSSE(t, func(w http.ResponseWriter, f http.Flusher) {
		writeSSE(w, f, "", `{"error":{"message":"maximum context length exceeded","type":"invalid_request_error","code":"context_length_exceeded"}}`)
	})
	p, err := llm.New(llm.Config{Provider: "openai", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.Stream(context.Background(), simpleRequest("hi"), nil)
	requireErrorCode(t, err, llm.CodeContextTooLong, false)
}
