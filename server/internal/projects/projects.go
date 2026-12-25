// Package projects serves project discovery and creation.
package projects

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/store"
)

var keyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,9}$`)

func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	mux.HandleFunc("GET /api/v1/projects", auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := tx.Check(ctx, "", "project.read"); err != nil {
				return nil, err
			}
			return visible(ctx, tx, nil)
		})
	}))
	mux.HandleFunc("GET /api/v1/projects/{key}", auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			id, err := ByKey(ctx, tx, r.PathValue("key"))
			if err != nil {
				return nil, err
			}
			return detail(ctx, tx, id)
		})
	}))
	mux.HandleFunc("POST /api/v1/projects", auth.Require(pool, func(w http.ResponseWriter, r *http.Request) {
		var input api.CreateProjectInput
		change.Write(w, r, pool, change.Mutation{
			Input: &input, Status: http.StatusCreated, Permission: "project.create",
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return create(ctx, tx, input)
			},
		})
	}))
}

// ByKey resolves and authorizes a project for a read.
func ByKey(ctx context.Context, tx *change.Tx, key string) (string, error) {
	id, err := ResolveByKey(key)(ctx, tx)
	if err != nil {
		return "", err
	}
	return id, tx.Check(ctx, id, "project.read")
}

func ResolveByKey(key string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !keyPattern.MatchString(key) {
			return "", change.NotFound
		}
		return tx.Q.ProjectID(ctx, store.ProjectIDParams{WorkspaceID: tx.Actor.WorkspaceID, Key: strings.ToUpper(key)})
	}
}

func visible(ctx context.Context, tx *change.Tx, id *string) ([]api.Project, error) {
	rows, err := tx.Q.VisibleProjects(ctx, store.VisibleProjectsParams{
		WorkspaceID: tx.Actor.WorkspaceID, UserID: tx.Actor.UserID, ProjectID: id,
	})
	if err != nil {
		return nil, err
	}
	out := make([]api.Project, len(rows))
	for j, row := range rows {
		p := row.Project
		out[j] = api.Project{
			Id: p.ID, Key: p.Key, Name: p.Name, Color: p.Color,
			Lead:       api.Person{Id: p.LeadID, Name: row.LeadName},
			Visibility: api.Visibility(p.Visibility), Revision: p.Revision, DefaultBoardId: row.DefaultBoardID,
		}
	}
	return out, nil
}

func detail(ctx context.Context, tx *change.Tx, id string) (api.Project, error) {
	rows, err := visible(ctx, tx, &id)
	if err != nil {
		return api.Project{}, err
	}
	if len(rows) == 0 {
		return api.Project{}, change.NotFound
	}
	return rows[0], nil
}

func Get(ctx context.Context, tx *change.Tx, id string) (api.Project, error) {
	if err := tx.Check(ctx, id, "project.read"); err != nil {
		return api.Project{}, err
	}
	return detail(ctx, tx, id)
}

func create(ctx context.Context, tx *change.Tx, input api.CreateProjectInput) (api.Project, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !keyPattern.MatchString(input.Key) {
		return api.Project{}, change.Invalid("Use 2–10 letters or digits, starting with a letter.")
	}
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 100 || strings.ContainsRune(input.Name, 0) {
		return api.Project{}, change.Invalid("Enter a project name of 1–100 characters.")
	}
	if !input.Visibility.Valid() || !change.ValidID(input.LeadId) {
		return api.Project{}, change.Invalid("Choose a project lead and visibility.")
	}
	id, err := tx.Q.CreateProject(ctx, store.CreateProjectParams{
		WorkspaceID: tx.Actor.WorkspaceID, Key: strings.ToUpper(input.Key),
		Name: input.Name, LeadID: input.LeadId, Visibility: string(input.Visibility),
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return api.Project{}, change.Conflict("project_key_taken", "That project key is unavailable.")
	}
	if err != nil {
		return api.Project{}, err
	}
	tx.ProjectID = id
	for _, user := range []string{tx.Actor.UserID, input.LeadId} {
		if err := tx.Q.GrantProject(ctx, store.GrantProjectParams{
			WorkspaceID: tx.Actor.WorkspaceID, ProjectID: id, UserID: user,
		}); err != nil {
			return api.Project{}, err
		}
	}
	if err := tx.Q.CreateDefaultBoard(ctx, id); err != nil {
		return api.Project{}, err
	}
	if err := tx.Q.CreateInitialColumns(ctx, id); err != nil {
		return api.Project{}, err
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,action,subject,detail,after_state)
		SELECT workspace_id,id,$2,$3,'project.create',key,name,
			jsonb_build_object('key',key,'leadId',lead_id,'visibility',visibility)
		FROM projects WHERE id=$1`, id, tx.Actor.UserID, change.Source(ctx, "api"))
	if err != nil {
		return api.Project{}, err
	}
	return Get(ctx, tx, id)
}
