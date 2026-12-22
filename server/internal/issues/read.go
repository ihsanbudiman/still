// Package issues exposes board and issue APIs.
package issues

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

type handler struct{ pool *pgxpool.Pool }

func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	h := handler{pool}
	mux.HandleFunc("GET /api/v1/boards/{id}/cards", auth.Require(pool, h.board))
	mux.HandleFunc("GET /api/v1/projects/{key}/issues", auth.Require(pool, h.read))
	mux.HandleFunc("GET /api/v1/projects/{key}/issues/{number}", auth.Require(pool, h.read))
	mux.HandleFunc("POST /api/v1/projects/{key}/issues", auth.Require(pool, h.create))
	mux.HandleFunc("POST /api/v1/issues/{id}/move", auth.Require(pool, h.move))
}

func (h handler) read(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		if raw := r.PathValue("number"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 1 {
				return nil, change.NotFound
			}
			return single(ctx, tx, id, n)
		}
		return list(ctx, tx, id, 0)
	})
}

func single(ctx context.Context, tx *change.Tx, id string, number int64) (api.Issue, error) {
	rows, err := list(ctx, tx, id, number)
	if err != nil {
		return api.Issue{}, err
	}
	if len(rows) == 0 {
		return api.Issue{}, change.NotFound
	}
	return rows[0], nil
}

func list(ctx context.Context, tx *change.Tx, projectID string, number int64) ([]api.Issue, error) {
	rows, err := tx.Q.ListIssues(ctx, store.ListIssuesParams{
		ProjectID: projectID, Number: pgtype.Int8{Int64: number, Valid: number != 0},
	})
	if err != nil {
		return nil, err
	}
	out := make([]api.Issue, len(rows))
	for j, row := range rows {
		i := row.Issue
		out[j] = api.Issue{
			Id: i.ID, Key: row.ProjectKey + "-" + strconv.FormatInt(i.Number, 10), Number: i.Number,
			Title: i.Title, Description: i.Description, Type: api.IssueType(i.Type),
			Priority: api.Priority(i.Priority), ColumnId: i.ColumnID, PositionVersion: i.PositionVersion,
		}
		if i.AssigneeID != nil {
			out[j].Assignee = &api.Person{Id: *i.AssigneeID, Name: row.AssigneeName}
		}
		if i.DoneAt.Valid {
			at := i.DoneAt.Time.UTC()
			out[j].DoneAt = &at
		}
	}
	return out, nil
}

func (h handler) board(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		if !change.ValidID(id) {
			return nil, change.NotFound
		}
		b, err := tx.Q.GetBoard(ctx, store.GetBoardParams{ID: id, WorkspaceID: tx.Actor.WorkspaceID})
		if err != nil {
			return nil, err
		}
		project, err := projects.Get(ctx, tx, b.ProjectID)
		if err != nil {
			return nil, err
		}
		cards, err := list(ctx, tx, project.Id, 0)
		if err != nil {
			return nil, err
		}
		columns, err := tx.Q.Columns(ctx, project.Id)
		if err != nil {
			return nil, err
		}
		people, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: project.Id})
		if err != nil {
			return nil, err
		}
		out := api.Board{
			Id: b.ID, Kind: api.BoardKind(b.Kind), Name: b.Name, Project: project, Cards: cards,
			Columns: make([]api.Column, len(columns)), People: make([]api.Person, len(people)),
		}
		for j, c := range columns {
			out.Columns[j] = api.Column{
				Id: c.ID, Name: c.Name, Category: api.ColumnCategory(c.Category), Color: c.Color, Position: int(c.Position),
			}
		}
		for j, u := range people {
			out.People[j] = api.Person{Id: u.ID, Name: u.Name}
		}
		return out, nil
	})
}
