package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still/internal/llm"
	"still/internal/llm/llmtest"
)

func newProvider(t *testing.T, provider string, tweak func(*llm.Config)) (llm.Provider, *llmtest.Server, llm.Config) {
	t.Helper()
	srv := llmtest.New(t)
	cfg := srv.Config(provider)
	if tweak != nil {
		tweak(&cfg)
	}
	p, err := llm.New(cfg)
	if err != nil {
		t.Fatalf("llm.New: %v", err)
	}
	return p, srv, cfg
}

func simpleRequest(text string) llm.Request {
	return llm.Request{
		Model:    "test-model",
		Messages: []llm.Message{{Role: llm.RoleUser, Text: text}},
	}
}

func requireErrorCode(t *testing.T, err error, code string, retryable bool) *llm.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", code)
	}
	var le *llm.Error
	if !errors.As(err, &le) {
		t.Fatalf("expected *llm.Error, got %T: %v", err, err)
	}
	if le.Code != code || le.Retryable != retryable {
		t.Fatalf("got code=%q retryable=%v, want code=%q retryable=%v", le.Code, le.Retryable, code, retryable)
	}
	if le.Message == "" || strings.Contains(le.Message, "http") {
		t.Fatalf("unsafe error message: %q", le.Message)
	}
	return le
}

func assertSafeError(t *testing.T, err error, cfg llm.Config) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	text := err.Error()
	le, _ := llm.AsError(err)
	candidates := []string{text}
	if le != nil {
		candidates = append(candidates, le.Message)
	}
	for _, s := range candidates {
		if cfg.APIKey != "" && strings.Contains(s, cfg.APIKey) {
			t.Errorf("error leaked API key: %q", s)
		}
		if strings.Contains(s, cfg.BaseURL) || strings.Contains(s, "127.0.0.1") ||
			strings.Contains(s, "http://") || strings.Contains(s, "https://") {
			t.Errorf("error leaked URL: %q", s)
		}
	}
}

func TestSharedProviderTable(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, provider string)
	}{
		{"text", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{
				Text:  []string{"Hello", ", ", "世界"},
				Stop:  "end",
				Usage: llm.Usage{Input: 12, Output: 5},
			})
			var deltas []string
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), func(s string) error {
				deltas = append(deltas, s)
				return nil
			})
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if resp.Message.Text != "Hello, 世界" || strings.Join(deltas, "") != "Hello, 世界" {
				t.Fatalf("text=%q deltas=%q", resp.Message.Text, strings.Join(deltas, ""))
			}
			if resp.Message.Role != llm.RoleAssistant || resp.Stop != "end" {
				t.Fatalf("role=%q stop=%q", resp.Message.Role, resp.Stop)
			}
			if resp.Usage != (llm.Usage{Input: 12, Output: 5}) {
				t.Fatalf("usage=%+v", resp.Usage)
			}
		}},
		{"multi tool calls", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			args1 := `{"id":"i1","include_comments":true}`
			args2 := `{}`
			srv.Push(llmtest.Turn{
				Calls: []llm.ToolCall{
					{ID: "call_1", Name: "get_issue", Arguments: json.RawMessage(args1)},
					{ID: "call_2", Name: "list_projects", Arguments: json.RawMessage(args2)},
				},
				Stop: "tools",
			})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if len(resp.Message.Calls) != 2 {
				t.Fatalf("calls=%d: %+v", len(resp.Message.Calls), resp.Message.Calls)
			}
			if resp.Message.Calls[0].ID != "call_1" || resp.Message.Calls[0].Name != "get_issue" ||
				string(resp.Message.Calls[0].Arguments) != args1 {
				t.Fatalf("call 0: %+v", resp.Message.Calls[0])
			}
			if resp.Message.Calls[1].ID != "call_2" || resp.Message.Calls[1].Name != "list_projects" ||
				string(resp.Message.Calls[1].Arguments) != args2 {
				t.Fatalf("call 1: %+v", resp.Message.Calls[1])
			}
			if resp.Stop != "tools" {
				t.Fatalf("stop=%q", resp.Stop)
			}
		}},
		{"split fragments", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			args := `{"query":"alpha beta gamma","nested":{"x":[1,2,3]}}`
			srv.Push(llmtest.Turn{
				Text: []string{"a", "b", "c"},
				Calls: []llm.ToolCall{{
					ID:        "call_split",
					Name:      "search",
					Arguments: json.RawMessage(args),
				}},
				Stop: "tools",
			})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if resp.Message.Text != "abc" || len(resp.Message.Calls) != 1 ||
				string(resp.Message.Calls[0].Arguments) != args {
				t.Fatalf("resp=%+v", resp.Message)
			}
		}},
		{"unicode split across reads", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{
				Text: []string{"héllo 🌍", " 世界"},
				Stop: "end",
			})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if resp.Message.Text != "héllo 🌍 世界" {
				t.Fatalf("text=%q", resp.Message.Text)
			}
		}},
		{"tool results round trip", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Text: []string{"Done"}, Stop: "end"})
			req := llm.Request{
				Model: "test-model",
				Messages: []llm.Message{
					{Role: llm.RoleUser, Text: "Please check"},
					{Role: llm.RoleAssistant, Text: "Checking", Calls: []llm.ToolCall{
						{ID: "call_1", Name: "get_issue", Arguments: json.RawMessage(`{"id":"i1"}`)},
						{ID: "call_2", Name: "list_projects", Arguments: json.RawMessage(`{}`)},
					}},
					{Role: llm.RoleTool, Results: []llm.ToolResult{
						{CallID: "call_1", Content: `{"title":"Bug"}`},
						{CallID: "call_2", Content: "permission denied", IsError: true},
					}},
				},
			}
			resp, err := p.Stream(context.Background(), req, nil)
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if resp.Message.Text != "Done" {
				t.Fatalf("text=%q", resp.Message.Text)
			}
			requests := srv.Requests()
			if len(requests) != 1 {
				t.Fatalf("requests=%d", len(requests))
			}
			body := requests[0].Body
			rawMsgs, _ := body["messages"].([]any)
			if provider == "anthropic" {
				userToolMessages := 0
				var toolBlocks []map[string]any
				for _, raw := range rawMsgs {
					m, _ := raw.(map[string]any)
					if m["role"] != "user" {
						continue
					}
					blocks, _ := m["content"].([]any)
					var results []map[string]any
					for _, rb := range blocks {
						bm, _ := rb.(map[string]any)
						if bm["type"] == "tool_result" {
							results = append(results, bm)
						}
					}
					if len(results) > 0 {
						userToolMessages++
						toolBlocks = append(toolBlocks, results...)
					}
				}
				if userToolMessages != 1 || len(toolBlocks) != 2 {
					t.Fatalf("anthropic tool results: messages=%d blocks=%d", userToolMessages, len(toolBlocks))
				}
				if toolBlocks[0]["tool_use_id"] != "call_1" || toolBlocks[0]["content"] != `{"title":"Bug"}` ||
					toolBlocks[0]["is_error"] != nil {
					t.Fatalf("anthropic tool result 0: %+v", toolBlocks[0])
				}
				if toolBlocks[1]["tool_use_id"] != "call_2" || toolBlocks[1]["content"] != "permission denied" ||
					toolBlocks[1]["is_error"] != true {
					t.Fatalf("anthropic tool result 1: %+v", toolBlocks[1])
				}
			} else {
				var toolMsgs []map[string]any
				for _, raw := range rawMsgs {
					m, _ := raw.(map[string]any)
					if m["role"] == "tool" {
						toolMsgs = append(toolMsgs, m)
					}
				}
				if len(toolMsgs) != 2 {
					t.Fatalf("openai tool messages=%d", len(toolMsgs))
				}
				if toolMsgs[0]["tool_call_id"] != "call_1" || toolMsgs[0]["content"] != `{"title":"Bug"}` {
					t.Fatalf("openai tool message 0: %+v", toolMsgs[0])
				}
				if toolMsgs[1]["tool_call_id"] != "call_2" || toolMsgs[1]["content"] != "Error: permission denied" {
					t.Fatalf("openai tool message 1: %+v", toolMsgs[1])
				}
			}
		}},
		{"truncation", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Text: []string{"partial answer"}, Stop: "end", Truncate: true})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeBadResponse, false)
			assertSafeError(t, err, cfg)
			if resp.Message.Text != "partial answer" {
				t.Fatalf("partial text=%q", resp.Message.Text)
			}
		}},
		{"cancel", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Text: []string{"never"}, Stop: "end", Delay: 400 * time.Millisecond})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				time.Sleep(30 * time.Millisecond)
				cancel()
			}()
			_, err := p.Stream(ctx, simpleRequest("hi"), nil)
			if err != context.Canceled {
				t.Fatalf("got %v (%T), want context.Canceled", err, err)
			}
		}},
		{"401 auth", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Status: http.StatusUnauthorized})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeAuth, false)
			assertSafeError(t, err, cfg)
		}},
		{"429 rate limited", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Status: http.StatusTooManyRequests})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeRateLimited, true)
			assertSafeError(t, err, cfg)
		}},
		{"500 unavailable", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Status: http.StatusInternalServerError})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeUnavailable, true)
			assertSafeError(t, err, cfg)
		}},
		{"529 unavailable", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Status: 529})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeUnavailable, true)
			assertSafeError(t, err, cfg)
		}},
		{"redirects refused", func(t *testing.T, provider string) {
			p, srv, cfg := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Status: http.StatusFound})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeBadResponse, false)
			assertSafeError(t, err, cfg)
			if got := len(srv.Requests()); got != 1 {
				t.Fatalf("redirect was followed: %d requests", got)
			}
		}},
		{"key never in errors", func(t *testing.T, provider string) {
			const secret = "sk-test-secret-key-123456"
			p, srv, cfg := newProvider(t, provider, func(c *llm.Config) { c.APIKey = secret })
			srv.Push(llmtest.Turn{Status: http.StatusUnauthorized})
			_, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			requireErrorCode(t, err, llm.CodeAuth, false)
			assertSafeError(t, err, cfg)
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error contains key: %q", err.Error())
			}
		}},
		{"onText error stops", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Text: []string{"a", "b", "c"}, Stop: "end"})
			sentinel := errors.New("stop text")
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), func(string) error {
				return sentinel
			})
			if err != sentinel {
				t.Fatalf("got %v, want sentinel", err)
			}
			if resp.Message.Text != "a" {
				t.Fatalf("partial text=%q", resp.Message.Text)
			}
		}},
		{"base url trailing slash", func(t *testing.T, provider string) {
			p, srv, _ := newProvider(t, provider, func(c *llm.Config) {
				c.BaseURL = strings.TrimRight(c.BaseURL, "/") + "/"
			})
			srv.Push(llmtest.Turn{Text: []string{"ok"}, Stop: "end"})
			resp, err := p.Stream(context.Background(), simpleRequest("hi"), nil)
			if err != nil || resp.Message.Text != "ok" {
				t.Fatalf("resp=%+v err=%v", resp, err)
			}
		}},
	}

	for _, provider := range []string{"anthropic", "openai"} {
		for _, tc := range cases {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				tc.run(t, provider)
			})
		}
	}
}

func TestCheck(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai"} {
		t.Run(provider+"/ok", func(t *testing.T) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{
				Calls: []llm.ToolCall{{ID: "call_check", Name: "still_check", Arguments: json.RawMessage(`{}`)}},
				Stop:  "tools",
			})
			srv.Push(llmtest.Turn{Text: []string{"The connection works."}, Stop: "end"})
			if err := llm.Check(context.Background(), p, "test-model"); err != nil {
				t.Fatalf("Check: %v", err)
			}
			if got := len(srv.Requests()); got != 2 {
				t.Fatalf("requests=%d", got)
			}
		})
		t.Run(provider+"/tools unsupported", func(t *testing.T) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{Text: []string{"I cannot use tools."}, Stop: "end"})
			err := llm.Check(context.Background(), p, "test-model")
			requireErrorCode(t, err, llm.CodeBadResponse, false)
			if !strings.Contains(err.Error(), "tool") {
				t.Fatalf("error should mention tools: %q", err.Error())
			}
			if got := len(srv.Requests()); got != 1 {
				t.Fatalf("requests=%d", got)
			}
		})
		t.Run(provider+"/no answer after tool", func(t *testing.T) {
			p, srv, _ := newProvider(t, provider, nil)
			srv.Push(llmtest.Turn{
				Calls: []llm.ToolCall{{ID: "call_check", Name: "still_check", Arguments: json.RawMessage(`{}`)}},
				Stop:  "tools",
			})
			srv.Push(llmtest.Turn{Stop: "end"})
			err := llm.Check(context.Background(), p, "test-model")
			requireErrorCode(t, err, llm.CodeBadResponse, false)
		})
	}
}

func TestNoKeyHeaders(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai"} {
		t.Run(provider, func(t *testing.T) {
			p, srv, _ := newProvider(t, provider, func(c *llm.Config) { c.APIKey = "" })
			srv.Push(llmtest.Turn{Text: []string{"ok"}, Stop: "end"})
			if _, err := p.Stream(context.Background(), simpleRequest("hi"), nil); err != nil {
				t.Fatalf("Stream: %v", err)
			}
			headers := srv.Requests()[0].Headers
			if provider == "anthropic" {
				if headers.Get("x-api-key") != "" {
					t.Fatalf("unexpected x-api-key: %q", headers.Get("x-api-key"))
				}
				if headers.Get("anthropic-version") != "2023-06-01" {
					t.Fatalf("anthropic-version=%q", headers.Get("anthropic-version"))
				}
			} else if headers.Get("Authorization") != "" {
				t.Fatalf("unexpected Authorization: %q", headers.Get("Authorization"))
			}
		})
	}
}

func TestFromEnv(t *testing.T) {
	t.Run("empty provider", func(t *testing.T) {
		t.Setenv("STILL_AI_PROVIDER", "")
		t.Setenv("STILL_AI_MODELS", "bad,,models")
		cfg, err := llm.FromEnv()
		if err != nil || cfg != nil {
			t.Fatalf("cfg=%+v err=%v", cfg, err)
		}
	})
	t.Run("valid anthropic", func(t *testing.T) {
		t.Setenv("STILL_AI_PROVIDER", "anthropic")
		t.Setenv("STILL_AI_BASE_URL", "")
		t.Setenv("STILL_AI_API_KEY", " key ")
		t.Setenv("STILL_AI_MODELS", " model-a , model-b ")
		cfg, err := llm.FromEnv()
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if cfg.Provider != "anthropic" || cfg.BaseURL != "" || cfg.APIKey != "key" ||
			!reflect.DeepEqual(cfg.Models, []string{"model-a", "model-b"}) {
			t.Fatalf("cfg=%+v", cfg)
		}
	})
	t.Run("valid openai base", func(t *testing.T) {
		t.Setenv("STILL_AI_PROVIDER", "openai")
		t.Setenv("STILL_AI_BASE_URL", "http://localhost:8080/v1/")
		t.Setenv("STILL_AI_API_KEY", "")
		t.Setenv("STILL_AI_MODELS", "gpt-test")
		cfg, err := llm.FromEnv()
		if err != nil || cfg.BaseURL != "http://localhost:8080/v1/" || cfg.Models[0] != "gpt-test" {
			t.Fatalf("cfg=%+v err=%v", cfg, err)
		}
	})
	invalid := []struct {
		name, provider, base, models string
	}{
		{"unknown provider", "other", "", "m"},
		{"ftp url", "anthropic", "ftp://example.test", "m"},
		{"userinfo", "anthropic", "https://user:pass@example.test", "m"},
		{"query", "openai", "https://example.test/v1?x=1", "m"},
		{"empty query", "openai", "https://example.test/v1?", "m"},
		{"fragment", "openai", "https://example.test/v1#frag", "m"},
		{"no host", "anthropic", "https:///path", "m"},
		{"missing models", "anthropic", "", ""},
		{"empty model", "anthropic", "", "a,,b"},
		{"duplicate model", "anthropic", "", "a,a"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("STILL_AI_PROVIDER", tc.provider)
			t.Setenv("STILL_AI_BASE_URL", tc.base)
			t.Setenv("STILL_AI_API_KEY", "secret-value")
			t.Setenv("STILL_AI_MODELS", tc.models)
			_, err := llm.FromEnv()
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), "secret-value") ||
				(tc.base != "" && strings.Contains(err.Error(), tc.base)) {
				t.Fatalf("error leaked input: %q", err.Error())
			}
		})
	}
	t.Run("new validates provider", func(t *testing.T) {
		if _, err := llm.New(llm.Config{Provider: "other"}); err == nil {
			t.Fatal("expected error")
		}
		if _, err := llm.New(llm.Config{Provider: "openai", BaseURL: "ftp://example.test"}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestContextLengthAndBadRequest(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai"} {
		for _, tc := range []struct {
			name   string
			status int
			body   string
			code   string
		}{
			{"context too long", http.StatusBadRequest, `{"error":{"message":"maximum context length exceeded"}}`, llm.CodeContextTooLong},
			{"generic bad request", http.StatusBadRequest, `{"error":{"message":"invalid model"}}`, llm.CodeBadRequest},
			{"secret body not leaked", http.StatusBadRequest, `{"error":{"message":"bad secret-key-xyz"}}`, llm.CodeBadRequest},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer server.Close()
				base := server.URL
				if provider == "openai" {
					base += "/v1"
				}
				p, err := llm.New(llm.Config{Provider: provider, BaseURL: base, APIKey: "secret-key-xyz"})
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				_, err = p.Stream(context.Background(), simpleRequest("hi"), nil)
				le := requireErrorCode(t, err, tc.code, false)
				if strings.Contains(le.Message, "secret-key-xyz") || strings.Contains(le.Message, server.URL) {
					t.Fatalf("leaked upstream detail: %q", le.Message)
				}
			})
		}
	}
}

func TestRedirectAcrossHostsRefused(t *testing.T) {
	var targetHits atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/stolen", http.StatusFound)
	}))
	defer redirector.Close()
	for _, provider := range []string{"anthropic", "openai"} {
		base := redirector.URL
		if provider == "openai" {
			base += "/v1"
		}
		p, err := llm.New(llm.Config{Provider: provider, BaseURL: base, APIKey: "redirect-secret"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, err = p.Stream(context.Background(), simpleRequest("hi"), nil)
		requireErrorCode(t, err, llm.CodeBadResponse, false)
		if strings.Contains(err.Error(), "redirect-secret") || strings.Contains(err.Error(), redirector.URL) {
			t.Fatalf("leaked detail: %q", err.Error())
		}
	}
	if got := targetHits.Load(); got != 0 {
		t.Fatalf("redirect target was contacted %d times", got)
	}
}
