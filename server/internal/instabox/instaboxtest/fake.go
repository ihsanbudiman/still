// Package instaboxtest is a synthetic InstaBox API. Each machine is a folder on
// this computer, and exec really runs the command there, so tests cover the
// scripts too. It refuses what the real API documents as refused.
package instaboxtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	Key = "ibk_synthetic"
	// Home is the folder inside a machine that commands and files may use.
	Home = "/data/home/agent"
)

// Request is a create body with the documented fields that Still sends.
type Request struct {
	TemplateID         string            `json:"templateId"`
	VCPUs              int               `json:"vcpus"`
	MemMiB             int               `json:"memMiB"`
	Metadata           map[string]string `json:"metadata"`
	DeleteAfterSeconds int               `json:"deleteAfterSeconds"`
	Vault              *bool             `json:"vault"`
	Secrets            []string          `json:"secrets"`
	NetworkPolicy      struct {
		Outbound     string   `json:"outbound"`
		AllowDomains []string `json:"allowDomains"`
	} `json:"networkPolicy"`
}

type Machine struct {
	ID, State string
	Request   Request
	// AutoSuspended machines wake up on use. Others need a resume.
	AutoSuspended bool
}

type fault struct {
	status    int
	code      string
	retryable bool
	after     time.Duration
}

type Fake struct {
	t      *testing.T
	server *httptest.Server
	root   string

	mu       sync.Mutex
	machines []*Machine
	secrets  []string
	limit    int
	late     bool
	calls    map[string]int
	faults   map[string][]fault
	hooks    map[string]func()
	seq      int
}

// PiVersion is what the stand-in for Pi says it is. With another version than
// the runner's, run.sh would install the real Pi.
const PiVersion = "1.11.0"

// New starts a fake with a stand-in for the coding tool, whichever one a session
// uses. secrets are the names of the keys saved in the account.
func New(t *testing.T, tool string, secrets ...string) *Fake {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is required")
	}
	f := &Fake{t: t, root: t.TempDir(), secrets: secrets, calls: map[string]int{}, faults: map[string][]fault{}, hooks: map[string]func(){}}
	Tools(t, filepath.Join(f.root, "bin"), tool)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		f.server.Close()
		f.mu.Lock()
		machines := slices.Clone(f.machines)
		f.mu.Unlock()
		for _, m := range machines {
			f.Lose(m.ID)
		}
	})
	return f
}

// Tools writes stand-ins for the programs on a machine into a folder that comes
// first in PATH. tool is a bash script that acts as every coding tool.
func Tools(t *testing.T, bin, tool string) {
	t.Helper()
	files := map[string]string{"claude": "#!/bin/bash\n" + tool,
		"pi": "#!/bin/bash\n[ \"$1\" = --version ] && { echo " + PiVersion + "; exit; }\n" + tool}
	// macOS lacks timeout and setsid. The stand-ins do what the scripts need.
	for name, script := range map[string]string{"timeout": timeoutScript, "setsid": setsidScript} {
		if _, err := exec.LookPath(name); err != nil {
			files[name] = script
		}
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range files {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// timeout -k KILL LIMIT command
const timeoutScript = `#!/usr/bin/perl
use POSIX;
shift; my ($kill, $limit) = (shift, shift);
$limit =~ s/s$//;
my $pid = fork;
if (!$pid) { setpgid(0, 0); exec @ARGV; exit 127 }
my ($sent, $passed) = (0, 0);
$SIG{ALRM} = sub { $sent++ ? kill('-KILL', $pid) : (kill('-TERM', $pid), alarm $kill) };
$SIG{TERM} = sub { kill('-TERM', $pid); alarm $kill; $sent = 1; $passed = 1 };
alarm $limit;
while (waitpid($pid, 0) == -1 && $! == EINTR) {}
my $status = $?;
exit 137 if $sent > 1;
exit 124 if $sent && !$passed;
exit($status & 127 ? 128 + ($status & 127) : $status >> 8);
`

const setsidScript = `#!/usr/bin/perl
use POSIX;
setsid() == -1 and die "already a group leader";
exec @ARGV;
exit 127;
`

func (f *Fake) URL() string { return f.server.URL }

// Limit is how many machines the plan allows, in any state. 0 means no limit.
func (f *Fake) Limit(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.limit = n
}

// HoldSecrets makes new machines start without their keys, which InstaBox may
// deliver a moment later. DeliverSecrets does that.
func (f *Fake) HoldSecrets() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.late = true
}

func (f *Fake) DeliverSecrets() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.late = false
	for _, m := range f.machines {
		f.profile(m, true)
	}
}

// profile is what a login shell on the machine reads. The stand-ins come first
// in PATH, whatever this computer has installed.
func (f *Fake) profile(m *Machine, secrets bool) {
	text := "export PATH='" + filepath.Join(f.root, "bin") + "':\"$PATH\"\n"
	if secrets {
		for _, name := range m.Request.Secrets {
			text += "export " + name + "=ibsec_placeholder_" + name + "\n"
		}
	}
	path := filepath.Join(f.root, m.ID, ".bash_profile")
	f.write(path+".tmp", []byte(text), 0o644)
	if err := os.Rename(path+".tmp", path); err != nil {
		f.t.Error(err)
	}
}

func (f *Fake) write(path string, data []byte, mode os.FileMode) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Error(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		f.t.Error(err)
	}
}

// Machines lists what exists now, oldest first.
func (f *Fake) Machines() []Machine {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Machine
	for _, m := range f.machines {
		out = append(out, *m)
	}
	return out
}

// Add puts a machine there that Still did not ask for.
func (f *Fake) Add(metadata map[string]string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.add(Request{Metadata: metadata}).ID
}

func (f *Fake) add(r Request) *Machine {
	f.seq++
	m := &Machine{ID: fmt.Sprintf("m_%d", f.seq), State: "running", Request: r}
	f.machines = append(f.machines, m)
	f.profile(m, !f.late)
	return m
}

func (f *Fake) SetState(id, state string, auto bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m := f.find(id); m != nil {
		m.State, m.AutoSuspended = state, auto
	}
}

// Lose makes a machine disappear with everything on it.
func (f *Fake) Lose(id string) {
	f.mu.Lock()
	f.machines = slices.DeleteFunc(f.machines, func(m *Machine) bool { return m.ID == id })
	f.mu.Unlock()
	// Everything goes at once, like with a real machine: what still runs must not
	// see half of its files, or leave an exit code. It may still be writing.
	gone := filepath.Join(f.root, "gone-"+id)
	_ = os.Rename(filepath.Join(f.root, id), gone)
	for range 20 {
		if os.RemoveAll(gone) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Read returns a file of a machine, or nil.
func (f *Fake) Read(id, path string) []byte {
	data, _ := os.ReadFile(f.local(id, path))
	return data
}

// Put writes a file on a machine.
func (f *Fake) Put(id, path string, data []byte) { f.write(f.local(id, path), data, 0o644) }

// Fail answers the next calls of a kind (create, get, list, exec, upload,
// download, delete, resume or operation) with an error. "operation" is the look
// at an accepted request. Status 200 there means that the request itself failed;
// with no_capacity the machine is gone then, as InstaBox documents.
func (f *Fake) Fail(kind string, times, status int, code string, retryable bool) {
	f.fail(kind, times, fault{status, code, retryable, 0})
}

// CoolDown refuses a kind like InstaBox does for a machine that ran for as long
// as the plan allows. after is what it says about when to try again, if not 0.
func (f *Fake) CoolDown(kind string, times int, after time.Duration) {
	f.fail(kind, times, fault{409, "machine_cooldown", true, after})
}

func (f *Fake) fail(kind string, times int, e fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range times {
		f.faults[kind] = append(f.faults[kind], e)
	}
}

// Heal ends the failures of a kind.
func (f *Fake) Heal(kind string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.faults, kind)
}

// Hook runs once, before the next call of a kind is answered.
func (f *Fake) Hook(kind string, do func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hooks[kind] = do
}

func (f *Fake) Calls(kind string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[kind]
}

func (f *Fake) find(id string) *Machine {
	for _, m := range f.machines {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func (f *Fake) local(id, path string) string {
	return strings.ReplaceAll(path, Home, filepath.Join(f.root, id))
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (e fault) body() map[string]any {
	out := map[string]any{"code": e.code, "message": "upstream-detail", "retryable": e.retryable, "requestId": "req_synthetic"}
	if e.after > 0 {
		out["retryAfterSeconds"] = int(e.after.Seconds())
	}
	return out
}

func refuse(w http.ResponseWriter, e fault) {
	reply(w, e.status, map[string]any{"error": e.body()})
}

func view(m *Machine) map[string]any {
	return map[string]any{"id": m.ID, "name": m.ID, "state": m.State, "metadata": m.Request.Metadata}
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	id, action := "", ""
	if len(parts) > 2 {
		id = parts[2]
	}
	if len(parts) > 3 {
		action = strings.Join(parts[3:], "/")
	}
	kind := map[string]string{
		"POST ": "create", "GET ": "list", "POST exec": "exec", "PUT files": "upload", "GET files/content": "download",
		"POST resume": "resume", "POST suspend": "suspend",
	}[r.Method+" "+action]
	switch {
	case r.Header.Get("X-API-Key") != Key:
		refuse(w, fault{status: 401, code: "invalid_key"})
		return
	case len(parts) < 2 || parts[0] != "v1":
		refuse(w, fault{status: 404, code: "not_found"})
		return
	case parts[1] == "operations":
		kind = "operation"
	case id != "" && action == "":
		kind = map[string]string{"GET": "get", "DELETE": "delete"}[r.Method]
	}
	f.mu.Lock()
	f.calls[kind]++
	hook := f.hooks[kind]
	delete(f.hooks, kind)
	var failing *fault
	if list := f.faults[kind]; len(list) > 0 {
		failing, f.faults[kind] = &list[0], list[1:]
	}
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if kind == "operation" {
		machine := strings.TrimPrefix(id, "op_")
		switch {
		case failing == nil:
			reply(w, 200, map[string]any{"id": id, "machineId": machine, "state": "succeeded"})
		case failing.status == 200:
			if failing.code == "no_capacity" {
				f.Lose(machine)
			}
			reply(w, 200, map[string]any{"id": id, "machineId": machine, "state": "failed", "error": failing.body()})
		default:
			refuse(w, *failing)
		}
		return
	}
	if failing != nil {
		refuse(w, *failing)
		return
	}
	if slices.Contains([]string{"create", "delete", "resume", "suspend"}, kind) && r.Header.Get("Idempotency-Key") == "" {
		refuse(w, fault{status: 400, code: "bad_request"})
		return
	}
	accepted := func(id string) {
		reply(w, 202, map[string]any{"id": "op_" + id, "machineId": id, "state": "queued"})
	}
	switch kind {
	case "create":
		var in Request
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil {
			refuse(w, fault{status: 400, code: "unknown_field"})
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, name := range in.Secrets {
			if !slices.Contains(f.secrets, name) {
				refuse(w, fault{status: 400, code: "bad_request"})
				return
			}
		}
		if f.limit > 0 && len(f.machines) >= f.limit {
			refuse(w, fault{status: 429, code: "quota_exceeded"})
			return
		}
		accepted(f.add(in).ID)
		return
	case "list":
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []any{}
		for _, m := range f.machines {
			match := true
			for _, label := range r.URL.Query()["metadata"] {
				k, v, _ := strings.Cut(label, ":")
				match = match && m.Request.Metadata[k] == v
			}
			if match {
				out = append(out, view(m))
			}
		}
		reply(w, 200, map[string]any{"machines": out, "nextCursor": nil})
		return
	}

	f.mu.Lock()
	m := f.find(id)
	if m == nil {
		f.mu.Unlock()
		refuse(w, fault{status: 404, code: "not_found"})
		return
	}
	if kind == "resume" && m.State == "suspended" || m.AutoSuspended && slices.Contains([]string{"exec", "upload", "download"}, kind) {
		m.State, m.AutoSuspended = "running", false
	}
	current := *m
	f.mu.Unlock()
	switch kind {
	case "get":
		reply(w, 200, view(&current))
		return
	case "delete":
		if r.Header.Get("X-Confirm-Delete") != id {
			refuse(w, fault{status: 409, code: "delete_confirmation_required"})
			return
		}
		f.Lose(id)
		accepted(id)
		return
	case "resume":
		accepted(id)
		return
	}
	if current.State != "running" {
		refuse(w, fault{status: 409, code: "machine_not_running"})
		return
	}
	switch path := r.URL.Query().Get("path"); kind {
	case "upload":
		data, _ := io.ReadAll(r.Body)
		f.write(f.local(id, path), data, 0o644)
		reply(w, 201, map[string]any{"path": path})
	case "download":
		data, err := os.ReadFile(f.local(id, path))
		if err != nil {
			refuse(w, fault{status: 404, code: "not_found"})
			return
		}
		_, _ = w.Write(data)
	case "exec":
		f.exec(w, r, &current)
	default:
		refuse(w, fault{status: 404, code: "not_found"})
	}
}

func (f *Fake) exec(w http.ResponseWriter, r *http.Request, m *Machine) {
	var in struct {
		Cmd            string            `json:"cmd"`
		Envs           map[string]string `json:"envs"`
		TimeoutSeconds int               `json:"timeoutSeconds"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Cmd == "" || in.TimeoutSeconds > 600 {
		refuse(w, fault{status: 400, code: "bad_request"})
		return
	}
	// Only what a real machine would have: nothing of the test's environment.
	cmd := exec.Command("bash", "-lc", in.Cmd)
	cmd.Dir = f.root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(f.root, m.ID), "GIT_CONFIG_NOSYSTEM=1"}
	for k, v := range in.Envs {
		cmd.Env = append(cmd.Env, k+"="+f.local(m.ID, v))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		code = max(cmd.ProcessState.ExitCode(), 1)
		f.t.Logf("exec exited %d: %s", code, stderr.String())
	}
	reply(w, 200, map[string]any{"stdout": stdout.String(), "stderr": stderr.String(), "exitCode": code})
}
