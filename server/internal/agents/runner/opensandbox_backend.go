package runner

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/opensandbox"
)

// openSandbox runs machines on a self-hosted OpenSandbox server. There is only a
// strict mode: a machine reaches nothing but the allowed sites, and the AI key
// is in the server's Credential Vault, where the machine cannot read it. A
// server that cannot do both gets no work.
type openSandbox struct {
	client *opensandbox.Client
	config api.AgentConnectionConfig
	// poll is the time between two looks at a machine that starts, and ready is
	// how long it may take.
	poll, ready time.Duration
}

const (
	openSandboxDir = "/tmp/still"
	// keyPlaceholder is what the machine has instead of the AI key.
	keyPlaceholder = "still-opensandbox-placeholder"
	// mcpPlaceholder is what the machine has instead of the Still MCP token when
	// Credential Vault injects Authorization on egress.
	mcpPlaceholder = "still-mcp-placeholder"

	strictProblem = `The OpenSandbox server cannot protect the AI key and limit the network. Set image and mode = "dns+nft" under [egress] in its configuration, restart it, and try again.`
	imageProblem  = "Check the container image in the agent settings. It needs bash, git, tar and coreutils."
)

func newOpenSandbox(c agents.Connection, o Options) (Backend, error) {
	client, err := opensandbox.New(opensandbox.Options{BaseURL: c.Config.ServerUrl, APIKey: c.Key})
	if err != nil {
		return nil, failure("The address of the OpenSandbox server is not valid. An administrator can change it in the agent settings.")
	}
	b := &openSandbox{client: client, config: c.Config, poll: 500 * time.Millisecond, ready: 2 * time.Minute}
	if o.ready != 0 {
		b.poll, b.ready = o.ready/50, o.ready
	}
	return b, nil
}

func (b *openSandbox) Kind() api.AgentSandboxProvider { return api.SandboxOpenSandbox }
func (b *openSandbox) WorkDir() string                { return openSandboxDir }

func (b *openSandbox) Ping(ctx context.Context) error {
	return openSandboxError(b.client.Ping(ctx))
}

func (b *openSandbox) request(in CreateRequest) opensandbox.CreateRequest {
	rules := make([]opensandbox.Rule, len(in.AllowDomains))
	for i, domain := range in.AllowDomains {
		rules[i] = opensandbox.Rule{Action: "allow", Target: domain}
	}
	env := map[string]string{in.Key.Name: keyPlaceholder, "IS_SANDBOX": "1"}
	if in.MCP != nil {
		env["STILL_MCP_TOKEN"] = mcpPlaceholder
	}
	return opensandbox.CreateRequest{
		Image: opensandbox.Image{URI: b.config.Image},
		// Commands come later, so the machine only has to stay.
		Entrypoint: []string{"tail", "-f", "/dev/null"},
		Timeout:    int(in.Lifetime.Seconds()),
		ResourceLimits: map[string]string{
			"cpu": strconv.Itoa(b.config.Vcpus), "memory": strconv.Itoa(b.config.MemoryMiB) + "Mi"},
		// Claude Code runs as root without questions only where it is told that it
		// is in a sandbox.
		Env:             env,
		Metadata:        in.Labels,
		NetworkPolicy:   opensandbox.NetworkPolicy{DefaultAction: "deny", Egress: rules},
		CredentialProxy: opensandbox.CredentialProxy{Enabled: true},
	}
}

// vault puts the key into requests to the AI provider, and only there. It
// replaces whatever the tool sent, which is the placeholder.
func vault(k ModelKey) opensandbox.Vault {
	return vaultFor(k, nil)
}

// vaultFor builds the Credential Vault with the AI provider binding and, when
// configured over HTTPS on a distinct host, a second binding for Still's MCP.
func vaultFor(k ModelKey, mcp *MCPKey) opensandbox.Vault {
	var out opensandbox.Vault
	auth := opensandbox.Auth{Type: "customHeaders"}
	add := func(name, header, value string) {
		out.Credentials = append(out.Credentials, opensandbox.Credential{Name: name, Source: opensandbox.CredentialSource{Type: "inline", Value: value}})
		auth.Headers = append(auth.Headers, opensandbox.Header{Name: header, Credential: name})
	}
	if k.APIKey {
		add("ai-key", "x-api-key", k.Value)
	}
	if k.Bearer {
		add("ai-bearer", "Authorization", "Bearer "+k.Value)
	}
	out.Bindings = []opensandbox.Binding{{Name: "ai-provider", Match: opensandbox.Match{Schemes: []string{"https"}, Hosts: []string{k.Host}}, Auth: auth}}
	if mcp != nil && mcp.Token != "" && mcp.Host != "" {
		out.Credentials = append(out.Credentials, opensandbox.Credential{
			Name:   "still-mcp-bearer",
			Source: opensandbox.CredentialSource{Type: "inline", Value: "Bearer " + mcp.Token},
		})
		out.Bindings = append(out.Bindings, opensandbox.Binding{
			Name:  "still-mcp",
			Match: opensandbox.Match{Schemes: []string{"https"}, Hosts: []string{mcp.Host}},
			Auth:  opensandbox.Auth{Type: "customHeaders", Headers: []opensandbox.Header{{Name: "Authorization", Credential: "still-mcp-bearer"}}},
		})
	}
	return out
}

// Create returns a machine that takes commands, has its key in the vault and is
// cut off from every other site. If one of these fails, the machine goes away.
func (b *openSandbox) Create(ctx context.Context, in CreateRequest) (Sandbox, error) {
	if in.Key.Value == "" || in.Key.Host == "" || !in.Key.APIKey && !in.Key.Bearer {
		return Sandbox{}, &Error{Provider: api.SandboxOpenSandbox, Kind: ErrBadConfig, Code: "no_key", Refused: true,
			Problem: "The AI provider has no saved API key, which OpenSandbox needs."}
	}
	box, err := b.client.Create(ctx, b.request(in))
	if err != nil {
		return Sandbox{}, b.createError(err)
	}
	if err = b.prepare(ctx, box.ID, in.Key, in.MCP); err == nil {
		return Sandbox{ID: box.ID, State: stateRunning, Labels: in.Labels}, nil
	}
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer stop()
	var e *Error
	if deleted := b.client.Delete(end, box.ID); deleted == nil && errors.As(err, &e) {
		e.Refused = true
	}
	return Sandbox{}, err
}

func (b *openSandbox) prepare(ctx context.Context, id string, key ModelKey, mcp *MCPKey) error {
	// The machine and its network guard start one after the other.
	if err := b.until(ctx, id, func() error { return b.client.Ready(ctx, id) }); err != nil {
		return err
	}
	var policy opensandbox.Policy
	err := b.until(ctx, id, func() (err error) { policy, err = b.client.NetworkPolicy(ctx, id); return err })
	if err != nil {
		return err
	}
	if policy.EnforcementMode != "dns+nft" || policy.Policy.DefaultAction != "deny" {
		return notStrict("policy_not_enforced")
	}
	err = b.until(ctx, id, func() error {
		err := b.client.CreateVault(ctx, id, vaultFor(key, mcp))
		var e *opensandbox.Error
		if errors.As(err, &e) && e.Status == http.StatusConflict {
			return nil // An answer got lost: this very request made it before.
		}
		return err
	})
	if err != nil {
		return err
	}
	out, err := b.client.Exec(ctx, id, opensandbox.ExecRequest{Argv: []string{"bash", "-c", "command -v git tar timeout setsid base64"}, Timeout: 20 * time.Second})
	if err != nil {
		return dataError(err)
	}
	if out.ExitCode != 0 {
		return &Error{Provider: api.SandboxOpenSandbox, Kind: ErrBadConfig, Code: "image_incomplete", Problem: "The machine lacks a program that agents need. " + imageProblem}
	}
	return nil
}

func notStrict(code string) *Error {
	return &Error{Provider: api.SandboxOpenSandbox, Kind: ErrBadConfig, Code: code, Problem: strictProblem}
}

// until repeats a call while the machine starts. An answer that says no ends it.
func (b *openSandbox) until(ctx context.Context, id string, call func() error) error {
	deadline := time.Now().Add(b.ready)
	for {
		err := call()
		if err == nil {
			return nil
		}
		var e *opensandbox.Error
		if !errors.As(err, &e) {
			return err
		}
		if e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout && e.Status != http.StatusTooManyRequests {
			if known := openSandboxError(err).(*Error); known.Problem != "" || known.Kind == ErrNotFound {
				return known
			}
			return notStrict("strict_mode_refused")
		}
		if e.Status == http.StatusNotImplemented {
			return notStrict("strict_mode_unknown")
		}
		box, getErr := b.client.Get(ctx, id)
		if getErr == nil {
			switch state := openSandboxStates[box.Status.State]; state {
			case stateStopping, stateStopped, stateError:
				return &Error{Provider: api.SandboxOpenSandbox, Kind: ErrBadConfig, Code: "machine_stopped", Problem: "The machine stopped right after its start. " + imageProblem}
			}
		}
		if time.Now().After(deadline) {
			return &Error{Provider: api.SandboxOpenSandbox, Kind: ErrNotRunning, Code: "machine_not_ready", Status: e.Status, Retryable: true}
		}
		if err := sleep(ctx, b.poll); err != nil {
			return err
		}
	}
}

// openSandboxStates translates the states. One that is not here is on its way.
var openSandboxStates = map[string]string{
	"Pending": stateCreating, "Running": stateRunning, "Pausing": stateSuspending, "Paused": stateSuspended, "Resuming": stateResuming,
	"Stopping": stateDeleting, "Terminated": stateStopped, "Failed": stateError,
}

func openSandboxMachine(in opensandbox.Sandbox) Sandbox {
	out := Sandbox{ID: in.ID, State: openSandboxStates[in.Status.State], Labels: in.Metadata}
	if out.State == "" {
		out.State = stateStarting
	}
	return out
}

func (b *openSandbox) Get(ctx context.Context, id string) (Sandbox, error) {
	box, err := b.client.Get(ctx, id)
	return openSandboxMachine(box), openSandboxError(err)
}

func (b *openSandbox) List(ctx context.Context, labels map[string]string) ([]Sandbox, error) {
	list, err := b.client.List(ctx, labels)
	if err != nil {
		return nil, openSandboxError(err)
	}
	out := make([]Sandbox, len(list))
	for i, box := range list {
		out[i] = openSandboxMachine(box)
	}
	return out, nil
}

func (b *openSandbox) Resume(ctx context.Context, id string) error {
	return openSandboxError(b.client.Resume(ctx, id))
}

func (b *openSandbox) Delete(ctx context.Context, id string) error {
	return openSandboxError(b.client.Delete(ctx, id))
}

// Exec uses no login shell: that would replace the PATH of the image.
func (b *openSandbox) Exec(ctx context.Context, id string, in ExecRequest) (ExecResult, error) {
	out, err := b.client.Exec(ctx, id, opensandbox.ExecRequest{Argv: []string{"bash", "-c", in.Script}, Env: in.Env, Timeout: in.Timeout})
	return ExecResult(out), dataError(err)
}

func (b *openSandbox) UploadFile(ctx context.Context, id, path string, data []byte) error {
	return dataError(b.client.Upload(ctx, id, path, data))
}

func (b *openSandbox) DownloadFile(ctx context.Context, id, path string) ([]byte, error) {
	data, err := b.client.Download(ctx, id, path)
	return data, dataError(err)
}

func openSandboxError(err error) error {
	var raw *opensandbox.Error
	if !errors.As(err, &raw) {
		return err
	}
	e := &Error{Provider: api.SandboxOpenSandbox, Code: shortCode(raw.Code), Status: raw.Status, RetryAfter: raw.RetryAfter,
		Retryable: raw.Status == 0 || raw.Status >= 500 || raw.Status == http.StatusTooManyRequests}
	switch {
	case strings.HasSuffix(raw.Code, "QUOTA_EXCEEDED"), strings.HasSuffix(raw.Code, "POOL_CAPACITY_EXHAUSTED"), raw.Status == http.StatusTooManyRequests:
		e.Kind = ErrCapacity
	case opensandbox.IsGone(raw):
		e.Kind = ErrNotFound
	case raw.Code == "MISSING_API_KEY":
		e.Kind, e.Problem = ErrAuth, "The OpenSandbox server needs an API key. An administrator can save it in the agent settings."
	case raw.Status == http.StatusUnauthorized, raw.Status == http.StatusForbidden:
		e.Kind, e.Problem = ErrAuth, "OpenSandbox refused the API key. An administrator can save the right one in the agent settings."
	case raw.Status >= 300 && raw.Status < 400:
		e.Kind, e.Problem = ErrBadConfig, "The address of the OpenSandbox server leads to another one. An administrator can enter the final address in the agent settings."
	case raw.Status == http.StatusConflict:
		e.Kind = ErrConflict
	}
	return e
}

// dataError is for calls that go through the server into the machine. If they
// fail, only a look at the machine tells whether it is still there.
func dataError(err error) error {
	err = openSandboxError(err)
	var e *Error
	if errors.As(err, &e) && e.Kind == nil && e.Status != 0 {
		e.Kind = ErrNotRunning
	}
	return err
}

// createError explains a refused create request. The server's own words tell
// which setting is wrong, but only Still's go any further.
func (b *openSandbox) createError(err error) error {
	var raw *opensandbox.Error
	if !errors.As(err, &raw) {
		return err
	}
	e := openSandboxError(raw).(*Error)
	pull := strings.HasSuffix(raw.Code, "IMAGE_PULL_FAILED")
	// These answers come before anything is started.
	e.Refused = pull || raw.Status >= 300 && raw.Status < 500 && raw.Status != http.StatusRequestTimeout
	if e.Problem != "" || e.Kind == ErrCapacity {
		return e
	}
	has := func(parts ...string) bool {
		for _, part := range parts {
			if strings.Contains(raw.Message, part) {
				return true
			}
		}
		return false
	}
	switch {
	case pull:
		e.Kind, e.Problem = ErrBadConfig, "OpenSandbox could not get the container image "+b.config.Image+". Check its name, and that the server can download it."
	case raw.Status < 400 || raw.Status >= 500:
	case has("credentialProxy", "networkPolicy", "egress"):
		return &Error{Provider: e.Provider, Kind: ErrBadConfig, Code: "strict_mode_missing", Status: e.Status, Refused: true, Problem: strictProblem}
	case has("exceeds configured maximum"):
		e.Kind, e.Problem = ErrBadConfig, "The OpenSandbox server does not let a machine run long enough for this agent. Raise max_sandbox_timeout_seconds there, or lower the agent's time limit."
	default:
		e.Kind, e.Problem = ErrBadConfig, "OpenSandbox could not create the machine. Check the server address, container image, CPUs and memory in the agent settings."
	}
	return e
}
