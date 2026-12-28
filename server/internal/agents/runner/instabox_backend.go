package runner

import (
	"context"
	"errors"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/instabox"
)

const (
	template = "agent-browser"
	vcpus    = 4
	memMiB   = 8192
	// instaBoxHome is the home folder of the user that InstaBox runs commands as.
	instaBoxHome = "/data/home/agent"
)

// instaBox runs machines at InstaBox, which keeps the AI keys as Org Secrets.
type instaBox struct {
	client *instabox.Client
	home   string
}

func newInstaBox(c agents.Connection, o Options) (Backend, error) {
	client, err := instabox.New(instabox.Options{BaseURL: o.InstaBoxURL, APIKey: c.Key})
	if err != nil {
		return nil, err
	}
	home := o.home
	if home == "" {
		home = instaBoxHome
	}
	return &instaBox{client, home}, nil
}

func (b *instaBox) Kind() api.AgentSandboxProvider { return api.SandboxInstaBox }
func (b *instaBox) WorkDir() string                { return b.home }

// Ping needs the scope to read machines. Only a deletion can prove the others.
func (b *instaBox) Ping(ctx context.Context) error {
	_, err := b.client.ListMachines(ctx, map[string]string{labelWorkspace: "none"})
	return instaBoxError(err)
}

func instaBoxRequest(in CreateRequest) instabox.CreateMachineRequest {
	noVault := false
	return instabox.CreateMachineRequest{
		TemplateID: template, VCPUs: vcpus, MemMiB: memMiB, Metadata: in.Labels,
		DeleteAfterSeconds: int(in.Lifetime.Seconds()),
		// Only this agent's key, and only as a placeholder.
		Vault: &noVault, Secrets: []string{in.Key.Name},
		NetworkPolicy: instabox.NetworkPolicy{Outbound: "restricted", AllowDomains: in.AllowDomains},
	}
}

func (b *instaBox) Create(ctx context.Context, in CreateRequest) (Sandbox, error) {
	m, err := b.client.CreateMachine(ctx, instaBoxRequest(in))
	if err == nil {
		return instaBoxMachine(m), nil
	}
	err = instaBoxError(err)
	var e *Error
	if errors.As(err, &e) {
		switch {
		case e.Code == "feature_disabled":
			e.Kind, e.Problem = ErrBadConfig, "InstaBox has not turned on Org Secrets for this account. Agents need them to keep the AI key off the machine."
		case !e.Retryable && (e.Status == 400 || e.Code == "bad_request" || e.Code == "not_found"):
			e.Kind, e.Problem = ErrBadConfig, "InstaBox could not create the machine. Check that it has a key named "+in.Key.Name+" and allows 4 CPUs with 8 GB of memory."
		}
	}
	return Sandbox{}, err
}

func instaBoxMachine(m instabox.Machine) Sandbox {
	return Sandbox{ID: m.ID, State: m.State, Labels: m.Metadata} // The states have InstaBox's names.
}

func (b *instaBox) Get(ctx context.Context, id string) (Sandbox, error) {
	m, err := b.client.GetMachine(ctx, id)
	return instaBoxMachine(m), instaBoxError(err)
}

func (b *instaBox) List(ctx context.Context, labels map[string]string) ([]Sandbox, error) {
	list, err := b.client.ListMachines(ctx, labels)
	if err != nil {
		return nil, instaBoxError(err)
	}
	out := make([]Sandbox, len(list))
	for i, m := range list {
		out[i] = instaBoxMachine(m)
	}
	return out, nil
}

func (b *instaBox) Resume(ctx context.Context, id string) error {
	return instaBoxError(b.client.Resume(ctx, id))
}

func (b *instaBox) Delete(ctx context.Context, id string) error {
	return instaBoxError(b.client.Delete(ctx, id))
}

// Exec uses InstaBox's login shell, which is what gives the agent its key
// placeholder and trust in InstaBox's proxy.
func (b *instaBox) Exec(ctx context.Context, id string, in ExecRequest) (ExecResult, error) {
	out, err := b.client.Exec(ctx, id, instabox.ExecRequest{Cmd: in.Script, Envs: in.Env, TimeoutSeconds: int(in.Timeout.Seconds())})
	return ExecResult{Stdout: out.Stdout, ExitCode: out.ExitCode, TimedOut: out.TimedOut, Truncated: out.Truncated}, instaBoxError(err)
}

func (b *instaBox) UploadFile(ctx context.Context, id, path string, data []byte) error {
	return instaBoxError(b.client.UploadFile(ctx, id, path, data))
}

func (b *instaBox) DownloadFile(ctx context.Context, id, path string) ([]byte, error) {
	data, err := b.client.DownloadFile(ctx, id, path)
	return data, instaBoxError(err)
}

// cooldown is the code for a machine that InstaBox paused at the plan's longest
// run. Nothing can wake it for 5 to 135 minutes.
const cooldown = "machine_cooldown"

func instaBoxError(err error) error {
	var raw *instabox.Error
	if !errors.As(err, &raw) {
		return err
	}
	e := &Error{Provider: api.SandboxInstaBox, Code: raw.Code, Status: raw.Status, RequestID: raw.RequestID, OperationID: raw.OperationID,
		Retryable: raw.Retryable, RetryAfter: raw.RetryAfter, Rest: raw.Code == cooldown, Refused: raw.Refused}
	switch raw.Code {
	case "quota_exceeded", "concurrency_limit", "rate_limited", "no_capacity", cooldown:
		e.Kind = ErrCapacity
		return e
	case "not_found":
		e.Kind = ErrNotFound
	case "machine_not_running":
		e.Kind = ErrNotRunning
	case "restore_failed":
		e.Kind = ErrLost
	case "operation_conflict":
		e.Kind = ErrConflict
	}
	if raw.Retryable {
		return e
	}
	switch raw.Status {
	case 401, 403:
		e.Kind, e.Problem = ErrAuth, "InstaBox refused the request. An administrator can check the saved API key and its access."
	case 402:
		e.Kind, e.Problem = ErrRefused, "InstaBox needs attention to its billing before it can run agents."
	}
	return e
}
