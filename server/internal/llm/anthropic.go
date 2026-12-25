package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

type anthropicProvider struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

func (p *anthropicProvider) Name() string { return "anthropic" }

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    string             `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []anthropicTool    `json:"tools,omitempty"`
	Stream    bool               `json:"stream"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type anthropicToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

type anthropicThinkingBlock struct {
	Type      string `json:"type"`
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
}

func buildAnthropicMessages(req Request) ([]anthropicMessage, error) {
	var out []anthropicMessage
	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		switch m.Role {
		case RoleUser:
			var blocks []any
			if m.Text != "" {
				blocks = append(blocks, anthropicTextBlock{Type: "text", Text: m.Text})
			}
			if len(blocks) > 0 {
				out = append(out, anthropicMessage{Role: "user", Content: blocks})
			}
		case RoleAssistant:
			var blocks []any
			if len(m.Opaque) > 0 {
				var opaque []json.RawMessage
				if err := json.Unmarshal(m.Opaque, &opaque); err != nil {
					return nil, newError(CodeBadRequest)
				}
				for _, raw := range opaque {
					blocks = append(blocks, raw)
				}
			}
			if m.Text != "" {
				blocks = append(blocks, anthropicTextBlock{Type: "text", Text: m.Text})
			}
			for _, call := range m.Calls {
				if call.Name == "" {
					return nil, newError(CodeBadRequest)
				}
				args, ok := normalizeArguments(call.Arguments)
				if !ok {
					return nil, newError(CodeBadRequest)
				}
				blocks = append(blocks, anthropicToolUseBlock{
					Type:  "tool_use",
					ID:    call.ID,
					Name:  call.Name,
					Input: args,
				})
			}
			if len(blocks) > 0 {
				out = append(out, anthropicMessage{Role: "assistant", Content: blocks})
			}
		case RoleTool:
			var blocks []any
			for i < len(req.Messages) && req.Messages[i].Role == RoleTool {
				for _, result := range req.Messages[i].Results {
					blocks = append(blocks, anthropicToolResultBlock{
						Type:      "tool_result",
						ToolUseID: result.CallID,
						Content:   result.Content,
						IsError:   result.IsError,
					})
				}
				i++
			}
			i--
			if len(blocks) > 0 {
				out = append(out, anthropicMessage{Role: "user", Content: blocks})
			}
		default:
			return nil, newError(CodeBadRequest)
		}
	}
	return out, nil
}

func (p *anthropicProvider) requestBody(req Request) ([]byte, error) {
	messages, err := buildAnthropicMessages(req)
	if err != nil {
		return nil, err
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	body := anthropicRequest{
		Model:     req.Model,
		MaxTokens: maxTokens,
		System:    req.System,
		Messages:  messages,
		Stream:    true,
	}
	for _, tool := range req.Tools {
		schema := normalizeSchema(tool.Schema)
		body.Tools = append(body.Tools, anthropicTool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: schema,
		})
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, newError(CodeBadRequest)
	}
	return data, nil
}

func (p *anthropicProvider) newRequest(ctx context.Context, req Request) (*http.Request, error) {
	data, err := p.requestBody(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/messages", bytes.NewReader(data))
	if err != nil {
		return nil, newError(CodeBadRequest)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	if p.apiKey != "" {
		httpReq.Header.Set("x-api-key", p.apiKey)
	}
	return httpReq, nil
}

func (p *anthropicProvider) Stream(ctx context.Context, req Request, onText func(string) error) (Response, error) {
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

type anthropicUsage struct {
	InputTokens              *int64 `json:"input_tokens"`
	OutputTokens             *int64 `json:"output_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
}

type anthropicStartBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
}

type anthropicDelta struct {
	Type        string  `json:"type"`
	Text        string  `json:"text"`
	PartialJSON string  `json:"partial_json"`
	Thinking    string  `json:"thinking"`
	Signature   string  `json:"signature"`
	StopReason  *string `json:"stop_reason"`
}

type anthropicWireEvent struct {
	Type    string `json:"type"`
	Index   *int   `json:"index"`
	Message *struct {
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	ContentBlock json.RawMessage `json:"content_block"`
	Delta        json.RawMessage `json:"delta"`
	StopReason   *string         `json:"stop_reason"`
	Usage        *anthropicUsage `json:"usage"`
	Error        *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicBlock struct {
	index      int
	kind       string
	id         string
	name       string
	startInput json.RawMessage
	args       strings.Builder
	thinking   strings.Builder
	signature  strings.Builder
	redacted   json.RawMessage
	stopped    bool
}

func applyAnthropicUsage(resp *Response, u *anthropicUsage, delta bool) {
	if u == nil {
		return
	}
	var input int64
	anyInput := false
	if u.InputTokens != nil {
		input += *u.InputTokens
		anyInput = true
	}
	if u.CacheCreationInputTokens != nil {
		input += *u.CacheCreationInputTokens
		anyInput = true
	}
	if u.CacheReadInputTokens != nil {
		input += *u.CacheReadInputTokens
		anyInput = true
	}
	if anyInput && (!delta || resp.Usage.Input == 0) {
		resp.Usage.Input = input
	}
	if u.OutputTokens != nil {
		resp.Usage.Output = *u.OutputTokens
	}
}

func (p *anthropicProvider) readStream(ctx context.Context, st *sseStream, onText func(string) error) (Response, error) {
	resp := Response{Message: Message{Role: RoleAssistant}}
	blocks := make(map[int]*anthropicBlock)
	stopReason := ""
	completed := false

	for {
		ev, err := st.nextEvent()
		if err != nil {
			if ctx.Err() != nil {
				return partialAnthropic(resp, blocks), ctx.Err()
			}
			e := st.streamError(err)
			return partialAnthropic(resp, blocks), e
		}
		if strings.TrimSpace(ev.data) == "" {
			if ev.name == "message_stop" {
				completed = true
				break
			}
			continue
		}
		var wire anthropicWireEvent
		if err := json.Unmarshal([]byte(ev.data), &wire); err != nil {
			return partialAnthropic(resp, blocks), newError(CodeBadResponse)
		}
		eventType := wire.Type
		if eventType == "" {
			eventType = ev.name
		}
		switch eventType {
		case "message_start":
			if wire.Message != nil {
				applyAnthropicUsage(&resp, wire.Message.Usage, false)
			}
		case "content_block_start":
			idx := 0
			if wire.Index != nil {
				idx = *wire.Index
			} else {
				idx = len(blocks)
			}
			var start anthropicStartBlock
			if len(wire.ContentBlock) == 0 || json.Unmarshal(wire.ContentBlock, &start) != nil {
				return partialAnthropic(resp, blocks), newError(CodeBadResponse)
			}
			b := &anthropicBlock{index: idx, kind: start.Type, id: start.ID, name: start.Name}
			switch start.Type {
			case "text":
				if start.Text != "" {
					resp.Message.Text += start.Text
					if err := onText(start.Text); err != nil {
						return partialAnthropic(resp, blocks), err
					}
				}
			case "tool_use":
				b.startInput = append(json.RawMessage(nil), start.Input...)
			case "thinking":
				b.thinking.WriteString(start.Thinking)
				b.signature.WriteString(start.Signature)
			case "redacted_thinking":
				b.redacted = append(json.RawMessage(nil), wire.ContentBlock...)
			}
			blocks[idx] = b
		case "content_block_delta":
			var delta anthropicDelta
			if err := json.Unmarshal(wire.Delta, &delta); err != nil {
				return partialAnthropic(resp, blocks), newError(CodeBadResponse)
			}
			idx := 0
			if wire.Index != nil {
				idx = *wire.Index
			}
			switch delta.Type {
			case "text_delta":
				if delta.Text != "" {
					resp.Message.Text += delta.Text
					if err := onText(delta.Text); err != nil {
						return partialAnthropic(resp, blocks), err
					}
				}
			case "input_json_delta":
				b := blocks[idx]
				if b == nil {
					b = &anthropicBlock{index: idx, kind: "tool_use"}
					blocks[idx] = b
				}
				b.args.WriteString(delta.PartialJSON)
			case "thinking_delta":
				b := blocks[idx]
				if b == nil {
					b = &anthropicBlock{index: idx, kind: "thinking"}
					blocks[idx] = b
				}
				b.thinking.WriteString(delta.Thinking)
			case "signature_delta":
				if b := blocks[idx]; b != nil {
					b.signature.WriteString(delta.Signature)
				}
			}
		case "content_block_stop":
			idx := 0
			if wire.Index != nil {
				idx = *wire.Index
			}
			if b := blocks[idx]; b != nil {
				b.stopped = true
			}
		case "message_delta":
			var delta anthropicDelta
			if len(wire.Delta) > 0 {
				if err := json.Unmarshal(wire.Delta, &delta); err != nil {
					return partialAnthropic(resp, blocks), newError(CodeBadResponse)
				}
			}
			if delta.StopReason != nil && *delta.StopReason != "" {
				stopReason = *delta.StopReason
			} else if wire.StopReason != nil && *wire.StopReason != "" {
				stopReason = *wire.StopReason
			}
			applyAnthropicUsage(&resp, wire.Usage, true)
		case "message_stop":
			completed = true
		case "ping":
		case "error":
			kind, msg := "", ""
			if wire.Error != nil {
				kind, msg = wire.Error.Type, wire.Error.Message
			}
			return partialAnthropic(resp, blocks), mapWireError(kind, "", msg)
		default:
		}
		if completed {
			break
		}
	}

	calls, opaque, bad := collectAnthropicBlocks(blocks, true)
	resp.Message.Calls = calls
	resp.Message.Opaque = opaque
	resp.Stop = mapStopReason(stopReason, len(calls) > 0)
	if bad {
		return resp, newError(CodeBadResponse)
	}
	return resp, nil
}

func partialAnthropic(resp Response, blocks map[int]*anthropicBlock) Response {
	calls, opaque, _ := collectAnthropicBlocks(blocks, false)
	resp.Message.Role = RoleAssistant
	resp.Message.Calls = calls
	resp.Message.Opaque = opaque
	return resp
}

func collectAnthropicBlocks(blocks map[int]*anthropicBlock, includeUnstopped bool) ([]ToolCall, json.RawMessage, bool) {
	indices := make([]int, 0, len(blocks))
	for idx := range blocks {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	var calls []ToolCall
	var opaque []json.RawMessage
	bad := false
	for _, idx := range indices {
		b := blocks[idx]
		if !b.stopped && !includeUnstopped {
			continue
		}
		switch b.kind {
		case "tool_use":
			rawText := strings.TrimSpace(b.args.String())
			if rawText == "" {
				rawText = strings.TrimSpace(string(b.startInput))
			}
			args, ok := normalizeArguments(json.RawMessage(rawText))
			if !ok || b.id == "" || b.name == "" {
				bad = true
				continue
			}
			calls = append(calls, ToolCall{ID: b.id, Name: b.name, Arguments: args})
		case "thinking":
			data, err := json.Marshal(anthropicThinkingBlock{
				Type:      "thinking",
				Thinking:  b.thinking.String(),
				Signature: b.signature.String(),
			})
			if err != nil {
				bad = true
				continue
			}
			opaque = append(opaque, data)
		case "redacted_thinking":
			if len(b.redacted) > 0 {
				opaque = append(opaque, append(json.RawMessage(nil), b.redacted...))
			}
		}
	}
	var opaqueJSON json.RawMessage
	if len(opaque) > 0 {
		if data, err := json.Marshal(opaque); err == nil {
			opaqueJSON = data
		}
	}
	return calls, opaqueJSON, bad
}
