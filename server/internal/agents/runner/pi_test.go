package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/instabox"
	"still/internal/instabox/instaboxtest"
)

// The lines are shaped like those of pi 1.11.0 --mode json. run.sh leaves out
// the noise.
const (
	piNoise = `echo '{"type":"session","version":3,"id":"x"}'
echo '{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"noise"}]}}'
echo '{"type":"message_update","usage":{"input":9000,"cost":{"total":9}},"assistantMessageEvent":{"type":"text_delta","delta":"noise"}}'
echo '{"type":"agent_end","messages":[],"willRetry":false}'
`
	piWorks = piNoise + `echo '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"I found the bug."},{"type":"toolCall","id":"c","name":"edit","arguments":{}}],"usage":{"input":800,"output":100,"cacheRead":200,"cacheWrite":0,"cost":{"input":0.07,"total":0.1}},"stopReason":"toolUse"}}'
echo '{"type":"tool_execution_start","toolCallId":"c","toolName":"edit","args":{"path":"src/calc.mjs","edits":[]}}'
`
	piDone = `echo '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Fixed add() and ran the tests."}],"usage":{"input":1000,"output":50,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.0234}},"stopReason":"stop"}}'
echo '{"type":"agent_settled","aborted":false}'
`
	piModel = "deepseek-v4.1-flash-abliterated-value"
)

// setupPi turns the site's agent into one that uses Pi with Coralbricks.
func setupPi(t *testing.T, pi string) *site {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is required") // run.sh shortens Pi's log with it.
	}
	if !strings.HasSuffix(piPackage, "@"+instaboxtest.PiVersion) {
		t.Fatal("the stand-in for Pi has another version than " + piPackage)
	}
	s := setup(t, pi)
	s.exec(`UPDATE agent_profiles SET tool='pi',provider='coralbricks',model=$1`, piModel)
	return s
}

func piLine(stop, text, problem string, usage string) string {
	return fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":%q}],"usage":%s,"stopReason":%q,"errorMessage":%q}}`+"\n", text, usage, stop, problem)
}

func TestPiProgress(t *testing.T) {
	const usage = `{"input":10,"output":5,"cacheRead":3,"cacheWrite":2,"cost":{"total":0.25}}`
	p := progress{pi: true}
	// Claude Code's events, partial answers and other people's messages say nothing.
	p.feed([]byte("not json\n[1]\n" + `{"type":"result","subtype":"success","result":"x","total_cost_usd":3}
{"type":"message_update","usage":` + usage + `,"assistantMessageEvent":{"type":"text_delta","delta":"par"}}
{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"output"}],"usage":` + usage + `}}
{"type":"message_end","message":{"role":"user","content":"plain"}}
`))
	if u := p.usage(time.Now()); !p.empty() || u.CostCents != 0 || u.InputTokens != 0 || p.outcome.reported {
		t.Fatalf("noise became progress: %+v", u)
	}
	p.feed([]byte(piLine("toolUse", " Looking. ", "", usage) + `{"type":"tool_execution_start","toolName":"bash","args":{"command":"secret-command"}}
{"type":"tool_execution_end","toolName":"bash","result":{},"isError":false}
{"type":"tool_execution_start","toolName":"read","args":{"path":"a"}}
{"type":"tool_execution_start","toolName":"grep","args":{}}
{"type":"tool_execution_start","toolName":"find","args":{}}
{"type":"tool_execution_start","toolName":"ls","args":{}}
{"type":"tool_execution_start","toolName":"edit","args":{"path":"/x/src/a.go"}}
{"type":"tool_execution_start","toolName":"write","args":{"path":"b.go","content":"x"}}
{"type":"tool_execution_start","toolName":"write","args":{"path":7}}
{"type":"tool_execution_start","toolName":"codemode","args":"odd"}
`))
	if p.outcome.reported || p.outcome.Err {
		t.Fatalf("not over yet: %+v", p.outcome)
	}
	if r := p.take(); r.Step != agents.StepNote || r.Text != "Looking.\n\nEdited a.go, b.go. Ran 1 command. Looked through the code 4 times. Used other tools 2 times." {
		t.Fatalf("%+v", r)
	}
	// A failed try and a summary of the context cost money as well.
	p.feed([]byte(piLine("error", "", "529 overloaded", usage)))
	if !p.outcome.Err || p.outcome.reported || p.outcome.detail != "529 overloaded" {
		t.Fatalf("%+v", p.outcome)
	}
	p.feed([]byte(`{"type":"compaction_end","result":{"usage":` + usage + `}}` + "\n" + `{"type":"compaction_end","aborted":true}` + "\n" + piLine("stop", "All done.", "", usage)))
	if o := p.outcome; o.Err || !o.reported || o.Text != "All done." || o.detail != "" || o.CostUSD != 1 {
		t.Fatalf("%+v", o)
	}
	p.feed([]byte(`{"type":"agent_settled","aborted":false}` + "\n"))
	if u := p.usage(time.Now()); p.outcome.Err || !p.outcome.reported || u.InputTokens != 60 || u.OutputTokens != 20 || u.CostCents != 100 {
		t.Fatalf("%+v %+v", p.outcome, u)
	}
}

// Without the cost of every answer, the limit would not hold.
func TestPiNeedsTheCostOfEveryAnswer(t *testing.T) {
	const (
		paid    = `{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.25}}`
		nothing = `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"cost":{"total":0}}`
		free    = `{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"cost":{"total":0}}`
		tokens  = `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.25}}`
		settled = `{"type":"agent_settled","aborted":false}` + "\n"
		unknown = "Pi did not report token usage, so Still could not enforce the cost limit."
	)
	for name, c := range map[string]struct{ log, want string }{
		"known":                    {piLine("toolUse", "a", "", paid) + piLine("stop", "b", "", paid), ""},
		"no usage":                 {piLine("stop", "b", "", `{}`), unknown},
		"zero usage":               {piLine("stop", "b", "", nothing), unknown},
		"tokens but no cost":       {piLine("stop", "b", "", free), unknown},
		"cost but no tokens":       {piLine("stop", "b", "", tokens), unknown},
		"an earlier answer":        {piLine("toolUse", "a", "", nothing) + piLine("stop", "b", "", paid), unknown},
		"a cut-off answer":         {piLine("length", "a", "", nothing) + piLine("stop", "b", "", paid), unknown},
		"a cut-off paid":           {piLine("length", "a", "", paid) + piLine("stop", "b", "", paid), ""},
		"a summary without usage":  {`{"type":"compaction_end","result":{"usage":{}}}` + "\n" + piLine("stop", "b", "", paid), unknown},
		"a summary without result": {`{"type":"compaction_end"}` + "\n" + piLine("stop", "b", "", paid), ""},
		"a failed try":             {piLine("error", "", "503 overloaded", nothing) + piLine("stop", "b", "", paid), ""},
		"error at the end":         {piLine("error", "", "401 bad key", nothing), "Pi ended with an error."},
		"over the limit":           {piLine("toolUse", "a", "", nothing) + piLine("stop", "b", "", strings.Replace(paid, "0.25", "9", 1)), "Stopped at the cost limit"},
	} {
		e := exit{status: "0", progress: progress{pi: true}}
		e.feed([]byte(c.log + settled))
		err := e.problem(&agents.Job{Settings: agents.Settings{Tool: api.AgentToolPi, MaxCostCents: 500}})
		if (err == nil) != (c.want == "") || err != nil && !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPiRunsThatFail(t *testing.T) {
	const paid = `{"input":1,"output":1,"cost":{"total":0.01}}`
	const settled = `{"type":"agent_settled","aborted":false}` + "\n"
	for name, log := range map[string]string{
		"error":            piLine("error", "", "401 bad key", `{}`) + settled,
		"aborted":          piLine("aborted", "Half", "", `{}`) + settled,
		"cut off":          piLine("length", "Half", "", paid) + settled,
		"unknown reason":   piLine("", "Half", "", paid) + settled,
		"error at the end": piLine("stop", "Done", "odd", `{}`) + settled,
		"settled aborted":  piLine("stop", "Done", "", paid) + `{"type":"agent_settled","aborted":true}` + "\n",
		"nothing":          "",
		"never settled":    piLine("toolUse", "Working", "", paid),
	} {
		e := exit{status: "0", progress: progress{pi: true}}
		e.feed([]byte(log))
		err := e.problem(&agents.Job{Settings: agents.Settings{Tool: api.AgentToolPi, MaxCostCents: 500}})
		if err == nil || !strings.HasPrefix(err.Error(), "Pi ended with an error.") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPiNumbersAreBounded(t *testing.T) {
	p := progress{pi: true}
	p.feed([]byte(piLine("toolUse", "", "", `{"input":-5,"output":1.5,"cost":{"total":-3}}`)))
	if u := p.usage(time.Now()); u.InputTokens != 0 || u.OutputTokens != 1 || u.CostCents != 0 {
		t.Fatalf("%+v", u)
	}
	for range 3 {
		p.feed([]byte(piLine("toolUse", strings.Repeat("x", 5000)+" sk-ant-synthetic0123", "", `{"input":1e300,"output":1e300,"cacheRead":1e300,"cost":{"total":1e300}}`)))
	}
	if u := p.usage(time.Now()); u.InputTokens != 1e12 || u.OutputTokens != 1e12 || u.CostCents != 1e8 {
		t.Fatalf("%+v", u)
	}
	if text := p.take().Text; len([]rune(text)) > 1000 || strings.Contains(text, "synthetic") {
		t.Fatal(text)
	}
}

func endpoint(protocol api.AgentProtocol, base string, m api.AgentModel) *agents.Endpoint {
	return &agents.Endpoint{Name: "Example", Protocol: protocol, BaseURL: base, Model: &m}
}

func TestPiModelsHaveOneModelWithItsPrices(t *testing.T) {
	read, write, context, longest := 0.003, 0.0, 1048576, 131072
	full := api.AgentModel{Id: "vendor/model:free", InputPrice: 0.0938, OutputPrice: 0.375, CacheReadPrice: &read, CacheWritePrice: &write,
		ContextWindow: &context, MaxTokens: &longest, Thinking: true, Images: true}
	plain := api.AgentModel{Id: "m", InputPrice: 2, OutputPrice: 10}
	bearer := endpoint(api.AgentProtocolAnthropic, "https://gateway.example.com/claude", plain)
	bearer.BearerAuth = true
	for name, c := range map[string]struct {
		endpoint *agents.Endpoint
		want     string
	}{
		"OpenAI": {endpoint(api.AgentProtocolOpenAI, "https://ai.example.com/v1", full),
			`{"baseUrl":"https://ai.example.com/v1","api":"openai-completions","apiKey":"$CALVIN_KEY","compat":{"supportsLongCacheRetention":false,"supportsStore":false},` +
				`"models":[{"id":"vendor/model:free","reasoning":true,"input":["text","image"],"cost":{"input":0.0938,"output":0.375,"cacheRead":0.003,"cacheWrite":0},"contextWindow":1048576,"maxTokens":131072}]}`},
		// Without its own price, a cached token costs as much as any other.
		"Anthropic": {bearer,
			`{"baseUrl":"https://gateway.example.com/claude","api":"anthropic-messages","apiKey":"$CALVIN_KEY","authHeader":true,` +
				`"compat":{"forceAdaptiveThinking":false,"supportsCacheControlOnTools":false,"supportsEagerToolInputStreaming":false,"supportsLongCacheRetention":false},` +
				`"models":[{"id":"m","reasoning":false,"input":["text"],"cost":{"input":2,"output":10,"cacheRead":2,"cacheWrite":2}}]}`},
	} {
		text, err := piModels(agents.Settings{KeyName: "CALVIN_KEY", Endpoint: c.endpoint})
		if want := `{"providers":{"still":` + c.want + `}}`; err != nil || text != want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, err, text, want)
		}
	}
	for _, e := range []*agents.Endpoint{nil, {Protocol: api.AgentProtocolOpenAI, BaseURL: "https://ai.example.com"}} {
		if _, err := piModels(agents.Settings{KeyName: "K", Endpoint: e}); err == nil {
			t.Error("Pi would choose a model and a price by itself")
		}
	}
}

func TestMachineReachesOnlyItsProvider(t *testing.T) {
	for base, host := range map[string]string{
		"https://api.anthropic.com": "api.anthropic.com", "https://inference.coralbricks.ai/v1": "inference.coralbricks.ai",
		"https://llm.example.com/openai/v1": "llm.example.com",
	} {
		request := instaBoxRequest(machineRequest(&agents.Job{Sandbox: api.SandboxInstaBox, Settings: agents.Settings{KeyName: "K", Endpoint: &agents.Endpoint{BaseURL: base}}}, ""))
		if got := request.NetworkPolicy.(instabox.NetworkPolicy).AllowDomains; !slices.Equal(got, append([]string{host}, packageDomains...)) {
			t.Errorf("%s: %v", base, got)
		}
	}
}

// Any service works without a change to Still.
func TestPiRunsWithAnAddedProvider(t *testing.T) {
	s := setupPi(t, piWorks+`printf '%s\n' "$@" > "$STILL_DIR/args"
cp "$PI_CODING_AGENT_DIR/models.json" "$STILL_DIR/models"
`+fix+hold+piDone)
	var added api.AgentProvider
	s.send("POST", "/admin/agent-providers", api.AgentProviderInput{Name: "Our Gateway", Protocol: api.AgentProtocolOpenAI, BaseUrl: "https://llm.example.com/v1/",
		Models: []api.AgentModel{{Id: "qwen/qwen4:free", InputPrice: 1, OutputPrice: 2}}}, 201, &added)
	var agent api.AgentProfile
	s.send("PUT", "/admin/agents/"+s.agentID, api.UpdateAgentInput{ExpectedVersion: 1, Agent: api.AgentInput{Name: "Calvin", AvatarColor: "#465BC9", Tool: api.AgentToolPi,
		Provider: added.Id, Model: "qwen/qwen4:free", KeyName: "CALVIN_KEY", MaxMinutes: 60, MaxCostCents: 500, ProjectIds: []string{s.project}}}, 200, &agent)
	id := s.delegate()
	// A later change does not reach the session.
	s.exec(`UPDATE agent_providers SET base_url='https://other.example.com' WHERE id=$1`, added.Id)
	s.start()
	machine := s.running(id)
	if hosts := s.box.Machines()[0].Request.NetworkPolicy.AllowDomains; hosts[0] != "llm.example.com" || slices.Contains(hosts, "inference.coralbricks.ai") || slices.Contains(hosts, "other.example.com") {
		t.Fatal(hosts)
	}
	dir := instaboxtest.Home + "/" + id
	s.until("Pi has started", func() bool { return s.box.Read(machine, dir+"/models") != nil })
	if args := string(s.box.Read(machine, dir+"/args")); !strings.Contains(args, "--provider\nstill\n--model\nqwen/qwen4:free\n") {
		t.Fatalf("wrong command: %q", args)
	}
	if models := string(s.box.Read(machine, dir+"/models")); !strings.Contains(models, `"baseUrl":"https://llm.example.com/v1"`) || strings.Count(models, `"id"`) != 1 {
		t.Fatal(models)
	}
	s.release(machine, id)
	s.reaches(id, api.AgentSessionDone)
	s.cleaned()
}

func TestPiTicketBecomesDraftPull(t *testing.T) {
	s := setupPi(t, piWorks+`printf '%s\n' "$@" > "$STILL_DIR/args"
cat > "$STILL_DIR/received"
printf '%s' "$CALVIN_KEY" > "$STILL_DIR/key"
cp "$PI_CODING_AGENT_DIR/models.json" "$STILL_DIR/models"
`+fix+hold+piDone)
	id := s.delegate()
	s.start()
	machine := s.running(id)
	if hosts := s.box.Machines()[0].Request.NetworkPolicy.AllowDomains; !slices.Contains(hosts, "inference.coralbricks.ai") || slices.Contains(hosts, "api.anthropic.com") {
		t.Fatal(hosts)
	}
	s.until("progress is shown", func() bool { return strings.Contains(s.last(id).Text, "I found the bug.") })
	if note := s.last(id); note.Text != "I found the bug.\n\nEdited calc.mjs." || s.session(id).Session.Usage.CostCents != 10 {
		t.Fatalf("wrong progress: %+v", note)
	}
	dir := instaboxtest.Home + "/" + id
	if args := string(s.box.Read(machine, dir+"/args")); !strings.HasPrefix(args, "--mode\njson\n--provider\nstill\n--model\n"+piModel+"\n--session-dir\n") ||
		!strings.HasSuffix(args, "/"+id+"/pi-sessions\n--no-approve\n--no-extensions\n") {
		t.Fatalf("wrong command: %q", args)
	}
	if received := string(s.box.Read(machine, dir+"/received")); !strings.Contains(received, "WR-1: Fix add") || !strings.Contains(received, "Always add a test.") {
		t.Fatal(received)
	}
	if key := string(s.box.Read(machine, dir+"/key")); key != "ibsec_placeholder_CALVIN_KEY" {
		t.Fatal(key)
	}
	if models := string(s.box.Read(machine, dir+"/models")); !strings.Contains(models, `"$CALVIN_KEY"`) || strings.Contains(models, "ibsec_") || !json.Valid([]byte(models)) {
		t.Fatal(models)
	}
	if log := string(s.box.Read(machine, dir+"/log.jsonl")); strings.Contains(log, "noise") || strings.Contains(log, "agent_end") {
		t.Fatal(log)
	}
	s.release(machine, id)
	done := s.reaches(id, api.AgentSessionDone)
	if done.PullUrl == nil || done.Usage.CostCents != 13 || done.Usage.InputTokens != 2000 || done.Usage.OutputTokens != 150 {
		t.Fatalf("wrong result: %+v", done)
	}
	if text := s.last(id).Text; text != "Fixed add() and ran the tests." {
		t.Fatal(text)
	}
	if files, _ := s.hub.Commit(repoName, "WR-1-agent-"+id[:8]); len(files) != 1 {
		t.Fatalf("wrong changes: %+v", files)
	}
	s.cleaned()
}

// Pi never says what the whole run cost, so a restart must not forget the part
// that was already read, nor show it again.
func TestPiRestartKeepsTheCost(t *testing.T) {
	s := setupPi(t, piWorks+fix+hold+piDone)
	id := s.delegate()
	stop := s.start()
	machine := s.running(id)
	s.until("progress is shown", func() bool { return len(s.session(id).Activities) == 3 })
	stop()
	if s.value(`SELECT (log_offset>0)::text FROM agent_sessions`) != "true" {
		t.Fatal("nothing was read before the restart")
	}
	s.start()
	s.release(machine, id)
	done := s.reaches(id, api.AgentSessionDone)
	if done.Usage.CostCents != 13 || done.Usage.InputTokens != 2000 {
		t.Fatalf("%+v", done.Usage)
	}
	if n := len(s.session(id).Activities); n != 4 {
		t.Fatalf("%d entries: progress was shown twice", n)
	}
}

func TestPiStopsAtTheCostLimit(t *testing.T) {
	s := setupPi(t, `for arg in "$@"; do
  if [ "$arg" = --continue ]; then
    echo '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Done: updated calc.mjs. Left: add tests."}],"usage":{"input":100,"output":20,"cost":{"total":0.01}},"stopReason":"stop"}}'
    echo '{"type":"agent_settled","aborted":false}'
    exit 0
  fi
done
trap 'echo stopped > "$STILL_DIR/stopped"; exit 143' TERM
`+piWorks+fix+hold+piDone)
	s.exec(`UPDATE agent_profiles SET max_cost_cents=9`)
	id := s.delegate()
	// The machine stays, to show that the spending ends without deleting it.
	s.box.Fail("delete", 10000, 503, "host_unavailable", true)
	s.start()
	machine := s.running(id)
	failed := s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.Contains(text, "Stopped at the cost limit of $0.09.") || failed.Usage.CostCents < 10 || failed.PullUrl == nil {
		t.Fatal(text, failed.Usage, failed.PullUrl)
	}
	if len(s.hub.PullsFor(repoName)) != 1 {
		t.Fatalf("expected work pushed on cost limit, got pulls=%+v", s.hub.PullsFor(repoName))
	}
	desc := s.value(`SELECT description FROM issues WHERE id=(SELECT issue_id FROM agent_sessions WHERE id=$1)`, id)
	if !strings.Contains(desc, "Agent handoff") || !strings.Contains(desc, "WR-1-agent-"+id[:8]) {
		t.Fatalf("ticket description missing handoff: %q", desc)
	}
	dir := instaboxtest.Home + "/" + id
	s.until("Pi has stopped", func() bool { return s.box.Read(machine, dir+"/status") != nil })
	if status := strings.TrimSpace(string(s.box.Read(machine, dir+"/status"))); status != "143" || s.box.Read(machine, dir+"/stopped") == nil {
		t.Fatal("Pi was not asked to stop", status)
	}
	if n := s.value(`SELECT attempt::text FROM agent_sessions`); n != "1" {
		t.Fatal("a stopped agent counted as a lost machine")
	}
	s.box.Heal("delete")
	s.until("the machine is deleted", func() bool { s.again(); return len(s.box.Machines()) == 0 })
}

// The same goes for an answer that does not say what it cost.
func TestPiStopsWithoutTheCost(t *testing.T) {
	s := setupPi(t, `trap 'exit 143' TERM
echo '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Looking."}],"stopReason":"toolUse"}}'
`+hold+piDone)
	id := s.delegate()
	s.box.Fail("delete", 10000, 503, "host_unavailable", true)
	s.start()
	machine := s.running(id)
	s.reaches(id, api.AgentSessionFailed)
	if text := s.last(id).Text; !strings.HasPrefix(text, "Pi did not report token usage") {
		t.Fatal(text)
	}
	s.until("Pi has stopped", func() bool { return s.box.Read(machine, instaboxtest.Home+"/"+id+"/status") != nil })
	s.box.Heal("delete")
	s.until("the machine is deleted", func() bool { s.again(); return len(s.box.Machines()) == 0 })
}

func TestPiRunsThatEndWithoutAPull(t *testing.T) {
	for name, c := range map[string]struct{ pi, want string }{
		// Pi exits with 0 although the provider refused the request.
		"provider error": {fix + `echo '{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401: upstream apiKey=s3cr3tvalue refused"}}'
echo '{"type":"agent_settled","aborted":false}'
`, "Pi ended with an error."},
		"crash":                     {piWorks + fix + piDone + "exit 1\n", "Pi ended with an error."},
		"killed":                    {piWorks + "kill -9 $$\n", "Pi was killed"},
		"time":                      {piWorks + "exit 124\n", "time limit of 60 minutes"},
		"overspent without changes": {strings.Replace(piDone, "0.0234", "5.01", 1), "cost limit of $5.00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setupPi(t, c.pi)
			id := s.delegate()
			s.start()
			s.reaches(id, api.AgentSessionFailed)
			if text := s.last(id).Text; !strings.Contains(text, c.want) || strings.Contains(text, "upstream") || strings.Contains(text, "Claude") {
				t.Fatal(text)
			}
			if lines := logged.about(id); strings.Contains(lines, "s3cr3t") || name == "provider error" && !strings.Contains(lines, `the last error was "401: upstream`) {
				t.Fatal(lines)
			}
			if len(s.hub.PullsFor(repoName)) != 0 {
				t.Fatal("opened a pull request")
			}
			s.cleaned()
		})
	}
}

// runPi executes run.sh for Pi in a new folder, which it returns. files are the
// programs in PATH and whatever they read.
func runPi(t *testing.T, files map[string]string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required")
	}
	dir := t.TempDir()
	all := map[string]string{"run.sh": string(runScript), "bin/timeout": "#!/bin/bash\nshift 3\nexec \"$@\"\n", "prompt.md": "",
		// A repository must not change how the log is written.
		"repo/package.json": `{"type":"module"}`}
	maps.Copy(all, files)
	for name, data := range all {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(node, filepath.Join(dir, "bin/node")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", filepath.Join(dir, "run.sh"))
	// Not this computer's PATH, which may have a real Pi.
	cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "HOME=" + dir, "STILL_DIR=" + dir, "TOOL=pi", "PROVIDER=still",
		"PI_PACKAGE=" + piPackage, "PI_MODELS={}", "KEY_NAME=K", "K=x", "KEY_WAIT=0", "MODEL=m", "MAX_SECONDS=10"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return dir
}

func readFile(dir, name string) string {
	data, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(data))
}

// Unless the template has the fixed version of Pi, run.sh installs it away from
// the repository, whose settings could name another registry.
func TestPiHasTheFixedVersion(t *testing.T) {
	t.Parallel()
	pi := func(version string) string {
		return "#!/bin/bash\n[ \"$1\" = --version ] && { echo " + version + "; exit; }\necho " + version + " >\"$STILL_DIR/ran\"\n" + piDone
	}
	const npm = `#!/bin/bash
echo "$PWD $*" >"$HOME/npm"
[ -e "$HOME/new" ] || { echo "registry said no" >&2; exit 1; }
mkdir -p "$STILL_DIR/tool/bin" && cp "$HOME/new" "$STILL_DIR/tool/bin/pi"
`
	for name, c := range map[string]struct {
		template, registry string // Versions. Empty means none.
		status             string
		installs           bool
	}{
		"missing":         {"", instaboxtest.PiVersion, "0", true},
		"same version":    {instaboxtest.PiVersion, "", "0", false},
		"older version":   {"1.10.0", instaboxtest.PiVersion, "0", true},
		"longer version":  {instaboxtest.PiVersion + "1", instaboxtest.PiVersion, "0", true},
		"npm fails":       {"", "", "no-tool", true},
		"old, npm fails":  {"1.10.0", "", "no-tool", true},
		"wrong installed": {"", "1.12.0", "no-tool", true},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"bin/npm": npm}
			if c.template != "" {
				files["bin/pi"] = pi(c.template)
			}
			if c.registry != "" {
				files["new"] = pi(c.registry)
			}
			dir := runPi(t, files)
			if status := readFile(dir, "status"); status != c.status {
				t.Fatalf("want %s, got %s: %s", c.status, status, readFile(dir, "stderr.log"))
			}
			if ran := readFile(dir, "ran"); c.status == "0" && ran != instaboxtest.PiVersion || c.status != "0" && ran != "" {
				t.Fatalf("ran version %q", ran)
			}
			asked := readFile(dir, "npm")
			if (asked != "") != c.installs {
				t.Fatalf("npm was asked %q", asked)
			}
			if c.installs && (strings.Contains(strings.Fields(asked)[0], "repo") || !strings.Contains(asked, "--ignore-scripts") || !strings.HasSuffix(asked, piPackage)) {
				t.Fatal(asked)
			}
			if c.registry == "" && c.installs && !strings.Contains(readFile(dir, "stderr.log"), "registry said no") {
				t.Fatal("the reason is lost")
			}
		})
	}
	e := exit{status: "no-tool", progress: progress{pi: true}}
	if err := e.problem(&agents.Job{Settings: agents.Settings{Tool: api.AgentToolPi, MaxCostCents: 1}}); err == nil || !strings.Contains(err.Error(), "Pi could not be installed") {
		t.Fatal(err)
	}
}

// Still skips a line that is larger than one part of the log, so run.sh must not
// let an answer grow that long: its cost would be lost.
func TestPiLogKeepsTheCostOfLongAnswers(t *testing.T) {
	t.Parallel()
	const usage = `"usage":{"input":10,"output":5,"cacheRead":3,"cacheWrite":2,"totalTokens":20,"cost":{"input":0.2,"total":0.25}}`
	// Control characters take the most room in JSON.
	long := strings.Repeat(`\u0001`, 400_000)
	events := strings.Join([]string{
		`{"type":"session","version":3,"id":"x","cwd":"/noise"}`,
		`{"type":"agent_start"}`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"noise` + long + `"}]}}`,
		`{"type":"message_update",` + usage + `,"assistantMessageEvent":{"type":"text_delta","delta":"noise"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"noise` + long + `"},{"type":"text","text":"Writing é.` + long + `"},{"type":"text","text":"noise"},{"type":"toolCall","name":"write","arguments":{"content":"noise` + long + `"}}],` + usage + `,"stopReason":"toolUse"}}`,
		`{"type":"tool_execution_start","toolCallId":"1","toolName":"write","args":{"path":"src/a.go","content":"` + long + `"}}`,
		`{"type":"tool_execution_start","toolCallId":"2","toolName":"edit","args":{"path":"b.go","edits":[{"oldText":"noise"}]}}`,
		`{"type":"tool_execution_start","toolCallId":"3","toolName":"bash","args":{"command":"` + long + `"}}`,
		`{"type":"tool_execution_start","toolCallId":"4","toolName":"other","args":null}`,
		`{"type":"tool_execution_end","result":"noise` + long + `"}`,
		`{"type":"message_end","message":{"role":"toolResult","content":[],` + usage + `}}`,
		`{"type":"auto_retry_start","attempt":1}`,
		`{"type":"entry_appended","entry":"noise"}`,
		`{"type":"compaction_end","reason":"threshold","result":{"summary":"noise` + long + `",` + usage + `}}`,
		`{"type":"compaction_end","aborted":true}`,
		`not json noise`, `null`, `[1]`, ``, `{"type":"toString"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"All done."}],` + usage + `,"stopReason":"stop"}}`,
		`{"type":"agent_end","messages":["noise` + long + `"]}`,
		`{"type":"agent_settled","aborted":false}`, // Without a line end.
	}, "\n")
	dir := runPi(t, map[string]string{"events": events,
		"bin/pi": "#!/bin/bash\n[ \"$1\" = --version ] && { echo " + instaboxtest.PiVersion + "; exit; }\ncat \"$HOME/events\"\nexit 7\n"})
	if status := readFile(dir, "status"); status != "7" {
		t.Fatalf("Pi's exit code became %s: %s", status, readFile(dir, "stderr.log"))
	}
	log := readFile(dir, "log.jsonl")
	if strings.Contains(log, "noise") {
		t.Fatal("noise in the log")
	}
	lines := strings.Split(log, "\n")
	for _, line := range lines {
		if !json.Valid([]byte(line)) || len(line) >= logChunk {
			t.Fatalf("a bad line of %d bytes: %.200s", len(line), line)
		}
	}
	if len(lines) != 10 {
		t.Fatalf("%d lines", len(lines))
	}
	p := progress{pi: true}
	p.feed([]byte(log))
	if u := p.usage(time.Now()); u.CostCents != 75 || u.InputTokens != 45 || u.OutputTokens != 15 || !p.outcome.reported || p.outcome.Err || p.outcome.CostUnknown || p.outcome.Text != "All done." {
		t.Fatalf("%+v %+v", u, p.outcome)
	}
	if r := p.take(); r.Text != "All done.\n\nEdited a.go, b.go. Ran 1 command. Used other tools 1 time." {
		t.Fatal(r.Text)
	}
	p = progress{pi: true}
	p.feed([]byte(lines[1]))
	if !strings.HasPrefix(p.outcome.Text, "Writing é.") || len([]rune(p.outcome.Text)) > 65536 {
		t.Fatalf("%.100q", p.outcome.Text)
	}
}
