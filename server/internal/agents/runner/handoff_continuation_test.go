package runner

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github/githubtest"
	"still/internal/httpserver"
	"still/internal/instabox/instaboxtest"
	"still/internal/opensandbox"
)

func TestResolveMCPOrigin(t *testing.T) {
	for name, tc := range map[string]struct {
		explicit, app, want string
		wantErr             bool
	}{
		"explicit https":   {"https://mcp.example.com/", "http://127.0.0.1:8787", "https://mcp.example.com", false},
		"explicit http":    {"http://host.docker.internal:8787", "", "http://host.docker.internal:8787", false},
		"fallback https":   {"", "https://demo.trycloudflare.com/", "https://demo.trycloudflare.com", false},
		"skip http app":    {"", "http://127.0.0.1:8787", "", false},
		"skip https local": {"", "https://localhost:8443", "", false},
		"empty both":       {"", "", "", false},
		"invalid path":     {"https://still.example.com/mcp", "", "", true},
		"invalid scheme":   {"ftp://still.example.com", "", "", true},
		"invalid userinfo": {"https://u:p@still.example.com", "", "", true},
	} {
		got, err := ResolveMCPOrigin(tc.explicit, tc.app)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("%s: got (%q, %v), want (%q, err=%v)", name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestMCPNetworkingAndOpenSandboxVault(t *testing.T) {
	job := &agents.Job{
		SessionID:   "11111111-1111-1111-1111-111111111111",
		WorkspaceID: "ws-1",
		Attempt:     1,
		Sandbox:     api.SandboxOpenSandbox,
		Settings: agents.Settings{
			MaxMinutes: 30,
			Endpoint:   &agents.Endpoint{Protocol: api.AgentProtocolAnthropic, BaseURL: "https://api.anthropic.com"},
		},
	}

	req := machineRequestWithMCP(job, "ai-secret", "https://still.example.com", "still_agt_secret")
	if !slices.Contains(req.AllowDomains, "still.example.com") {
		t.Fatalf("missing MCP host in AllowDomains: %v", req.AllowDomains)
	}
	if req.MCP == nil || req.MCP.Host != "still.example.com" || req.MCP.Token != "still_agt_secret" {
		t.Fatalf("unexpected MCP vault config: %+v", req.MCP)
	}
	v := vaultFor(req.Key, req.MCP)
	if len(v.Credentials) != 2 || len(v.Bindings) != 2 {
		t.Fatalf("expected 2 vault credentials and bindings, got %+v", v)
	}
	if v.Bindings[1].Name != "still-mcp" || !slices.Equal(v.Bindings[1].Match.Hosts, []string{"still.example.com"}) ||
		!slices.Equal(v.Bindings[1].Auth.Headers, []opensandbox.Header{{Name: "Authorization", Credential: "still-mcp-bearer"}}) {
		t.Fatalf("unexpected MCP vault binding: %+v", v.Bindings[1])
	}
	if v.Credentials[1].Source.Value != "Bearer still_agt_secret" {
		t.Fatalf("unexpected MCP vault credential: %+v", v.Credentials[1])
	}

	// Same host as AI provider or http:// does not add a vault binding.
	sameHost := machineRequestWithMCP(job, "ai-secret", "https://api.anthropic.com", "still_agt_secret")
	if sameHost.MCP != nil {
		t.Fatalf("expected no vault binding when MCP host matches AI host: %+v", sameHost.MCP)
	}
	httpMCP := machineRequestWithMCP(job, "ai-secret", "http://still.internal:8787", "still_agt_secret")
	if httpMCP.MCP != nil || !slices.Contains(httpMCP.AllowDomains, "still.internal") {
		t.Fatalf("unexpected http MCP request: %+v", httpMCP)
	}
	// Loopback host is not added to egress AllowDomains.
	loopback := machineRequestWithMCP(job, "ai-secret", "http://127.0.0.1:8787", "still_agt_secret")
	if slices.Contains(loopback.AllowDomains, "127.0.0.1") {
		t.Fatalf("loopback added to AllowDomains: %v", loopback.AllowDomains)
	}
}

func TestRunShWritesMCPConfigForClaudeAndPi(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required")
	}

	// Claude Code MCP config
	t.Run("claude", func(t *testing.T) {
		dir := t.TempDir()
		claude := "#!/bin/bash\nprintf '%s\n' \"$@\" >\"$STILL_DIR/args\"\necho '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"ok\",\"total_cost_usd\":0.01}'\n"
		for name, data := range map[string]string{
			"run.sh": string(runScript), "bin/timeout": "#!/bin/bash\nshift 3\nexec \"$@\"\n",
			"bin/claude": claude, "prompt.md": "hello", "repo/x": "1",
		} {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", filepath.Join(dir, "run.sh"))
		cmd.Env = []string{
			"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "HOME=" + dir, "STILL_DIR=" + dir,
			"TOOL=claude-code", "KEY_NAME=K", "K=x", "KEY_WAIT=0", "MODEL=m", "MAX_USD=1.00", "MAX_SECONDS=10",
			"STILL_MCP_URL=https://still.example.com/mcp", "STILL_MCP_TOKEN=still_agt_testtoken1234567890",
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		args := readFile(dir, "args")
		if !strings.Contains(args, "--mcp-config\n"+dir+"/mcp.json\n--strict-mcp-config") {
			t.Fatalf("unexpected claude args:\n%s", args)
		}
		rawCfg, err := os.ReadFile(filepath.Join(dir, "mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MCPServers map[string]struct {
				Type    string            `json:"type"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			t.Fatalf("invalid mcp.json: %v\n%s", err, rawCfg)
		}
		stillCfg := cfg.MCPServers["still"]
		if stillCfg.Type != "http" || stillCfg.URL != "https://still.example.com/mcp" ||
			stillCfg.Headers["Authorization"] != "Bearer still_agt_testtoken1234567890" {
			t.Fatalf("unexpected claude mcp.json: %+v", stillCfg)
		}
	})

	// Pi MCP config
	t.Run("pi", func(t *testing.T) {
		dir := t.TempDir()
		pi := "#!/bin/bash\n[ \"$1\" = --version ] && { echo " + instaboxtest.PiVersion + "; exit; }\nprintf '%s\n' \"$@\" >\"$STILL_DIR/args\"\n" + piDone
		for name, data := range map[string]string{
			"run.sh": string(runScript), "bin/timeout": "#!/bin/bash\nshift 3\nexec \"$@\"\n",
			"bin/pi": pi, "prompt.md": "hello", "repo/x": "1",
		} {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(node, filepath.Join(dir, "bin/node")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", filepath.Join(dir, "run.sh"))
		cmd.Env = []string{
			"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "HOME=" + dir, "STILL_DIR=" + dir,
			"TOOL=pi", "PROVIDER=still", "PI_PACKAGE=" + piPackage, "PI_MODELS={}",
			"KEY_NAME=K", "K=x", "KEY_WAIT=0", "MODEL=m", "MAX_SECONDS=10",
			"STILL_MCP_URL=https://still.example.com/mcp", "STILL_MCP_TOKEN=still_agt_testtoken1234567890",
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		args := readFile(dir, "args")
		if !strings.Contains(args, "--session-dir\n"+dir+"/pi-sessions") || !strings.Contains(args, "-e\nbuiltin:mcp") || strings.Contains(args, "--no-session") {
			t.Fatalf("unexpected pi args:\n%s", args)
		}
		rawCfg, err := os.ReadFile(filepath.Join(dir, "pi-agent/mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MCPServers map[string]struct {
				Type     string            `json:"type"`
				URL      string            `json:"url"`
				Headers  map[string]string `json:"headers"`
				Exposure string            `json:"exposure"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			t.Fatalf("invalid pi mcp.json: %v\n%s", err, rawCfg)
		}
		stillCfg := cfg.MCPServers["still"]
		if stillCfg.Type != "http" || stillCfg.URL != "https://still.example.com/mcp" ||
			stillCfg.Headers["Authorization"] != "Bearer ${STILL_MCP_TOKEN}" || stillCfg.Exposure != "direct" {
			t.Fatalf("unexpected pi mcp.json: %+v", stillCfg)
		}
	})
}

func (s *site) startMCPServer() *httptest.Server {
	s.t.Helper()
	dir := s.t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte("<!doctype html><script>1</script>"), 0o600); err != nil {
		s.t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { web.Close() })
	app, err := httpserver.NewApplication(web, "runner-mcp-test", s.db.Ping, s.db, "http://127.0.0.1", nil, nil,
		httpserver.ApplicationOptions{GitHub: s.github, Agents: s.service})
	if err != nil {
		s.t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	s.t.Cleanup(srv.Close)
	s.mcpOrigin = srv.URL
	return srv
}

func (s *site) delegateIssue(issueID, agentID string) string {
	s.t.Helper()
	var out api.IssueDelegation
	s.send("POST", "/issues/"+issueID+"/delegation", api.DelegateIssueInput{AgentId: agentID}, 201, &out)
	return out.Session.Id
}

func TestLimitHitsPushChangesAndUpdateTicketViaMCPAndFallback(t *testing.T) {
	t.Run("claude time limit with real MCP handoff", func(t *testing.T) {
		// On wrap-up (--resume), the fake claude calls Still's real /mcp endpoint
		// to fetch the issue and update its description with the handoff!
		script := `is_wrapup=0
for arg in "$@"; do
  if [ "$arg" = --resume ] || [ "$arg" = --continue ]; then is_wrapup=1; fi
done
if [ "$is_wrapup" = 1 ]; then
  printf '%s\n' "$@" > "$STILL_DIR/wrapup.args"
  cat > "$STILL_DIR/wrapup.prompt"
  node -e '
const fs = require("node:fs");
(async () => {
  const cfg = JSON.parse(fs.readFileSync(process.env.STILL_DIR + "/mcp.json", "utf8")).mcpServers.still;
  const call = async (id, name, args) => {
    const res = await fetch(cfg.url, {
      method: "POST",
      headers: { "Content-Type": "application/json", "Accept": "application/json, text/event-stream", ...cfg.headers },
      body: JSON.stringify({ jsonrpc: "2.0", id, method: "tools/call", params: { name, arguments: args } }),
    });
    if (!res.ok) throw new Error("HTTP " + res.status + ": " + await res.text());
    return res.json();
  };
  const got = await call(1, "get_issue", { issue: "WR-1" });
  const issue = JSON.parse(got.result.content[0].text).issue;
  const branch = /\x60(WR-1-agent-[a-z0-9-]+)\x60/.exec(fs.readFileSync(process.env.STILL_DIR + "/wrapup.md", "utf8"))[1];
  const md = (issue.body || "") + "\n\n## Agent handoff\n\n- acme/widget: \x60" + branch + "\x60\n\n### What'\''s done\n- Fixed add() in src/calc.mjs\n\n### What'\''s left\n- Add unit tests for add()\n";
  const upd = await call(2, "update_issue", { issue: "WR-1", description: md, expectedBodyVersion: issue.bodyVersion });
  if (upd.result?.isError) throw new Error(JSON.stringify(upd.result));
})().catch((e) => { console.error(e); process.exit(1); });
' || exit 1
  echo '{"type":"result","subtype":"success","is_error":false,"result":"Updated WR-1 handoff via MCP.","total_cost_usd":0.02,"usage":{"input_tokens":50,"output_tokens":20}}'
  exit 0
fi
echo '{"type":"system","subtype":"init","session_id":"sess-abc-123"}'
` + fix + `exit 124
`
		s := setup(t, script)
		s.startMCPServer()
		s.wrapUpTimeout = 10 * time.Second
		id := s.delegate()
		s.start()

		failed := s.reaches(id, api.AgentSessionFailed)
		if failed.PullUrl == nil || *failed.PullUrl != "https://github.com/acme/widget/pull/1" {
			t.Fatalf("expected draft PR on time limit, got %+v", failed)
		}
		if len(s.hub.PullsFor(repoName)) != 1 {
			t.Fatalf("expected 1 PR, got %+v", s.hub.PullsFor(repoName))
		}
		expectedBranch := "WR-1-agent-" + id[:8]
		files, _ := s.hub.Commit(repoName, expectedBranch)
		if string(files["src/calc.mjs"].Content) != "export const add = (a, b) => a + b\n" {
			t.Fatalf("expected pushed work on %s, got %+v", expectedBranch, files)
		}
		desc := s.value(`SELECT description FROM issues WHERE id=(SELECT issue_id FROM agent_sessions WHERE id=$1)`, id)
		for _, want := range []string{"add() subtracts", "Agent handoff", expectedBranch, "Fixed add() in src/calc.mjs", "Add unit tests for add()"} {
			if !strings.Contains(desc, want) {
				t.Fatalf("ticket description missing %q: %q", want, desc)
			}
		}
		// Session MCP token must be revoked once the session finishes.
		if active := s.value(`SELECT count(*)::text FROM agent_session_tokens WHERE session_id=$1 AND revoked_at IS NULL`, id); active != "0" {
			t.Fatalf("expected all session tokens revoked, active=%s", active)
		}
		if total := s.value(`SELECT count(*)::text FROM agent_session_tokens WHERE session_id=$1`, id); total == "0" {
			t.Fatalf("expected at least one session token minted")
		}
		if text := s.last(id).Text; !strings.Contains(text, "time limit of 60 minutes") || !strings.Contains(text, expectedBranch) {
			t.Fatalf("unexpected error note: %q", text)
		}
		s.cleaned()
	})

	t.Run("claude cost limit with failing wrap-up triggers runner fallback", func(t *testing.T) {
		script := `if [ -f "$STILL_DIR/wrapup.md" ]; then exit 1; fi
` + fix + `echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true,"result":"Budget exceeded","total_cost_usd":5.01,"usage":{"input_tokens":1000,"output_tokens":200}}'
exit 1
`
		s := setup(t, script)
		id := s.delegate()
		s.start()

		failed := s.reaches(id, api.AgentSessionFailed)
		if failed.PullUrl == nil || len(s.hub.PullsFor(repoName)) != 1 {
			t.Fatalf("expected pushed draft PR on cost limit, got %+v", failed)
		}
		expectedBranch := "WR-1-agent-" + id[:8]
		desc := s.value(`SELECT description FROM issues WHERE id=(SELECT issue_id FROM agent_sessions WHERE id=$1)`, id)
		for _, want := range []string{"add() subtracts", "Agent handoff", expectedBranch, "https://github.com/acme/widget/pull/1", "src/calc.mjs"} {
			if !strings.Contains(desc, want) {
				t.Fatalf("fallback description missing %q: %q", want, desc)
			}
		}
		if text := s.last(id).Text; !strings.Contains(text, "cost limit of $5.00") || !strings.Contains(text, expectedBranch) {
			t.Fatalf("unexpected error note: %q", text)
		}
		s.cleaned()
	})
}

func TestNextLoopContinuesBranchAndStacksCommits(t *testing.T) {
	// Session 1 hits time limit and pushes partial work on WR-1-agent-<s1>.
	// Session 2 runs on the SAME issue, checks out WR-1-agent-<s1> at commit1,
	// stacks commit2 on top, and updates the SAME draft PR #1!
	script := `if [ -f "$STILL_DIR/wrapup.md" ] && [ ! -f "$STILL_DIR/wrapup.status" ]; then
  echo '{"type":"result","subtype":"success","is_error":false,"result":"Done: step 1. Left: step 2.","total_cost_usd":0.01,"usage":{"input_tokens":10,"output_tokens":10}}'
  exit 0
fi
cat > "$STILL_DIR/received"
git branch --show-current > "$STILL_DIR/git-branch"
if grep -q "step 1 done" src/calc.mjs; then
  echo 'export const add = (a, b) => a + b // step 2 done' > src/calc.mjs
  echo 'test ok' > src/calc.test.mjs
  ` + success + `
else
  echo 'export const add = (a, b) => a + b // step 1 done' > src/calc.mjs
  exit 124
fi
`
	s := setup(t, script)
	s.start()

	// Create issue and run Session 1.
	s1 := s.delegate()
	issueID := s.value(`SELECT issue_id FROM agent_sessions WHERE id=$1`, s1)
	s1Done := s.reaches(s1, api.AgentSessionFailed)
	branch1 := "WR-1-agent-" + s1[:8]
	if s1Done.PullUrl == nil || *s1Done.PullUrl != "https://github.com/acme/widget/pull/1" {
		t.Fatalf("session 1 should open PR #1, got %+v", s1Done)
	}
	if stored := s.value(`SELECT branch FROM agent_session_repositories WHERE session_id=$1`, s1); stored != branch1 {
		t.Fatalf("session 1 stored branch=%q, want %q", stored, branch1)
	}
	// Serve the continued branch's files at commit1 when session 2 downloads its tarball!
	commit1 := ""
	for _, p := range s.hub.PullsFor(repoName) {
		if p.HeadBranch == branch1 {
			commit1 = p.HeadSHA
		}
	}
	if commit1 == "" {
		t.Fatalf("missing commit1 on branch %s", branch1)
	}
	s.hub.SetTarballForRef(repoName, commit1, archive(t, map[string]string{
		"src/calc.mjs": "export const add = (a, b) => a + b // step 1 done\n",
		"old.txt":      "old\n",
	}))
	s.cleaned()

	// Delegate Session 2 to the SAME issue.
	s2 := s.delegateIssue(issueID, s.agentID)
	s2Done := s.reaches(s2, api.AgentSessionDone)
	if s2Done.PullUrl == nil || *s2Done.PullUrl != "https://github.com/acme/widget/pull/1" {
		t.Fatalf("session 2 should update PR #1, got %+v", s2Done)
	}
	if len(s.hub.PullsFor(repoName)) != 1 {
		t.Fatalf("expected 1 PR total across loops, got %+v", s.hub.PullsFor(repoName))
	}
	if stored2 := s.value(`SELECT branch FROM agent_session_repositories WHERE session_id=$1`, s2); stored2 != branch1 {
		t.Fatalf("session 2 should reuse %q, got %q", branch1, stored2)
	}
	// Verify tarball was downloaded at commit1 (the continuation branch HEAD).
	refs := s.hub.TarballRefs(repoName)
	if !slices.Contains(refs, commit1) {
		t.Fatalf("session 2 did not download continuation commit %s; refs=%v", commit1, refs)
	}
	// Verify commit2 is stacked directly on top of commit1 on branch1.
	files, parents := s.hub.Commit(repoName, branch1)
	if !slices.Equal(parents, []string{commit1}) {
		t.Fatalf("expected commit2 parent=%s, got %v", commit1, parents)
	}
	if string(files["src/calc.mjs"].Content) != "export const add = (a, b) => a + b // step 2 done\n" || string(files["src/calc.test.mjs"].Content) != "test ok\n" {
		t.Fatalf("unexpected commit2 files: %+v", files)
	}
	if startNote := s.session(s2).Activities[1].Text; !strings.Contains(startNote, "continuing "+branch1) {
		t.Fatalf("expected continuation start note, got %q", startNote)
	}
	s.cleaned()
}

func TestNextLoopContinuesFromDescriptionFallbackAndSkipsMergedOrClosed(t *testing.T) {
	t.Run("description fallback when DB has no prior branch", func(t *testing.T) {
		s := setup(t, fix+success)
		s.start()
		s.issues++
		prevBranch := "WR-1-agent-deadbeef"
		prevSHA := strings.Repeat("c3", 20)
		s.hub.AddBranch(repoName, prevBranch, prevSHA)
		s.hub.UpsertPull(repoName, githubtest.Pull{Number: 1, State: "open", Draft: true, HeadBranch: prevBranch, HeadSHA: prevSHA, BaseBranch: "main"})
		issue := s.value(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,description,body)
			VALUES ($1,$2,$3,'Fix add',$4,$5,$3,'Spec','{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Agent handoff"}]},{"type":"paragraph","content":[{"type":"text","text":"acme/widget: WR-1-agent-deadbeef"}]}]}') RETURNING id`,
			s.ws, s.project, s.issues, s.column, s.owner)

		id := s.delegateIssue(issue, s.agentID)
		done := s.reaches(id, api.AgentSessionDone)
		if done.PullUrl == nil || *done.PullUrl != "https://github.com/acme/widget/pull/1" {
			t.Fatalf("expected continuation of PR #1, got %+v", done)
		}
		if stored := s.value(`SELECT branch FROM agent_session_repositories WHERE session_id=$1`, id); stored != prevBranch {
			t.Fatalf("expected branch %q from description fallback, got %q", prevBranch, stored)
		}
		s.cleaned()
	})

	for _, state := range []string{"merged", "closed"} {
		t.Run("skips "+state+" branch", func(t *testing.T) {
			s := setup(t, fix+success)
			s.start()
			s1 := s.delegate()
			issueID := s.value(`SELECT issue_id FROM agent_sessions WHERE id=$1`, s1)
			s.reaches(s1, api.AgentSessionDone)
			branch1 := "WR-1-agent-" + s1[:8]
			// Mark PR #1 as merged or closed on GitHub.
			pulls := s.hub.PullsFor(repoName)
			pulls[0].State = state
			s.hub.SetPulls(repoName, pulls...)
			s.cleaned()

			s2 := s.delegateIssue(issueID, s.agentID)
			s.reaches(s2, api.AgentSessionDone)
			branch2 := "WR-1-agent-" + s2[:8]
			if stored := s.value(`SELECT branch FROM agent_session_repositories WHERE session_id=$1`, s2); stored != branch2 || stored == branch1 {
				t.Fatalf("expected fresh branch %q when prior branch is %s, got %q", branch2, state, stored)
			}
			if len(s.hub.PullsFor(repoName)) != 2 {
				t.Fatalf("expected a new PR #2, got %+v", s.hub.PullsFor(repoName))
			}
			s.cleaned()
		})
	}
}
