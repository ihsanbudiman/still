// Package admin serves workspace administration and project configuration.
package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
)

const (
	workspaceAdmin = "workspace.admin"
	projectManage  = "project.manage"
)

type settings struct{ origin string }

func Register(mux *http.ServeMux, pool *pgxpool.Pool, origin string) {
	s := settings{origin: origin}
	read := func(path, permission string, get func(context.Context, *change.Tx, *http.Request) (any, error)) {
		mux.HandleFunc("GET /api/v1"+path, auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
			change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
				if permission == projectManage {
					id, err := projects.ResolveByKey(r.PathValue("key"))(ctx, tx)
					if err != nil {
						return nil, err
					}
					tx.ProjectID = id
				}
				if err := tx.Check(ctx, tx.ProjectID, permission); err != nil {
					return nil, err
				}
				return get(ctx, tx, r)
			})
		}))
	}
	read("/admin/workspace", workspaceAdmin, s.workspace)
	read("/admin/people", workspaceAdmin, people)
	read("/admin/roles", workspaceAdmin, roles)
	read("/admin/projects", workspaceAdmin, listProjects)
	read("/admin/audit", workspaceAdmin, auditLog)
	read("/projects/{key}/settings", projectManage, projectSettings)

	write(mux, pool, "PATCH /api/v1/admin/workspace", workspaceAdmin, s.updateWorkspace)
	write(mux, pool, "PUT /api/v1/admin/sign-in", workspaceAdmin, s.signIn)
	write(mux, pool, "PATCH /api/v1/admin/people/{id}", workspaceAdmin, updateMember)
	write(mux, pool, "POST /api/v1/admin/handoffs", workspaceAdmin, issueHandoff)
	write(mux, pool, "DELETE /api/v1/admin/handoffs/{id}", workspaceAdmin, revokeHandoff)
	write(mux, pool, "DELETE /api/v1/admin/requests/{id}", workspaceAdmin, dismissRequest)
	write(mux, pool, "PATCH /api/v1/projects/{key}/settings", projectManage, updateProject)
	write(mux, pool, "PUT /api/v1/projects/{key}/access", projectManage, setGrant)
}

// All administrative changes serialize on the workspace, including grant
// changes that could otherwise race the last-administrator check.
func write[T any](mux *http.ServeMux, pool *pgxpool.Pool, pattern, permission string, apply func(context.Context, *change.Tx, T, string) (any, error)) {
	mux.HandleFunc(pattern, auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
		var input T
		m := change.Mutation{
			Input: &input, Permission: permission, Status: http.StatusOK,
			ExclusiveWorkspace: true, ActorScoped: permission == workspaceAdmin,
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return apply(ctx, tx, input, strings.ToLower(r.PathValue("id")))
			},
		}
		if permission == projectManage {
			m.Resolve = projects.ResolveByKey(r.PathValue("key"))
		}
		if r.Method == http.MethodPost {
			m.Status = http.StatusCreated
		}
		change.Write(w, r, pool, m)
	}))
}

func validName(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= 100 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validRole(role string) bool { return role == "admin" || role == "member" || role == "viewer" }

func positive(value string, fallback, maximum int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > maximum {
		return 0, change.Invalid("Choose a valid page and limit.")
	}
	return n, nil
}

func stale() error {
	return change.Conflict("version_conflict", "The settings have changed. Refresh and try again.")
}
