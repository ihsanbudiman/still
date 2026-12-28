package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"still/internal/agents"
	"still/internal/api"
)

// piPackage is installed unless the machine's template has this very version. It
// is fixed because feedPi and run.sh depend on the events it writes.
const piPackage = "@earendil-works/pi-coding-agent@1.11.0"

// piProvider is what models.json calls the agent's provider. Pi has settings and
// models of its own for many companies, so this must be a name it does not know.
const piProvider = "still"

// piModels is Pi's models.json: the agent's provider with one model and its
// prices. Pi runs a name it does not know at the price of another model, so
// there must be no other model to choose from. The file names the variable with
// the key's placeholder and never contains a key.
func piModels(s agents.Settings) (string, error) {
	type cost struct {
		Input      float64 `json:"input"`
		Output     float64 `json:"output"`
		CacheRead  float64 `json:"cacheRead"`
		CacheWrite float64 `json:"cacheWrite"`
	}
	type model struct {
		ID            string   `json:"id"`
		Reasoning     bool     `json:"reasoning"`
		Input         []string `json:"input"`
		Cost          cost     `json:"cost"`
		ContextWindow int      `json:"contextWindow,omitempty"`
		MaxTokens     int      `json:"maxTokens,omitempty"`
	}
	type provider struct {
		BaseURL    string            `json:"baseUrl"`
		API        api.AgentProtocol `json:"api"`
		APIKey     string            `json:"apiKey"`
		AuthHeader bool              `json:"authHeader,omitempty"`
		Compat     map[string]bool   `json:"compat"`
		Models     []model           `json:"models"`
	}
	e := s.Endpoint
	if e == nil || e.Model == nil {
		return "", errors.New("the session has no provider or model")
	}
	or := func(price *float64) float64 {
		if price == nil {
			return e.Model.InputPrice // Too high rather than free.
		}
		return *price
	}
	m := model{ID: e.Model.Id, Reasoning: e.Model.Thinking, Input: []string{"text"},
		Cost: cost{Input: e.Model.InputPrice, Output: e.Model.OutputPrice, CacheRead: or(e.Model.CacheReadPrice), CacheWrite: or(e.Model.CacheWritePrice)}}
	if e.Model.Images {
		m.Input = append(m.Input, "image")
	}
	if e.Model.ContextWindow != nil {
		m.ContextWindow = *e.Model.ContextWindow
	}
	if e.Model.MaxTokens != nil {
		m.MaxTokens = *e.Model.MaxTokens
	}
	p := provider{BaseURL: e.BaseURL, API: e.Protocol, APIKey: "$" + s.KeyName, AuthHeader: e.BearerAuth, Models: []model{m}}
	// Leave out optional fields that only the protocol's own company is sure to
	// accept. Other services may refuse a request that has them.
	if e.Protocol == api.AgentProtocolAnthropic {
		p.Compat = map[string]bool{"forceAdaptiveThinking": e.Model.Thinking, "supportsCacheControlOnTools": false,
			"supportsEagerToolInputStreaming": false, "supportsLongCacheRetention": false}
	} else {
		p.Compat = map[string]bool{"supportsLongCacheRetention": false, "supportsStore": false}
	}
	data, err := json.Marshal(map[string]any{"providers": map[string]provider{piProvider: p}})
	return string(data), err
}

// piEvent is one line of pi --mode json. Like Claude Code's events, nothing in
// it is trusted. run.sh leaves out what is not read here and shortens the rest,
// so a field that is new here must be kept there, too. message_update is left
// out: message_end repeats its text whole and has the final usage, so reading
// both would count twice.
type piEvent struct {
	Type    string `json:"type"`
	Message struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		Usage      piUsage         `json:"usage"`
		StopReason string          `json:"stopReason"`
		Error      string          `json:"errorMessage"`
	} `json:"message"`
	Tool string          `json:"toolName"`
	Args json.RawMessage `json:"args"`
	// Pi asks the model for a summary when the context is full. That costs, too.
	Result *struct {
		Usage piUsage `json:"usage"`
	} `json:"result"`
	Aborted bool `json:"aborted"`
}

type piUsage struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Cost       struct {
		Total float64 `json:"total"`
	} `json:"cost"`
}

const maxCostUSD = 1e6

// known tells whether the provider said what an answer cost. Every answer has
// tokens, and every model has a price above zero.
func (u piUsage) known() bool {
	return max(u.Input, 0)+max(u.Output, 0)+max(u.CacheRead, 0)+max(u.CacheWrite, 0) > 0 && u.Cost.Total > 0
}

// spend adds one answer. Pi reports each on its own, not a running total.
func (p *progress) spend(u piUsage) {
	tokens := func(n float64) int64 { return int64(min(max(n, 0), 1e12)) }
	p.in = bounded(p.in + tokens(u.Input) + tokens(u.CacheRead) + tokens(u.CacheWrite))
	p.out = bounded(p.out + tokens(u.Output))
	p.outcome.CostUSD = min(p.outcome.CostUSD+min(max(u.Cost.Total, 0), maxCostUSD), maxCostUSD)
}

func (p *progress) feedPi(lines []byte) {
	for line := range bytes.Lines(lines) {
		var e piEvent
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "message_end":
			if e.Message.Role != "assistant" {
				continue
			}
			p.spend(e.Message.Usage)
			text := piText(e.Message.Content)
			if text != "" {
				p.text = text
			}
			// Pi tries again after some errors, so only the last answer counts.
			stop := e.Message.StopReason
			failed := e.Message.Error != "" || stop != "stop" && stop != "toolUse"
			if !failed && text != "" {
				p.worked = true
			}
			// A failed try may cost nothing. A cut-off (length) answer is still paid,
			// so only errors and aborts are exempt from the cost check.
			exempt := e.Message.Error != "" || stop == "error" || stop == "aborted"
			p.outcome = outcome{Text: text, Err: failed, CostUSD: p.outcome.CostUSD,
				CostUnknown: p.outcome.CostUnknown || !exempt && !e.Message.Usage.known(), reported: stop == "stop" && !failed,
				detail: clip(e.Message.Error, stderrText)}
		case "compaction_end":
			if e.Result != nil {
				p.spend(e.Result.Usage)
				if !e.Result.Usage.known() {
					p.outcome.CostUnknown = true
				}
			}
		case "tool_execution_start":
			p.piTool(e.Tool, e.Args)
		case "agent_settled":
			p.outcome.reported = true
			p.outcome.Err = p.outcome.Err || e.Aborted
		}
	}
}

func piText(content json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if text := strings.TrimSpace(b.Text); b.Type == "text" && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (p *progress) piTool(name string, args json.RawMessage) {
	p.worked = true
	switch name {
	case "bash":
		p.commands++
	case "read", "grep", "find", "ls":
		p.read++
	case "edit", "write":
		var in struct {
			Path string `json:"path"`
		}
		// A model may send anything here. The name of the file is only for show.
		if json.Unmarshal(args, &in) != nil || in.Path == "" {
			p.other++
			return
		}
		p.edit(in.Path)
	default:
		p.other++
	}
}
