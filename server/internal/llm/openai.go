package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type openAIProvider struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

func (p *openAIProvider) Name() string { return "openai" }

type openAIRequest struct {
	Model               string              `json:"model"`
	Messages            []openAIMessage     `json:"messages"`
	Tools               []openAITool        `json:"tools,omitempty"`
	Stream              bool                `json:"stream"`
	StreamOptions       openAIStreamOptions `json:"stream_options"`
	MaxTokens           *int                `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int                `json:"max_completion_tokens,omitempty"`
}

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAITool struct {
	Type     string            `json:"type"`
	Function openAIFunctionDef `json:"function"`
}

type openAIFunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

func buildOpenAIMessages(req Request) ([]openAIMessage, error) {
	var out []openAIMessage
	if req.System != "" {
		system := req.System
		out = append(out, openAIMessage{Role: "system", Content: &system})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			text := m.Text
			out = append(out, openAIMessage{Role: "user", Content: &text})
		case RoleAssistant:
			var content *string
			if m.Text != "" {
				text := m.Text
				content = &text
			} else if len(m.Calls) == 0 {
				empty := ""
				content = &empty
			}
			var calls []openAIToolCall
			for _, call := range m.Calls {
				if call.Name == "" {
					return nil, newError(CodeBadRequest)
				}
				args, ok := normalizeArguments(call.Arguments)
				if !ok {
					return nil, newError(CodeBadRequest)
				}
				calls = append(calls, openAIToolCall{
					ID:   call.ID,
					Type: "function",
					Function: openAIFunctionCall{
						Name:      call.Name,
						Arguments: string(args),
					},
				})
			}
			out = append(out, openAIMessage{Role: "assistant", Content: content, ToolCalls: calls})
		case RoleTool:
			for _, result := range m.Results {
				text := result.Content
				if result.IsError {
					text = "Error: " + text
				}
				out = append(out, openAIMessage{
					Role:       "tool",
					Content:    &text,
					ToolCallID: result.CallID,
				})
			}
		default:
			return nil, newError(CodeBadRequest)
		}
	}
	return out, nil
}

func (p *openAIProvider) usesCompletionTokens() bool {
	u, err := url.Parse(p.baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.openai.com")
}

func (p *openAIProvider) requestBody(req Request) ([]byte, error) {
	messages, err := buildOpenAIMessages(req)
	if err != nil {
		return nil, err
	}
	body := openAIRequest{
		Model:         req.Model,
		Messages:      messages,
		Stream:        true,
		StreamOptions: openAIStreamOptions{IncludeUsage: true},
	}
	if req.MaxTokens > 0 {
		maxTokens := req.MaxTokens
		if p.usesCompletionTokens() {
			body.MaxCompletionTokens = &maxTokens
		} else {
			body.MaxTokens = &maxTokens
		}
	}
	for _, tool := range req.Tools {
		body.Tools = append(body.Tools, openAITool{
			Type: "function",
			Function: openAIFunctionDef{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  normalizeSchema(tool.Schema),
			},
		})
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, newError(CodeBadRequest)
	}
	return data, nil
}

func (p *openAIProvider) newRequest(ctx context.Context, req Request) (*http.Request, error) {
	data, err := p.requestBody(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, newError(CodeBadRequest)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	return httpReq, nil
}

func (p *openAIProvider) Stream(ctx context.Context, req Request, onText func(string) error) (Response, error) {
	if onText == nil {
		onText = func(string) error { return nil }
	}
	httpReq, err := p.newRequest(ctx, req)
	if err != nil {
		return Response{}, err
	}
	_, st, err := openStream(ctx, p.client, httpReq)
	if err != nil {
		return Response{}, err
	}
	defer st.close()
	return p.readStream(ctx, st, onText)
}

type openAIUsage struct {
	PromptTokens     *int64 `json:"prompt_tokens"`
	CompletionTokens *int64 `json:"completion_tokens"`
	InputTokens      *int64 `json:"input_tokens"`
	OutputTokens     *int64 `json:"output_tokens"`
}

type openAIChunk struct {
	Choices []openAIChoice  `json:"choices"`
	Usage   *openAIUsage    `json:"usage"`
	Error   json.RawMessage `json:"error"`
}

type openAIChoice struct {
	Index        int         `json:"index"`
	Delta        openAIDelta `json:"delta"`
	FinishReason *string     `json:"finish_reason"`
}

type openAIDelta struct {
	Role      string                `json:"role"`
	Content   *string               `json:"content"`
	ToolCalls []openAIToolCallDelta `json:"tool_calls"`
}

type openAIToolCallDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIToolAccum struct {
	id   string
	name string
	args strings.Builder
}

func applyOpenAIUsage(resp *Response, u *openAIUsage) {
	if u == nil {
		return
	}
	if u.PromptTokens != nil {
		resp.Usage.Input = *u.PromptTokens
	} else if u.InputTokens != nil {
		resp.Usage.Input = *u.InputTokens
	}
	if u.CompletionTokens != nil {
		resp.Usage.Output = *u.CompletionTokens
	} else if u.OutputTokens != nil {
		resp.Usage.Output = *u.OutputTokens
	}
}

func openAIWireError(raw json.RawMessage) *Error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var obj struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	}
	typ, code, msg := "", "", ""
	if err := json.Unmarshal(raw, &obj); err == nil {
		typ, msg = obj.Type, obj.Message
		switch v := obj.Code.(type) {
		case string:
			code = v
		case float64:
			code = strconv.FormatInt(int64(v), 10)
		}
	} else {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			msg = s
		}
	}
	return mapWireError(typ, code, msg)
}

func pickOpenAIChoice(choices []openAIChoice) *openAIChoice {
	if len(choices) == 0 {
		return nil
	}
	for i := range choices {
		if choices[i].Index == 0 {
			return &choices[i]
		}
	}
	return &choices[0]
}

func (p *openAIProvider) readStream(ctx context.Context, st *sseStream, onText func(string) error) (Response, error) {
	resp := Response{Message: Message{Role: RoleAssistant}}
	accs := make(map[int]*openAIToolAccum)
	finishReason := ""
	done := false

	for {
		ev, err := st.nextEvent()
		if err != nil {
			if ctx.Err() != nil {
				return partialOpenAI(resp), ctx.Err()
			}
			return partialOpenAI(resp), st.streamError(err)
		}
		data := strings.TrimSpace(ev.data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			done = true
			break
		}
		var chunk openAIChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return partialOpenAI(resp), newError(CodeBadResponse)
		}
		if len(chunk.Error) > 0 {
			if wireErr := openAIWireError(chunk.Error); wireErr != nil {
				return partialOpenAI(resp), wireErr
			}
		}
		applyOpenAIUsage(&resp, chunk.Usage)
		choice := pickOpenAIChoice(chunk.Choices)
		if choice == nil {
			continue
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			finishReason = *choice.FinishReason
		}
		if choice.Delta.Content != nil && *choice.Delta.Content != "" {
			resp.Message.Text += *choice.Delta.Content
			if err := onText(*choice.Delta.Content); err != nil {
				return partialOpenAI(resp), err
			}
		}
		for _, tc := range choice.Delta.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
			acc := accs[idx]
			if acc == nil {
				acc = &openAIToolAccum{}
				accs[idx] = acc
			}
			if tc.ID != "" && acc.id == "" {
				acc.id = tc.ID
			}
			if name := tc.Function.Name; name != "" {
				if acc.name == "" {
					acc.name = name
				} else if acc.name != name && !strings.HasSuffix(acc.name, name) {
					acc.name += name
				}
			}
			acc.args.WriteString(tc.Function.Arguments)
		}
	}
	if !done {
		return partialOpenAI(resp), newError(CodeBadResponse)
	}

	calls, bad := collectOpenAICalls(accs)
	resp.Message.Calls = calls
	resp.Stop = mapStopReason(finishReason, len(calls) > 0)
	if bad {
		return resp, newError(CodeBadResponse)
	}
	return resp, nil
}

func partialOpenAI(resp Response) Response {
	resp.Message.Role = RoleAssistant
	return resp
}

func collectOpenAICalls(accs map[int]*openAIToolAccum) ([]ToolCall, bool) {
	indices := make([]int, 0, len(accs))
	for idx := range accs {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	var calls []ToolCall
	bad := false
	for _, idx := range indices {
		acc := accs[idx]
		args, ok := normalizeArguments(json.RawMessage(strings.TrimSpace(acc.args.String())))
		if !ok || acc.id == "" || acc.name == "" {
			bad = true
			continue
		}
		calls = append(calls, ToolCall{ID: acc.id, Name: acc.name, Arguments: args})
	}
	return calls, bad
}
