// Package llm defines the provider-neutral model contract and its HTTP adapters.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ToolResult struct {
	CallID  string `json:"callId"`
	Content string `json:"content"`
	IsError bool   `json:"isError,omitempty"`
}

type Message struct {
	Role    Role            `json:"role"`
	Text    string          `json:"text,omitempty"`
	Calls   []ToolCall      `json:"calls,omitempty"`
	Results []ToolResult    `json:"results,omitempty"`
	Opaque  json.RawMessage `json:"opaque,omitempty"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

type Usage struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
}

type Request struct {
	Model     string    `json:"model"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	Tools     []Tool    `json:"tools,omitempty"`
	MaxTokens int       `json:"maxTokens,omitempty"`
}

type Response struct {
	Message Message `json:"message"`
	Stop    string  `json:"stop"`
	Usage   Usage   `json:"usage"`
}

type Provider interface {
	Name() string
	Stream(ctx context.Context, req Request, onText func(string) error) (Response, error)
}

type Config struct {
	Provider string   `json:"provider"`
	BaseURL  string   `json:"baseUrl"`
	APIKey   string   `json:"-"`
	Models   []string `json:"models"`
}

const (
	CodeAuth            = "auth"
	CodeRateLimited     = "rate_limited"
	CodeUnavailable     = "unavailable"
	CodeBadRequest      = "bad_request"
	CodeContextTooLong  = "context_too_long"
	CodeBadResponse     = "bad_response"
	anthropicDefaultURL = "https://api.anthropic.com"
	openAIBaseURL       = "https://api.openai.com/v1"
)

// Error carries a safe user-facing sentence; upstream bodies, URLs and keys
// never enter it.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *Error) Error() string { return e.Message }

func newError(code string) *Error {
	switch code {
	case CodeAuth:
		return &Error{Code: code, Message: "The AI provider rejected the server's credentials."}
	case CodeRateLimited:
		return &Error{Code: code, Message: "The AI provider is busy. Try again shortly.", Retryable: true}
	case CodeUnavailable:
		return &Error{Code: code, Message: "The AI provider is unavailable. Try again shortly.", Retryable: true}
	case CodeContextTooLong:
		return &Error{Code: code, Message: "This conversation is too long for the selected model."}
	case CodeBadRequest:
		return &Error{Code: code, Message: "The AI provider rejected the request."}
	default:
		return &Error{Code: CodeBadResponse, Message: "The AI provider returned an invalid response."}
	}
}

func FromEnv() (*Config, error) {
	provider := strings.TrimSpace(os.Getenv("STILL_AI_PROVIDER"))
	if provider == "" {
		return nil, nil
	}
	if provider != "anthropic" && provider != "openai" {
		return nil, fmt.Errorf("STILL_AI_PROVIDER must be anthropic or openai")
	}
	baseURL := strings.TrimSpace(os.Getenv("STILL_AI_BASE_URL"))
	if baseURL != "" {
		if err := ValidateBaseURL(baseURL); err != nil {
			return nil, fmt.Errorf("STILL_AI_BASE_URL %w", err)
		}
	}
	rawModels := os.Getenv("STILL_AI_MODELS")
	var models []string
	seen := make(map[string]bool)
	if rawModels != "" {
		for _, part := range strings.Split(rawModels, ",") {
			model := strings.TrimSpace(part)
			if model == "" {
				return nil, fmt.Errorf("STILL_AI_MODELS contains an empty model")
			}
			if seen[model] {
				return nil, fmt.Errorf("STILL_AI_MODELS contains duplicate models")
			}
			seen[model] = true
			models = append(models, model)
		}
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("STILL_AI_MODELS must contain at least one model")
	}
	return &Config{
		Provider: provider,
		BaseURL:  baseURL,
		APIKey:   strings.TrimSpace(os.Getenv("STILL_AI_API_KEY")),
		Models:   models,
	}, nil
}

// ValidateBaseURL checks that raw is an http or https URL with a host and
// without credentials, query, fragment or control characters.
func ValidateBaseURL(raw string) error {
	if strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("must be an http or https URL without credentials, query or fragment")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("must be an http or https URL without credentials, query or fragment")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" ||
		strings.Contains(raw, "#") {
		return errors.New("must be an http or https URL without credentials, query or fragment")
	}
	return nil
}

func New(cfg Config) (Provider, error) {
	var defaultBase string
	switch cfg.Provider {
	case "anthropic":
		defaultBase = anthropicDefaultURL
	case "openai":
		defaultBase = openAIBaseURL
	default:
		return nil, fmt.Errorf("unsupported AI provider")
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = defaultBase
	}
	if err := ValidateBaseURL(base); err != nil {
		return nil, fmt.Errorf("STILL_AI_BASE_URL %w", err)
	}
	base = strings.TrimRight(base, "/")
	client := newHTTPClient()
	switch cfg.Provider {
	case "anthropic":
		return &anthropicProvider{baseURL: base, apiKey: cfg.APIKey, client: client}, nil
	default:
		return &openAIProvider{baseURL: base, apiKey: cfg.APIKey, client: client}, nil
	}
}

var checkSchema = json.RawMessage(`{"type":"object","properties":{}}`)

// Check proves that streaming, tool calls and tool results all work for model.
func Check(ctx context.Context, p Provider, model string) error {
	if p == nil {
		return newError(CodeBadRequest)
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return newError(CodeBadRequest)
	}
	const toolName = "still_check"
	system := "You are checking an API connection. Call the provided tool once when asked, then answer briefly."
	req := Request{
		Model:     model,
		System:    system,
		MaxTokens: 2048, // Reasoning models spend some before they answer.
		Tools: []Tool{{
			Name:        toolName,
			Description: "Confirm that the connection works. Call this tool once.",
			Schema:      checkSchema,
		}},
		Messages: []Message{{
			Role: RoleUser,
			Text: "Call the still_check tool now to confirm the connection works.",
		}},
	}
	resp, err := p.Stream(ctx, req, func(string) error { return nil })
	if err != nil {
		return err
	}
	var call *ToolCall
	for i := range resp.Message.Calls {
		if resp.Message.Calls[i].Name == toolName {
			call = &resp.Message.Calls[i]
			break
		}
	}
	if call == nil {
		return &Error{Code: CodeBadResponse, Message: "The model did not use tools. Choose a model that supports tool use."}
	}
	if call.ID == "" {
		call.ID = "still_check_call"
	}
	assistant := resp.Message
	assistant.Role = RoleAssistant
	req.Messages = []Message{
		req.Messages[0],
		assistant,
		{
			Role:    RoleTool,
			Results: []ToolResult{{CallID: call.ID, Content: `{"ok":true}`}},
		},
	}
	// Keep the tools: some gateways reject a tool history without them.
	var gotText bool
	resp2, err := p.Stream(ctx, req, func(s string) error {
		if s != "" {
			gotText = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !gotText && strings.TrimSpace(resp2.Message.Text) == "" {
		return &Error{Code: CodeBadResponse, Message: "The model did not answer after a tool result. Choose a model that supports tool use."}
	}
	return nil
}

// AsError returns the safe provider error behind err, if any.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
