package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/instabox/instaboxtest"
)

// The live trial in ops/instabox promises to take the runner's path. It has its
// own client, so this runs it here and compares what it asks for.
func TestLiveTrialTakesTheRunnersPath(t *testing.T) {
	t.Parallel()
	script, err := filepath.Abs("../../../../ops/instabox/runner-path.py")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Skip("ops/instabox is not here")
	}
	for _, tool := range []string{"python3", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is required")
		}
	}
	run := func(fake *instaboxtest.Fake) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "python3", "-I", script, "--skip-network", "--poll", "0.1", "--evidence", t.TempDir())
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "INSTABOX_API_URL=" + fake.URL(), "INSTABOX_API_KEY=" + instaboxtest.Key}
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), instaboxtest.Key) || strings.Contains(string(out), "upstream-detail") {
			t.Fatal("unsafe output", string(out))
		}
		return string(out), err
	}

	fake := instaboxtest.New(t, "sleep 0.5\nsed -i.bak 's/a - b/a + b/' src/calc.mjs && rm src/calc.mjs.bak\n"+success, "CALVIN_KEY")
	fake.Limit(1)
	var asked instaboxtest.Request
	fake.Hook("exec", func() { asked = fake.Machines()[0].Request })
	out, err := run(fake)
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"agent_state='exited 0' seen_running=true", "key_in_machine=placeholder", "changed=1", "fixture_tests=passed", "deleted=yes", "result=passed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	if len(fake.Machines()) != 0 {
		t.Fatal("left its machine behind")
	}
	data, err := json.Marshal(instaBoxRequest(machineRequest(&agents.Job{SessionID: "s", Attempt: 1, WorkspaceID: "w", Sandbox: api.SandboxInstaBox,
		Settings: agents.Settings{Provider: "anthropic", Endpoint: &agents.Endpoint{BaseURL: "https://api.anthropic.com"}, KeyName: "CALVIN_KEY", MaxMinutes: 20}}, "")))
	if err != nil {
		t.Fatal(err)
	}
	var want instaboxtest.Request
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	want.Metadata, asked.Metadata = nil, nil
	if !reflect.DeepEqual(asked, want) {
		t.Fatalf("the trial asks for\n%+v\nthe runner for\n%+v", asked, want)
	}

	// A failing agent must not cost a machine either, nor a key that cannot delete go unseen.
	fake = instaboxtest.New(t, "exit 1\n", "CALVIN_KEY")
	if out, err := run(fake); err == nil || !strings.Contains(out, "deleted=yes") || len(fake.Machines()) != 0 {
		t.Fatal(err, out)
	}
	fake = instaboxtest.New(t, "exit 1\n", "CALVIN_KEY")
	fake.Fail("delete", 100, 403, "missing_scope", false)
	if out, err := run(fake); err == nil || !strings.Contains(out, "code=missing_scope") || !strings.Contains(out, "instabox rm m_1 --yes") {
		t.Fatal(err, out)
	}
}
