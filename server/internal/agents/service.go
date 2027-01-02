// Package agents serves AI agent profiles, delegation and agent sessions.
//
// An agent is a workspace account without email, password or sign-in. People
// hand it an issue, which opens one session. Session progress always arrives
// through Report, so a runner never writes tables directly.
package agents

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
)

const (
	workspaceAdmin = "workspace.admin"
	projectRead    = "project.read"
	issueWrite     = "issue.write"
)

// Runner names what carries out sessions. Without one, Still keeps profiles
// but refuses to queue work that nothing would ever pick up.
type Runner string

const (
	// RunnerAuto runs each session on a machine of the sandbox service that the
	// workspace connected. The worker is in the runner package.
	RunnerAuto Runner = "auto"
	// RunnerFake answers deterministically and never leaves this process. It is
	// for tests and trials: it must be chosen explicitly.
	RunnerFake Runner = "fake"
	// RunnerOff turns agents off for the whole server.
	RunnerOff Runner = "off"
)

type Options struct {
	Runner Runner
	// Ping asks a sandbox service whether it accepts a connection. It returns a
	// problem for people to read, or nothing. The runner package has it.
	Ping func(context.Context, Connection) string
	// Merger lets server-owned actions such as Retry merge call GitHub directly.
	Merger PullMerger
}

// PullMerger merges the open pull requests of a session. The GitHub service
// implements it without agents importing github (which imports issues).
type PullMerger interface {
	MergePullURLs(ctx context.Context, workspaceID, projectID, issueKey, title string, fullNames, pullURLs, expectedSHAs []string) error
}

// OptionsFromEnv reads STILL_AGENT_RUNNER. Agents need no setting on the server:
// an administrator connects a sandbox service in the app.
func OptionsFromEnv() (Options, error) {
	switch strings.TrimSpace(os.Getenv("STILL_AGENT_RUNNER")) {
	case "", "auto", "instabox": // The last one is from before there were other services.
		return Options{Runner: RunnerAuto}, nil
	case "fake":
		return Options{Runner: RunnerFake}, nil
	case "off", "none":
		return Options{Runner: RunnerOff}, nil
	}
	return Options{}, fmt.Errorf("STILL_AGENT_RUNNER must be empty, %q, %q or %q", RunnerAuto, RunnerOff, RunnerFake)
}

type Service struct {
	pool    *pgxpool.Pool
	options Options
	merger  PullMerger
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	return &Service{pool: pool, options: o, merger: o.Merger}
}

// SetMerger connects the workspace GitHub merger when the server creates the
// two services separately.
func (s *Service) SetMerger(m PullMerger) { s.merger = m }

func (s *Service) available() bool {
	return s.options.Runner == RunnerAuto || s.options.Runner == RunnerFake
}

func unavailable() error {
	return change.Conflict("agents_unavailable", "Agents cannot run on this server yet.")
}

// Register mounts the agent routes. All of them need a browser session: a
// model must not configure agents or start paid work through a tool.
func Register(mux *http.ServeMux, s *Service) {
	read := func(path string, get func(context.Context, *change.Tx, *http.Request) (any, error)) {
		mux.HandleFunc("GET /api/v1"+path, auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
			change.Read(w, r, s.pool, func(ctx context.Context, tx *change.Tx) (any, error) { return get(ctx, tx, r) })
		}))
	}
	read("/admin/agents", s.directory)
	adminWrite(mux, s, "POST /api/v1/admin/agents", http.StatusCreated, s.create)
	adminWrite(mux, s, "PUT /api/v1/admin/agents/{id}", http.StatusOK, s.update)
	adminWrite(mux, s, "DELETE /api/v1/admin/agents/{id}", http.StatusOK, s.remove)
	adminWrite(mux, s, "PUT /api/v1/admin/agents/{id}/paused", http.StatusOK, s.pause)
	mux.HandleFunc("POST /api/v1/admin/agents/{id}/test", auth.RequireBrowser(s.pool, s.test))
	adminWrite(mux, s, "POST /api/v1/admin/agent-providers", http.StatusCreated, s.createProvider)
	adminWrite(mux, s, "PUT /api/v1/admin/agent-providers/{id}", http.StatusOK, s.updateProvider)
	adminWrite(mux, s, "DELETE /api/v1/admin/agent-providers/{id}", http.StatusOK, s.deleteProvider)
	read("/admin/agent-connection", s.connection)
	adminWrite(mux, s, "PUT /api/v1/admin/agent-connection", http.StatusOK, s.saveConnection)
	adminWrite(mux, s, "DELETE /api/v1/admin/agent-connection", http.StatusOK, s.deleteConnection)
	mux.HandleFunc("POST /api/v1/admin/agent-connection/test", auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.TestAgentConnectionInput
		if httpx.Decode(w, r, &in) {
			s.testConnection(w, r, in)
		}
	}))

	read("/admin/agent-sessions", s.adminSessions)
	mux.HandleFunc("PUT /api/v1/admin/agents-paused", auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.SetAdminAgentsPausedInput
		change.Write(w, r, s.pool, change.Mutation{
			Input: &in, Permission: workspaceAdmin, Status: http.StatusOK, ExclusiveWorkspace: true, ActorScoped: true,
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) { return s.setWorkspacePaused(ctx, tx, in) },
		})
	}))

	registerProject(mux, s)
	read("/issues/{id}/delegation", s.issueDelegation)
	mux.HandleFunc("POST /api/v1/issues/{id}/delegation", auth.RequireBrowser(s.pool, s.delegateHandler))
	issueRoute(mux, s, "PUT /api/v1/issues/{id}/agent-hold", http.StatusOK, resolveIssue, s.setIssueHold)
	read("/agent-sessions/{id}", s.session)
	issueRoute(mux, s, "POST /api/v1/agent-sessions/{id}/reply", http.StatusOK, resolveSession, s.reply)
	issueRoute(mux, s, "POST /api/v1/agent-sessions/{id}/stop", http.StatusOK, resolveSession, s.stop)
	issueRoute(mux, s, "POST /api/v1/agent-sessions/{id}/advance", http.StatusOK, resolveSession, s.advance)
}

// Profile and connection changes hold the exclusive workspace lock, which
// excludes every project write: a delegation or a progress report sees an
// agent either before the change or after it.
func adminWrite[T any](mux *http.ServeMux, s *Service, pattern string, status int, apply func(context.Context, *change.Tx, T, string) (any, error)) {
	mux.HandleFunc(pattern, auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		writeAdmin(w, r, s, status, apply)
	}))
}

func writeAdmin[T any](w http.ResponseWriter, r *http.Request, s *Service, status int, apply func(context.Context, *change.Tx, T, string) (any, error)) {
	var in T
	change.Write(w, r, s.pool, change.Mutation{
		Input: &in, Permission: workspaceAdmin, Status: status, ExclusiveWorkspace: true, ActorScoped: true,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			id := strings.ToLower(r.PathValue("id"))
			// Providers have readable IDs, which providerForEdit checks.
			if strings.Contains(r.Pattern, "/agents/{id}") && !change.ValidID(id) {
				return nil, change.NotFound
			}
			return apply(ctx, tx, in, id)
		},
	})
}

func issueRoute[T any](mux *http.ServeMux, s *Service, pattern string, status int, resolve func(string) func(context.Context, *change.Tx) (string, error), apply func(context.Context, *change.Tx, T, string) (any, error)) {
	mux.HandleFunc(pattern, auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		var in T
		id := strings.ToLower(r.PathValue("id"))
		change.Write(w, r, s.pool, change.Mutation{
			Input: &in, Permission: issueWrite, Status: status, Resolve: resolve(id),
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) { return apply(ctx, tx, in, id) },
		})
	}))
}

// record adds an audit entry. Never pass ticket text, instructions or keys.
func record(ctx context.Context, tx *change.Tx, action, subject, detail string) error {
	category := "workspace"
	var project *string
	if tx.ProjectID != "" {
		category, project = "project", &tx.ProjectID
	}
	_, err := tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,after_state)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,jsonb_build_object('detail',$8::text))`,
		tx.Actor.WorkspaceID, project, tx.Actor.UserID, change.Source(ctx, "api"), category, action, subject, detail)
	return err
}
