package runner

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
)

func TestProgressIsShortAndBounded(t *testing.T) {
	var p progress
	p.feed([]byte("not json\n[1]\n{\"type\":\"user\",\"message\":{\"content\":\"text\"}}\n"))
	if !p.empty() {
		t.Fatal("noise became progress")
	}
	for i := range 500 {
		p.feed(fmt.Appendf(nil, `{"type":"assistant","message":{"id":"m%d","content":[{"type":"tool_use","name":"Bash","input":{"command":"secret-command"}},`+
			`{"type":"tool_use","name":"Write","input":{"file_path":"/a/f%d.go"}},{"type":"tool_use","name":"Read","input":{}}],"usage":{"input_tokens":1,"output_tokens":2}}}`+"\n", i, i%5))
	}
	r := p.take()
	if r.Step != agents.StepAction || r.Text != "Edited f0.go, f1.go, f2.go and 2 more files. Ran 500 commands. Looked through the code 500 times." || !p.empty() {
		t.Fatalf("%+v", r)
	}
	p.feed([]byte(`{"type":"assistant","parent_tool_use_id":"x","message":{"content":[{"type":"text","text":"from a subagent"}]}}` + "\n"))
	if !p.empty() {
		t.Fatal("a subagent spoke for the agent")
	}
	p.feed([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"key sk-ant-synthetic0123 ` + strings.Repeat("x", 5000) + `"}]}}` + "\n"))
	if r = p.take(); r.Step != agents.StepNote || len([]rune(r.Text)) > 1000 || strings.Contains(r.Text, "synthetic") {
		t.Fatalf("%+v", r)
	}
	if u := p.usage(time.Now()); u.InputTokens != 500 || u.OutputTokens != 1000 || u.CostCents != 0 {
		t.Fatalf("%+v", u)
	}
	p.feed([]byte(`{"type":"result","subtype":"success","total_cost_usd":-5,"usage":{"input_tokens":9223372036854775807,"cache_read_input_tokens":9223372036854775807,"output_tokens":-1}}` + "\n"))
	if u := p.usage(time.Now()); u.CostCents != 0 || u.InputTokens != 2e12 || u.OutputTokens != 1000 || p.outcome.Err {
		t.Fatalf("%+v", u)
	}
}
