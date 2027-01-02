package runner

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
)

// TestLiveOpenSandbox proves on a real server what a fake one cannot: that the
// machine never has the key, that the provider gets it, and that nothing else
// can be reached. It costs nothing. ops/opensandbox/README.md says how to run it.
func TestLiveOpenSandbox(t *testing.T) {
	url := os.Getenv("STILL_LIVE_OPENSANDBOX_URL")
	if url == "" {
		t.Skip("STILL_LIVE_OPENSANDBOX_URL is not set")
	}
	const secret = "synthetic-model-key-0123456789"
	// The public echo service stands in for the AI provider.
	const host = "httpbin.org"
	ctx := t.Context()
	connection := agents.Connection{Provider: api.SandboxOpenSandbox, Key: os.Getenv("STILL_LIVE_OPENSANDBOX_KEY"),
		Config: api.AgentConnectionConfig{ServerUrl: url, Image: os.Getenv("STILL_LIVE_OPENSANDBOX_IMAGE"), Vcpus: 1, MemoryMiB: 2048}}
	box, err := open(connection, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := box.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{labelSession: "live-test", labelAttempt: "1", labelWorkspace: "live-test"}
	m, err := box.Create(ctx, CreateRequest{Labels: labels, Lifetime: 10 * time.Minute, AllowDomains: append([]string{host}, packageDomains...),
		Key: ModelKey{Name: placeholderName, Value: secret, Host: host, APIKey: true, Bearer: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = box.Delete(t.Context(), m.ID) })
	if list, err := box.List(ctx, labels); err != nil || len(list) != 1 || list[0].ID != m.ID || list[0].State != stateRunning {
		t.Fatalf("%+v %v", list, err)
	}
	run := func(script string) (string, int) {
		t.Helper()
		out, err := box.Exec(ctx, m.ID, ExecRequest{Script: script, Timeout: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return out.Stdout, out.ExitCode
	}

	t.Run("the machine has a placeholder", func(t *testing.T) {
		out, _ := run(`printenv STILL_AI_KEY; env; tr '\0' '\n' </proc/1/environ`)
		if !strings.HasPrefix(out, keyPlaceholder+"\n") || strings.Contains(out, secret) {
			t.Error("wrong environment")
		}
	})
	t.Run("the provider gets the key", func(t *testing.T) {
		out, code := run(`curl -sS -m 40 -H "x-api-key: $STILL_AI_KEY" -H "Authorization: Bearer $STILL_AI_KEY" https://` + host + `/headers`)
		if code != 0 || strings.Count(out, secret) != 2 || !strings.Contains(out, "Bearer "+secret) || strings.Contains(out, keyPlaceholder) {
			t.Errorf("exit code %d: %s", code, out)
		}
	})
	t.Run("nothing else can be reached", func(t *testing.T) {
		for _, target := range []string{"https://example.com", "https://github.com", "https://1.1.1.1", "http://169.254.169.254"} {
			if out, code := run("curl -sS -k -m 8 -o /dev/null -w '%{http_code}' " + target); code == 0 {
				t.Errorf("reached %s: %s", target, out)
			}
		}
		if out, code := run("curl -sS -m 30 -o /dev/null -w '%{http_code}' https://registry.npmjs.org/is-odd"); code != 0 || out != "200" {
			t.Errorf("no packages: %d %s", code, out)
		}
	})
	t.Run("a session runs", func(t *testing.T) {
		j := &agents.Job{SessionID: "live", Attempt: 1, Started: time.Now(), Sandbox: api.SandboxOpenSandbox}
		j.Settings = agents.Settings{Tool: api.AgentToolPi, Model: "none", MaxMinutes: 1, MaxCostCents: 1,
			Endpoint: &agents.Endpoint{Name: "Echo", Protocol: api.AgentProtocolOpenAI, BaseURL: "https://" + host + "/status/401",
				Model: &api.AgentModel{Id: "none", InputPrice: 1, OutputPrice: 1}}}
		work := machine{box: box, id: m.ID, dir: box.WorkDir() + "/live"}
		for name, data := range map[string][]byte{"repo.tar.gz": archive(t, map[string]string{"repo-1/a.txt": "one\n"}), "prompt.md": []byte("Say hello."), "run.sh": runScript} {
			if err := work.upload(ctx, name, data); err != nil {
				t.Fatal(name, err)
			}
		}
		if _, err := work.run(ctx, "setup", setupScript, time.Minute, nil); err != nil {
			t.Fatal(err)
		}
		w := &Worker{}
		if err := w.launch(ctx, j, work); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Minute)
		var state string
		for !strings.HasPrefix(state, "exited") && time.Now().Before(deadline) {
			time.Sleep(time.Second)
			if state, _, err = peek(ctx, work, 0); err != nil {
				t.Fatal(err)
			}
		}
		// The echo service is no AI, so Pi itself must fail. Its words are the proof
		// that it started and was allowed to ask.
		if state != "exited 1" && state != "exited 0" {
			t.Error(state)
		}
		if _, code := run("cd " + work.dir + "/repo && echo two > a.txt"); code != 0 {
			t.Fatal(code)
		}
		all, _, err := collect(ctx, work, []agents.Source{{Dir: "."}})
		changes := all["."]
		if err != nil || len(changes) != 1 || changes[0].Path != "a.txt" || string(changes[0].Content) != "two\n" {
			t.Errorf("%+v %v", changes, err)
		}
	})

	if err := box.Delete(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := box.Get(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Error("the machine is still there", err)
	}
}
