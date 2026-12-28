package runner

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"still/internal/agents"
	"still/internal/api"
)

// Backend is a service that runs machines. The worker knows nothing else about
// it, so a new one needs a driver here and an entry in agents.Sandbox.
//
// Every failure that the service itself caused is an *Error.
type Backend interface {
	Kind() api.AgentSandboxProvider
	// WorkDir is where a machine has room for the sessions' folders.
	WorkDir() string
	// Ping checks the address and the key. It starts nothing.
	Ping(ctx context.Context) error
	// Create returns a machine that answers, or that Get says is on its way. An
	// *Error with Refused proves that there is no machine.
	Create(ctx context.Context, in CreateRequest) (Sandbox, error)
	Get(ctx context.Context, id string) (Sandbox, error)
	// List returns the machines that have all of these labels.
	List(ctx context.Context, labels map[string]string) ([]Sandbox, error)
	// Resume wakes a machine that the service paused.
	Resume(ctx context.Context, id string) error
	// Delete succeeds if the machine does not exist.
	Delete(ctx context.Context, id string) error
	// Exec runs a script with bash. A bad exit code is no error.
	Exec(ctx context.Context, id string, in ExecRequest) (ExecResult, error)
	// UploadFile creates the folders above the file, too.
	UploadFile(ctx context.Context, id, path string, data []byte) error
	DownloadFile(ctx context.Context, id, path string) ([]byte, error)
}

// drivers has one entry for each service that agents.SandboxFor knows.
var drivers = map[api.AgentSandboxProvider]func(agents.Connection, Options) (Backend, error){
	api.SandboxInstaBox:    newInstaBox,
	api.SandboxOpenSandbox: newOpenSandbox,
}

func open(c agents.Connection, o Options) (Backend, error) {
	driver := drivers[c.Provider]
	if driver == nil {
		return nil, failure("This version of Still does not know the connected sandbox. An administrator can choose another one in the agent settings.")
	}
	return driver(c, o)
}

// The states of a machine. The first four and any state that is not listed here
// may still become running.
const (
	stateCreating   = "creating"
	stateStarting   = "starting"
	stateResuming   = "resuming"
	stateSuspending = "suspending"
	stateRunning    = "running"
	stateSuspended  = "suspended"
	stateStopping   = "stopping"
	stateStopped    = "stopped"
	stateError      = "error"
	stateDeleting   = "deleting"
)

// Sandbox is one machine.
type Sandbox struct {
	ID, State string
	Labels    map[string]string
}

type CreateRequest struct {
	Labels map[string]string
	// Lifetime is after how long the machine deletes itself.
	Lifetime time.Duration
	// AllowDomains are the only sites that the machine may reach.
	AllowDomains []string
	Key          ModelKey
	// MCP holds an optional session-scoped Still MCP credential for sandboxes
	// whose Credential Vault injects Authorization headers on egress.
	MCP *MCPKey
}

// MCPKey binds a short-lived Still MCP bearer token to Still's host in a
// Credential Vault so the sandbox only holds a placeholder value.
type MCPKey struct {
	Token string
	Host  string
}

// ModelKey is how a machine uses the AI key without having it: the service adds
// the key on the way to Host.
type ModelKey struct {
	// Name is the variable with the placeholder. For InstaBox it is also the name
	// of the key saved there.
	Name string
	// Value is only set for a service that gets the key from Still.
	Value string
	Host  string
	// APIKey sends it as x-api-key, Bearer as Authorization.
	APIKey, Bearer bool
}

type ExecRequest struct {
	Script  string
	Env     map[string]string
	Timeout time.Duration
}

type ExecResult struct {
	Stdout              string
	ExitCode            int
	TimedOut, Truncated bool
}

// What an *Error can mean to the worker.
var (
	ErrNotFound = errors.New("the machine or file does not exist")
	// ErrNotRunning means that a machine did not answer. Only a look at it tells why.
	ErrNotRunning = errors.New("the machine is not running")
	// ErrLost means that the machine and the work on it cannot come back.
	ErrLost = errors.New("the machine is gone")
	// ErrCapacity means that there is no room for now. Waiting solves it.
	ErrCapacity = errors.New("there is no room for the machine")
	// ErrConflict means that something else is changing the machine.
	ErrConflict = errors.New("the machine is changing")
	// The rest needs a person.
	ErrRefused   = errors.New("the request was refused")
	ErrAuth      = errors.New("the key was refused")
	ErrBadConfig = errors.New("the server is not set up for agents")
)

// Error is a failure of a sandbox service. Its texts are Still's own: what the
// service said never gets into it.
type Error struct {
	Provider api.AgentSandboxProvider
	// Kind is one of the errors above, or nil.
	Kind error
	// Problem is for people. It ends the session, so it is only set if trying
	// again cannot help.
	Problem string

	Code                   string
	Status                 int
	RequestID, OperationID string
	// Retryable means that the service expects another try to work.
	Retryable  bool
	RetryAfter time.Duration
	// Rest means that the service said exactly when to come back.
	Rest bool
	// Refused is set by Create when no machine exists. Without it, one may exist
	// or still turn up.
	Refused bool
}

func (e *Error) Error() string { return label(e.Provider) + ": " + e.Code }
func (e *Error) Unwrap() error { return e.Kind }

func label(provider api.AgentSandboxProvider) string {
	sandbox, _ := agents.SandboxFor(provider)
	return sandbox.Label
}

// Ping tests a connection for an administrator. It returns what is wrong, or
// nothing.
func (o Options) Ping(ctx context.Context, c agents.Connection) string {
	box, err := open(c, o)
	if err == nil {
		err = box.Ping(ctx)
	}
	var e *Error
	var known failure
	switch {
	case err == nil:
		return ""
	case errors.As(err, &known):
		return string(known)
	case errors.As(err, &e) && e.Problem != "":
		return e.Problem
	case errors.As(err, &e) && e.Status == 0, errors.Is(err, context.DeadlineExceeded):
		text := label(c.Provider) + " did not answer."
		if c.Config.ServerUrl != "" {
			text += " Check the address and that this server can reach it."
		}
		return text
	case errors.As(err, &e) && e.Status == http.StatusNotFound:
		return "Another service answered at this address. Check the " + label(c.Provider) + " server address."
	case errors.As(err, &e):
		return label(c.Provider) + " answered with an error (" + why(e) + "). Try again later."
	}
	return "The connection could not be tested."
}

// shortCode gives a service's error code the form that the log and the audit
// entries allow.
func shortCode(code string) string {
	if i := strings.LastIndex(code, "::"); i >= 0 {
		code = code[i+2:]
	}
	return strings.ToLower(code)
}
