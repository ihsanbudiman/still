package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"still/internal/agents"
)

// Claude Code writes one JSON event a line with --output-format stream-json.
// The agent can write to that file too, so nothing in it is trusted: text is
// shortened and numbers are bounded.
type claudeEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	// Set on the work of a subagent.
	Parent  *string `json:"parent_tool_use_id"`
	Message struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
		Usage   claudeUsage     `json:"usage"`
	} `json:"message"`
	Result  string      `json:"result"`
	IsError bool        `json:"is_error"`
	CostUSD float64     `json:"total_cost_usd"`
	Usage   claudeUsage `json:"usage"`
}

type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

func bounded(n int64) int64 { return min(max(n, 0), 1e12) }

func (u claudeUsage) tokens() (in, out int64) {
	return bounded(u.Input) + bounded(u.CacheWrite) + bounded(u.CacheRead), bounded(u.Output)
}

// outcome is the last event of a run.
type outcome struct {
	Text    string
	Err     bool
	Budget  bool
	CostUSD float64
	// CostUnknown means that an answer came without its tokens or cost, so
	// CostUSD is too low.
	CostUnknown bool
	in, out     int64
	reported    bool
	// detail is an upstream error. It is only for the log, and only through safeTail.
	detail string
}

// progress turns events into a few readable entries. A long run produces
// thousands of events, so it keeps the latest text and counts the rest.
type progress struct {
	pi                    bool // The events are Pi's, not Claude Code's.
	sessionID             string
	text                  string
	edited                []string
	commands, read, other int
	message               string
	in, out               int64
	worked                bool
	outcome               outcome
}

func (p *progress) empty() bool {
	return p.text == "" && len(p.edited) == 0 && p.commands+p.read+p.other == 0
}

// feed reads complete lines. Anything that is not an event is skipped.
func (p *progress) feed(lines []byte) {
	if p.pi {
		p.feedPi(lines)
		return
	}
	for line := range bytes.Lines(lines) {
		var e claudeEvent
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if id := strings.TrimSpace(e.SessionID); id != "" && len(id) <= 200 && !strings.ContainsAny(id, " \t\r\n") {
			p.sessionID = id
		}
		switch e.Type {
		case "assistant":
			// Each block of one message repeats that message's usage.
			if e.Message.ID == "" || e.Message.ID != p.message {
				in, out := e.Message.Usage.tokens()
				p.in, p.out, p.message = bounded(p.in+in), bounded(p.out+out), e.Message.ID
			}
			if e.Parent == nil {
				p.blocks(e.Message.Content)
			}
		case "result":
			in, out := e.Usage.tokens()
			cost := e.CostUSD
			if !(cost >= 0) { // also NaN
				cost = 0
			}
			isErr := e.IsError || e.Subtype != "success"
			detail := ""
			if isErr {
				detail = clip(e.Result, stderrText)
			}
			p.outcome = outcome{Text: e.Result, Err: isErr, Budget: e.Subtype == "error_max_budget_usd",
				CostUSD: min(cost, 1e6), in: in, out: out, reported: true, detail: detail}
		}
	}
}

func (p *progress) blocks(content json.RawMessage) {
	var blocks []struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Name  string `json:"name"`
		Input struct {
			File     string `json:"file_path"`
			Notebook string `json:"notebook_path"`
		} `json:"input"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if text := strings.TrimSpace(b.Text); text != "" {
				p.text = text
				p.worked = true
			}
		case "tool_use":
			p.worked = true
			switch b.Name {
			case "Bash":
				p.commands++
			case "Read", "Grep", "Glob", "LS":
				p.read++
			case "Edit", "MultiEdit", "Write", "NotebookEdit":
				p.edit(b.Input.File + b.Input.Notebook)
			default:
				p.other++
			}
		}
	}
}

func (p *progress) edit(file string) {
	name := clip(path.Base(file), 80)
	if len(p.edited) < 100 && !contains(p.edited, name) {
		p.edited = append(p.edited, name)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// take returns what happened since the last call and starts over.
func (p *progress) take() agents.Report {
	var parts []string
	if n := len(p.edited); n > 3 {
		parts = append(parts, fmt.Sprintf("Edited %s and %d more files.", strings.Join(p.edited[:3], ", "), n-3))
	} else if n > 0 {
		parts = append(parts, "Edited "+strings.Join(p.edited, ", ")+".")
	}
	if p.commands > 0 {
		parts = append(parts, "Ran "+plural(p.commands, "command", "commands")+".")
	}
	if p.read > 0 {
		parts = append(parts, "Looked through the code "+plural(p.read, "time", "times")+".")
	}
	if p.other > 0 {
		parts = append(parts, "Used other tools "+plural(p.other, "time", "times")+".")
	}
	r := agents.Report{Step: agents.StepAction, Text: strings.Join(parts, " ")}
	if p.text != "" {
		r.Step = agents.StepNote
		r.Text = strings.TrimSpace(clip(p.text, 1000) + "\n\n" + r.Text)
	}
	p.text, p.edited, p.commands, p.read, p.other = "", nil, 0, 0, 0
	return r
}

func (p *progress) usage(started time.Time) *agents.Usage {
	in, out := p.in, p.out
	if p.outcome.reported {
		in, out = max(in, p.outcome.in), max(out, p.outcome.out)
	}
	return &agents.Usage{InputTokens: in, OutputTokens: out, CostCents: int(math.Ceil(p.outcome.CostUSD*100 - 1e-6)),
		ActiveSeconds: int(min(max(time.Since(started), 0), 48*time.Hour).Seconds())}
}

// Keys do not belong on the machine, but a repository or a ticket may contain
// one, and progress is shown to everyone in the project.
var keyPattern = regexp.MustCompile(`\b(ibsec_|ibk_|sk-|gh[pousr]_|github_pat_|still_agt_|still_pat_)[A-Za-z0-9_-]{8,}`)

func clip(text string, limit int) string {
	text = keyPattern.ReplaceAllString(strings.TrimSpace(strings.ToValidUTF8(text, "�")), "[hidden]")
	if utf8.RuneCountInString(text) > limit {
		text = strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
	}
	return text
}
