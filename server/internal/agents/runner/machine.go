package runner

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"still/internal/agents"
	"still/internal/api"
)

var (
	//go:embed scripts/setup.sh
	setupScript string
	//go:embed scripts/launch.sh
	launchScript string
	//go:embed scripts/relaunch.sh
	relaunchScript string
	//go:embed scripts/run.sh
	runScript []byte
	//go:embed scripts/peek.sh
	peekScript string
	//go:embed scripts/collect.sh
	collectScript string
	//go:embed scripts/stderr.sh
	stderrScript string
	//go:embed scripts/kill.sh
	killScript string
	//go:embed scripts/wrapup.sh
	wrapupScript []byte
	//go:embed scripts/wrapup_launch.sh
	wrapupLaunchScript string
	//go:embed scripts/wrapup_peek.sh
	wrapupPeekScript string
	//go:embed scripts/wrapup_kill.sh
	wrapupKillScript string
	//go:embed scripts/domains.txt
	domainList string
)

const (
	// A machine deletes itself after at most a day, so a run must end before.
	maxLifetime = 24 * time.Hour
	maxRun      = 23 * time.Hour
)

// The machine reaches the AI provider and package sites, nothing else.
// scripts/domains.txt says which and why.
var packageDomains = func() []string {
	var out []string
	for line := range strings.Lines(domainList) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}()

func runLimit(j *agents.Job) time.Duration {
	return min(time.Duration(j.Settings.MaxMinutes)*time.Minute, maxRun)
}

// placeholderName is the variable for the key in a sandbox that gets the key
// from Still. InstaBox uses the name that the key has there.
const placeholderName = "STILL_AI_KEY"

func keyName(j *agents.Job) string {
	if sandbox, _ := agents.SandboxFor(j.Sandbox); sandbox.OrgSecrets {
		return j.Settings.KeyName
	}
	return placeholderName
}

// ResolveMCPOrigin determines the Still origin sandboxes use to reach /mcp.
// An explicit AGENT_MCP_ORIGIN is validated and used as-is; otherwise an
// https:// APP_ORIGIN on a non-loopback host is used automatically.
func ResolveMCPOrigin(explicit, appOrigin string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		u, err := url.Parse(explicit)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("AGENT_MCP_ORIGIN must be an http:// or https:// origin")
		}
		if u.Path != "" && u.Path != "/" {
			return "", errors.New("AGENT_MCP_ORIGIN must not contain a path")
		}
		return strings.TrimRight(explicit, "/"), nil
	}
	appOrigin = strings.TrimSpace(appOrigin)
	if appOrigin == "" {
		return "", nil
	}
	u, err := url.Parse(appOrigin)
	if err != nil || u.Scheme != "https" || u.Host == "" || isLoopbackHost(u.Hostname()) {
		return "", nil
	}
	return strings.TrimRight(appOrigin, "/"), nil
}

func mcpURL(origin string) string {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return ""
	}
	return origin + "/mcp"
}

func mcpHost(origin string) string {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// mcpUsesVault reports whether the sandbox's Credential Vault can inject the
// Still MCP bearer header on egress without placing the raw token inside the
// container.
func mcpUsesVault(sandbox api.AgentSandboxProvider, origin, aiHost string) bool {
	if sandbox != api.SandboxOpenSandbox {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host != "" && !isLoopbackHost(host) && !strings.EqualFold(host, strings.TrimSpace(aiHost))
}

func machineRequest(j *agents.Job, secret string) CreateRequest {
	return machineRequestWithMCP(j, secret, "", "")
}

func machineRequestWithMCP(j *agents.Job, secret, mcpOrigin, mcpToken string) CreateRequest {
	e := j.Settings.Endpoint
	anthropic := e.Protocol == api.AgentProtocolAnthropic
	allow := append([]string{e.Host()}, packageDomains...)
	if host := mcpHost(mcpOrigin); host != "" && !isLoopbackHost(host) && !slices.Contains(allow, host) {
		allow = append(allow, host)
	}
	req := CreateRequest{
		Labels:       map[string]string{labelSession: j.SessionID, labelAttempt: strconv.Itoa(j.Attempt), labelWorkspace: j.WorkspaceID},
		Lifetime:     min(max(2*runLimit(j), time.Hour), maxLifetime),
		AllowDomains: allow,
		Key:          ModelKey{Name: keyName(j), Value: secret, Host: e.Host(), APIKey: anthropic, Bearer: !anthropic || e.BearerAuth},
	}
	if mcpToken != "" && mcpUsesVault(j.Sandbox, mcpOrigin, e.Host()) {
		req.MCP = &MCPKey{Token: mcpToken, Host: mcpHost(mcpOrigin)}
	}
	return req
}

// modelKey reads the AI key for a sandbox that gets it from Still.
func (w *Worker) modelKey(ctx context.Context, j *agents.Job) (string, error) {
	sandbox, _ := agents.SandboxFor(j.Sandbox)
	if sandbox.OrgSecrets {
		return "", nil
	}
	key, err := w.agents.ModelKey(ctx, j)
	provider := j.Settings.Endpoint.Name
	switch {
	case errors.Is(err, agents.ErrNoModelKey):
		return "", failure("The AI provider " + provider + " has no saved API key, which " + sandbox.Label + " needs. An administrator can add it in the agent settings.")
	case errors.Is(err, agents.ErrProviderMoved):
		return "", failure("The AI provider " + provider + " has another address now. Delegate the issue again to use it.")
	case errors.Is(err, agents.ErrKeyUnavailable):
		return "", failure("Still cannot read the saved API key of " + provider + ". An administrator can save it again in the agent settings.")
	}
	return key, err
}

// machineFor returns the machine of this attempt. A worker that stopped after
// the service accepted the request but before the ID was saved left one behind,
// so look before creating another. The time is that of an earlier request that
// this machine does not settle. A machine that was already there may not be the
// one the open request is about, so only the sweep can settle that.
func (w *Worker) machineFor(ctx context.Context, box Backend, j *agents.Job) (string, *time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	secret, err := w.modelKey(ctx, j)
	if err != nil {
		return "", nil, err
	}
	existing, err := box.List(ctx, map[string]string{labelSession: j.SessionID, labelAttempt: strconv.Itoa(j.Attempt)})
	if err != nil {
		return "", nil, capacity(err)
	}
	var broken []string
	for _, m := range existing {
		switch {
		case m.State == stateStopping, m.State == stateDeleting:
		case m.State == stateError, m.State == stateStopped,
			// Its key comes in a second step, which may be missing. Nothing has run on
			// it yet, so another one is as good.
			secret != "":
			broken = append(broken, m.ID)
		default:
			return m.ID, j.CreateRequested, nil
		}
	}
	// A machine that failed to start still takes a place.
	for _, id := range broken {
		if err := box.Delete(ctx, id); err != nil {
			return "", nil, boxError(err)
		}
	}
	var mcpToken string
	if w.o.MCPOrigin != "" && mcpUsesVault(j.Sandbox, w.o.MCPOrigin, j.Settings.Endpoint.Host()) {
		mcpToken, err = w.agents.MintSessionToken(ctx, j.SessionID, w.sessionTokenTTL(j))
		if err != nil {
			return "", nil, err
		}
	}
	m, earlier, err := w.create(ctx, box, j, secret, mcpToken)
	if err != nil {
		return "", nil, capacity(err)
	}
	return m.ID, earlier, nil
}

// create asks for a machine and keeps on record that one may exist, until its ID
// is saved or the answer proves that there is none. The time is that of an
// earlier request that is still open.
func (w *Worker) create(ctx context.Context, box Backend, j *agents.Job, secret, mcpToken string) (Sandbox, *time.Time, error) {
	earlier, err := w.agents.CreateRequested(ctx, j)
	if err != nil {
		return Sandbox{}, nil, err
	}
	m, err := box.Create(ctx, machineRequestWithMCP(j, secret, w.o.MCPOrigin, mcpToken))
	var e *Error
	if errors.As(err, &e) && e.Refused {
		end, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		// If this fails, the sweep settles it.
		if err := w.agents.CreateRefused(end, j, earlier); err != nil {
			w.log(j, "the refused machine could not be recorded: %s", describe(err))
		}
	}
	return m, earlier, err
}

// fullError means that the service cannot start or wake a machine for now: the
// plan allows no more machines or starts, no host has space, or the machine ran
// for as long as the plan allows and has to rest. Waiting solves it.
type fullError struct{ box *Error }

func (e fullError) Error() string { return e.box.Error() }
func (e fullError) Unwrap() error { return e.box }

// capacity is for the calls that start or wake a machine.
func capacity(err error) error {
	var e *Error
	if errors.As(err, &e) && e.Problem == "" && errors.Is(e, ErrCapacity) {
		return fullError{e}
	}
	return boxError(err)
}

// boxError tells errors that need a person from those that may pass.
func boxError(err error) error {
	var e *Error
	if errors.As(err, &e) && e.Problem != "" {
		return failure(e.Problem)
	}
	return err
}

// awake waits until the machine answers. A service may pause an idle one, which
// happens when Still was away for a while.
func awake(ctx context.Context, box Backend, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		m, err := box.Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return ErrLost
		}
		if err != nil {
			return boxError(err)
		}
		switch m.State {
		case stateRunning:
			return nil
		case stateSuspended:
			err := box.Resume(ctx, id)
			if err == nil {
				continue
			}
			if !errors.Is(err, ErrConflict) {
				if full := (fullError{}); errors.As(capacity(err), &full) {
					return full
				}
				return machineError(ctx, box, id, err)
			}
		case stateCreating, stateStarting, stateResuming, stateSuspending:
		default:
			// Stopped, failed or being deleted. The agent's process is gone.
			return ErrLost
		}
		if err := sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}

// machineError explains a failed call: a machine that no longer exists or no
// longer runs is lost, everything else may pass.
func machineError(ctx context.Context, box Backend, id string, err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	switch {
	case errors.Is(e, ErrLost):
		return ErrLost
	case e.Rest:
		return fullError{e}
	case errors.Is(e, ErrNotFound), errors.Is(e, ErrNotRunning):
		m, getErr := box.Get(ctx, id)
		if errors.Is(getErr, ErrNotFound) {
			return ErrLost
		}
		if getErr == nil {
			switch m.State {
			case stateStopping, stateStopped, stateError, stateDeleting:
				return ErrLost
			}
		}
	}
	return boxError(err)
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// machine is one session's folder on its machine.
type machine struct {
	box Backend
	id  string
	dir string
}

var errCommand = errors.New("a command on the machine failed")

// commandError is an errCommand that says which script failed and how.
type commandError struct {
	name    string
	code    int
	timeout bool
}

func (e commandError) Error() string {
	if e.timeout {
		return e.name + " took too long on the machine"
	}
	return fmt.Sprintf("%s failed on the machine with exit code %d", e.name, e.code)
}

func (e commandError) Is(target error) bool { return target == errCommand }

// run executes one of the scripts.
func (m machine) run(ctx context.Context, name, script string, limit time.Duration, env map[string]string) (string, error) {
	envs := map[string]string{"STILL_DIR": m.dir}
	for k, v := range env {
		envs[k] = v
	}
	// The service may first wake the machine, for which InstaBox allows 45 seconds.
	ctx, cancel := context.WithTimeout(ctx, limit+time.Minute)
	defer cancel()
	out, err := m.box.Exec(ctx, m.id, ExecRequest{Script: script, Env: envs, Timeout: limit})
	if err != nil {
		return "", machineError(ctx, m.box, m.id, err)
	}
	if out.ExitCode != 0 || out.TimedOut || out.Truncated {
		return "", commandError{name, out.ExitCode, out.TimedOut}
	}
	return out.Stdout, nil
}

func (m machine) upload(ctx context.Context, name string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := m.box.UploadFile(ctx, m.id, m.dir+"/"+name, data); err != nil {
		return machineError(ctx, m.box, m.id, err)
	}
	return nil
}
