package llm_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"still/internal/llm"
	"still/internal/llm/llmtest"
)

func richRequest() llm.Request {
	return llm.Request{
		Model:     "test-model",
		System:    "Be brief.",
		MaxTokens: 512,
		Tools: []llm.Tool{{
			Name:        "lookup",
			Description: "Look up",
			Schema:      json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
		}},
		Messages: []llm.Message{
			{Role: llm.RoleUser, Text: "Hi"},
			{
				Role:   llm.RoleAssistant,
				Text:   "Checking.",
				Opaque: json.RawMessage(`[{"type":"thinking","thinking":"plan","signature":"sig"},{"type":"redacted_thinking","data":"abc"}]`),
				Calls: []llm.ToolCall{
					{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)},
					{ID: "call_2", Name: "other", Arguments: json.RawMessage(`{}`)},
				},
			},
			{
				Role: llm.RoleTool,
				Results: []llm.ToolResult{
					{CallID: "call_1", Content: `{"ok":true}`},
					{CallID: "call_2", Content: "nope", IsError: true},
				},
			},
		},
	}
}

func decodeJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("decode expected JSON: %v", err)
	}
	return m
}

func TestAnthropicRequestGolden(t *testing.T) {
	srv := llmtest.New(t)
	cfg := srv.Config("anthropic")
	p, err := llm.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.Push(llmtest.Turn{Text: []string{"ok"}, Stop: "end"})
	req := richRequest()
	req.Model = "claude-test"
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests=%d", len(requests))
	}
	r := requests[0]
	if r.Path != "/v1/messages" {
		t.Fatalf("path=%q", r.Path)
	}
	if got := r.Headers.Get("x-api-key"); got != cfg.APIKey {
		t.Fatalf("x-api-key=%q", got)
	}
	if got := r.Headers.Get("anthropic-version"); got != "2023-06-01" {
		t.Fatalf("anthropic-version=%q", got)
	}
	expected := decodeJSON(t, `{
		"model": "claude-test",
		"max_tokens": 512,
		"system": "Be brief.",
		"stream": true,
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "Hi"}]},
			{"role": "assistant", "content": [
				{"type": "thinking", "thinking": "plan", "signature": "sig"},
				{"type": "redacted_thinking", "data": "abc"},
				{"type": "text", "text": "Checking."},
				{"type": "tool_use", "id": "call_1", "name": "lookup", "input": {"q": "x"}},
				{"type": "tool_use", "id": "call_2", "name": "other", "input": {}}
			]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "call_1", "content": "{\"ok\":true}"},
				{"type": "tool_result", "tool_use_id": "call_2", "content": "nope", "is_error": true}
			]}
		],
		"tools": [{"name": "lookup", "description": "Look up", "input_schema": {"type": "object", "properties": {"q": {"type": "string"}}}}]
	}`)
	if !reflect.DeepEqual(r.Body, expected) {
		got, _ := json.MarshalIndent(r.Body, "", "  ")
		t.Fatalf("request body mismatch:\n%s", got)
	}
	if _, ok := r.Body["temperature"]; ok {
		t.Fatal("anthropic request must not send temperature")
	}
}

func TestOpenAIRequestGolden(t *testing.T) {
	srv := llmtest.New(t)
	cfg := srv.Config("openai")
	p, err := llm.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.Push(llmtest.Turn{Text: []string{"ok"}, Stop: "end"})
	req := richRequest()
	req.Model = "gpt-test"
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests=%d", len(requests))
	}
	r := requests[0]
	if r.Path != "/v1/chat/completions" {
		t.Fatalf("path=%q", r.Path)
	}
	if got := r.Headers.Get("Authorization"); got != "Bearer "+cfg.APIKey {
		t.Fatalf("Authorization=%q", got)
	}
	expected := decodeJSON(t, `{
		"model": "gpt-test",
		"stream": true,
		"stream_options": {"include_usage": true},
		"max_tokens": 512,
		"messages": [
			{"role": "system", "content": "Be brief."},
			{"role": "user", "content": "Hi"},
			{"role": "assistant", "content": "Checking.", "tool_calls": [
				{"id": "call_1", "type": "function", "function": {"name": "lookup", "arguments": "{\"q\":\"x\"}"}},
				{"id": "call_2", "type": "function", "function": {"name": "other", "arguments": "{}"}}
			]},
			{"role": "tool", "tool_call_id": "call_1", "content": "{\"ok\":true}"},
			{"role": "tool", "tool_call_id": "call_2", "content": "Error: nope"}
		],
		"tools": [{"type": "function", "function": {"name": "lookup", "description": "Look up", "parameters": {"type": "object", "properties": {"q": {"type": "string"}}}}}]
	}`)
	if !reflect.DeepEqual(r.Body, expected) {
		got, _ := json.MarshalIndent(r.Body, "", "  ")
		t.Fatalf("request body mismatch:\n%s", got)
	}
	if _, ok := r.Body["max_completion_tokens"]; ok {
		t.Fatal("non-OpenAI base should use max_tokens")
	}
}
