// Package opensandboxtest is a synthetic OpenSandbox server. Each sandbox is a
// folder on this computer, and commands really run there, so tests cover the
// scripts too. Its answers have the form that server 1.3.1 gave in a live trial.
package opensandboxtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"still/internal/instabox/instaboxtest"
	"still/internal/opensandbox"
)

const (
	Key = "synthetic-opensandbox-key"
	// Dir is the folder inside a sandbox that commands and files may use.
	Dir = "/tmp/still"

	command = "proxy/44772/command"
	upload  = "proxy/44772/files/upload"
	getFile = "proxy/44772/files/download"
	ready   = "proxy/44772/ping"
)

type Sandbox struct {
	ID, State string
	Request   opensandbox.CreateRequest
	Vault     *opensandbox.Vault
}

type fault struct {
	status        int
	code, message string
}

type Fake struct {
	t      *testing.T
	server *httptest.Server
	root   string

	mu        sync.Mutex
	sandboxes []*Sandbox
	egress    string
	enforced  string
	late      int
	noKey     bool
	calls     map[string]int
	faults    map[string][]fault
	hooks     map[string]func()
	seq       int
}

// New starts a fake with a stand-in for the coding tool.
func New(t *testing.T, tool string) *Fake {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is required")
	}
	f := &Fake{t: t, root: t.TempDir(), egress: "dns+nft", enforced: "dns+nft", calls: map[string]int{}, faults: map[string][]fault{}, hooks: map[string]func(){}}
	instaboxtest.Tools(t, filepath.Join(f.root, "bin"), tool)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		f.server.Close()
		for _, s := range f.Sandboxes() {
			f.Lose(s.ID)
		}
	})
	return f
}

func (f *Fake) URL() string { return f.server.URL }

func (f *Fake) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// Egress is the server's [egress] mode: "dns+nft", "dns", or empty for none.
func (f *Fake) Egress(mode string) { f.set(func() { f.egress = mode }) }

// Enforced is what a sandbox says about its network, whatever was asked for.
func (f *Fake) Enforced(mode string) { f.set(func() { f.enforced = mode }) }

// StartSlowly makes the first calls into each new sandbox fail, as they do while
// it starts.
func (f *Fake) StartSlowly(calls int) { f.set(func() { f.late = calls }) }

// WithoutKey turns the server's authentication off.
func (f *Fake) WithoutKey() { f.set(func() { f.noKey = true }) }

// Fail answers the next calls of a kind with an error: create, get, list, delete,
// resume, vault, policy, ready, exec, upload or download.
func (f *Fake) Fail(kind string, times, status int, code, message string) {
	f.set(func() {
		for range times {
			f.faults[kind] = append(f.faults[kind], fault{status, code, message})
		}
	})
}

// Heal ends the failures of a kind.
func (f *Fake) Heal(kind string) { f.set(func() { delete(f.faults, kind) }) }

// Hook runs once, before the next call of a kind is answered.
func (f *Fake) Hook(kind string, do func()) { f.set(func() { f.hooks[kind] = do }) }

func (f *Fake) Calls(kind string) (n int) {
	f.set(func() { n = f.calls[kind] })
	return n
}

// Sandboxes lists what exists now, oldest first.
func (f *Fake) Sandboxes() (out []Sandbox) {
	f.set(func() {
		for _, s := range f.sandboxes {
			out = append(out, *s)
		}
	})
	return out
}

// Add puts a sandbox there that Still did not finish, or did not ask for.
func (f *Fake) Add(metadata map[string]string) (id string) {
	f.set(func() { id = f.add(opensandbox.CreateRequest{Metadata: metadata}).ID })
	return id
}

func (f *Fake) add(r opensandbox.CreateRequest) *Sandbox {
	f.seq++
	s := &Sandbox{ID: fmt.Sprintf("sbx-%d", f.seq), State: "Running", Request: r}
	f.sandboxes = append(f.sandboxes, s)
	return s
}

func (f *Fake) SetState(id, state string) {
	f.set(func() {
		if s := f.find(id); s != nil {
			s.State = state
		}
	})
}

// Lose makes a sandbox disappear with everything in it.
func (f *Fake) Lose(id string) {
	f.set(func() {
		f.sandboxes = slices.DeleteFunc(f.sandboxes, func(s *Sandbox) bool { return s.ID == id })
	})
	// At once, because what still runs there must not see half of its files.
	gone := filepath.Join(f.root, "gone-"+id)
	_ = os.Rename(filepath.Join(f.root, id), gone)
	for range 20 {
		if os.RemoveAll(gone) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *Fake) find(id string) *Sandbox {
	if i := slices.IndexFunc(f.sandboxes, func(s *Sandbox) bool { return s.ID == id }); i >= 0 {
		return f.sandboxes[i]
	}
	return nil
}

func (f *Fake) local(id, path string) string {
	return strings.ReplaceAll(path, Dir, filepath.Join(f.root, id))
}

// Read returns a file of a sandbox, or nil.
func (f *Fake) Read(id, path string) []byte {
	data, _ := os.ReadFile(f.local(id, path))
	return data
}

// Put writes a file into a sandbox.
func (f *Fake) Put(id, path string, data []byte) {
	path = f.local(id, path)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o600)); err != nil {
		f.t.Error(err)
	}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, map[string]string{"code": code, "message": message})
}

func view(s *Sandbox) map[string]any {
	return map[string]any{"id": s.ID, "status": map[string]string{"state": s.State}, "metadata": s.Request.Metadata}
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	switch given := r.Header.Get("OPEN-SANDBOX-API-KEY"); {
	case f.open():
	case given == "":
		refuse(w, 401, "MISSING_API_KEY", "Authentication credentials are missing.")
		return
	case given != Key:
		refuse(w, 401, "INVALID_API_KEY", "Authentication credentials are invalid.")
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/sandboxes")
	id, action, _ := strings.Cut(strings.Trim(rest, "/"), "/")
	kind := map[string]string{"GET ": "get", "DELETE ": "delete", "POST resume": "resume", "POST credential-vault": "vault",
		"GET networkpolicy": "policy", "GET " + ready: "ready", "POST " + command: "exec", "POST " + upload: "upload", "GET " + getFile: "download"}[r.Method+" "+action]
	if id == "" {
		kind = map[string]string{"GET": "list", "POST": "create"}[r.Method]
	}
	if !ok || kind == "" {
		http.Error(w, "404 page not found", 404)
		return
	}
	var hook func()
	var failing *fault
	f.set(func() {
		f.calls[kind]++
		hook = f.hooks[kind]
		delete(f.hooks, kind)
		if list := f.faults[kind]; len(list) > 0 {
			failing, f.faults[kind] = &list[0], list[1:]
		}
	})
	if hook != nil {
		hook()
	}
	if failing != nil {
		refuse(w, failing.status, failing.code, failing.message)
		return
	}
	switch kind {
	case "create":
		f.create(w, r)
		return
	case "list":
		f.list(w, r)
		return
	}
	var current Sandbox
	var found, early bool
	f.set(func() {
		if s := f.find(id); s != nil {
			current, found = *s, true
		}
		if kind != "get" && kind != "delete" && f.late > 0 {
			f.late--
			early = true
		}
	})
	inside := kind != "get" && kind != "delete" && kind != "resume"
	switch {
	case !found:
		refuse(w, 404, "DOCKER::SANDBOX_NOT_FOUND", "Sandbox "+id+" not found.")
		return
	case early, inside && current.State != "Running":
		refuse(w, 502, "BACKEND_RESPONSE_FAILED", "Could not connect to the backend sandbox")
		return
	}
	switch kind {
	case "get":
		reply(w, 200, view(&current))
	case "delete":
		f.Lose(id)
		w.WriteHeader(204)
	case "resume":
		if current.State != "Paused" {
			refuse(w, 409, "DOCKER::SANDBOX_NOT_PAUSED", "Sandbox is not paused.")
			return
		}
		f.SetState(id, "Running")
		w.WriteHeader(202)
	case "ready":
		w.WriteHeader(200)
	case "policy":
		f.mu.Lock()
		mode := f.enforced
		f.mu.Unlock()
		reply(w, 200, map[string]any{"status": "ok", "mode": "enforcing", "enforcementMode": mode, "policy": current.Request.NetworkPolicy})
	case "vault":
		var in opensandbox.Vault
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&in); err != nil || len(in.Credentials) == 0 || len(in.Bindings) == 0 {
			http.Error(w, "invalid credential vault", 400)
			return
		}
		if current.Vault != nil {
			http.Error(w, "credential vault already exists", http.StatusConflict)
			return
		}
		f.set(func() {
			if s := f.find(id); s != nil {
				s.Vault = &in
			}
		})
		reply(w, 201, map[string]any{"revision": 1})
	case "upload":
		f.upload(w, r, id)
	case "download":
		data, err := os.ReadFile(f.local(id, r.URL.Query().Get("path")))
		if err != nil {
			refuse(w, 404, "FILE_NOT_FOUND", "file not found")
			return
		}
		_, _ = w.Write(data)
	case "exec":
		f.exec(w, r, &current)
	}
}

func (f *Fake) open() (open bool) {
	f.set(func() { open = f.noKey })
	return open
}

func (f *Fake) create(w http.ResponseWriter, r *http.Request) {
	var in opensandbox.CreateRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil || in.Image.URI == "" || len(in.Entrypoint) == 0 || in.Timeout < 60 {
		refuse(w, 422, "SANDBOX::INVALID_PARAMETER", "Invalid request.")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.egress == "":
		refuse(w, 400, "SANDBOX::INVALID_PARAMETER", "egress.image must be configured when networkPolicy is provided.")
	case in.CredentialProxy.Enabled && f.egress != "dns+nft":
		refuse(w, 400, "SANDBOX::INVALID_PARAMETER", `credentialProxy.enabled requires server [egress].mode = "dns+nft".`)
	default:
		reply(w, 202, view(f.add(in)))
	}
}

func (f *Fake) list(w http.ResponseWriter, r *http.Request) {
	labels, _ := url.ParseQuery(r.URL.Query().Get("metadata"))
	items := []any{}
	f.set(func() {
		for _, s := range f.sandboxes {
			match := true
			for k := range labels {
				match = match && s.Request.Metadata[k] == labels.Get(k)
			}
			if match {
				items = append(items, view(s))
			}
		}
	})
	var page, size int
	_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
	_, _ = fmt.Sscan(r.URL.Query().Get("pageSize"), &size)
	if page < 1 || size < 1 || size > 200 {
		refuse(w, 422, "SANDBOX::INVALID_PARAMETER", "Invalid page.")
		return
	}
	from, to := min((page-1)*size, len(items)), min(page*size, len(items))
	reply(w, 200, map[string]any{"items": items[from:to], "pagination": map[string]any{"page": page, "pageSize": size,
		"totalItems": len(items), "hasNextPage": to < len(items)}})
}

func (f *Fake) upload(w http.ResponseWriter, r *http.Request, id string) {
	form, err := r.MultipartReader()
	if err != nil {
		refuse(w, 400, "INVALID_FILE_METADATA", "no form")
		return
	}
	var path string
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			refuse(w, 400, "INVALID_FILE_CONTENT", "bad form")
			return
		}
		data, _ := io.ReadAll(part)
		switch part.FormName() {
		case "metadata":
			var in struct {
				Path string `json:"path"`
				Mode int    `json:"mode"`
			}
			if json.Unmarshal(data, &in) != nil || !strings.HasPrefix(in.Path, Dir+"/") || in.Mode != 600 {
				refuse(w, 400, "INVALID_FILE_METADATA", "bad metadata")
				return
			}
			path = in.Path
		case "file":
			f.Put(id, path, data)
		}
	}
	w.WriteHeader(200)
}

func (f *Fake) exec(w http.ResponseWriter, r *http.Request, s *Sandbox) {
	var in struct {
		Argv    []string          `json:"argv"`
		Env     map[string]string `json:"envs"`
		Timeout int64             `json:"timeout"`
		Cancel  bool              `json:"cancel_on_disconnect"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Argv) == 0 || in.Timeout < 1000 || !in.Cancel {
		refuse(w, 400, "INVALID_REQUEST_BODY", "bad command")
		return
	}
	event := func(v map[string]any) {
		data, _ := json.Marshal(v)
		_, _ = w.Write(append(data, "\n\n"...))
		w.(http.Flusher).Flush()
	}
	cmd := exec.Command(in.Argv[0], in.Argv[1:]...)
	cmd.Dir = f.root
	// Only what a real sandbox would have: nothing of the test's environment.
	cmd.Env = []string{"PATH=" + filepath.Join(f.root, "bin") + ":" + os.Getenv("PATH"), "HOME=" + filepath.Join(f.root, "home"), "GIT_CONFIG_NOSYSTEM=1"}
	for k, v := range s.Request.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	for k, v := range in.Env {
		cmd.Env = append(cmd.Env, k+"="+f.local(s.ID, v))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	event(map[string]any{"type": "init", "text": "cmd-1"})
	event(map[string]any{"type": "ping", "text": "pong"})
	err := cmd.Run()
	for line := range strings.Lines(stdout.String()) {
		event(map[string]any{"type": "stdout", "text": line})
	}
	if stderr.Len() > 0 {
		event(map[string]any{"type": "stderr", "text": stderr.String()})
	}
	if err != nil {
		f.t.Logf("exec ended with %v: %s", err, stderr.String())
		event(map[string]any{"type": "error", "error": map[string]any{"ename": "CommandExecError", "exit_code": cmd.ProcessState.ExitCode()}})
		return
	}
	event(map[string]any{"type": "execution_complete", "exit_code": 0, "execution_time": 5})
}
