package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

func (h handler) registerBoards(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/projects/{key}/boards", auth.Require(h.pool, h.createBoard))
	mux.HandleFunc("PUT /api/v1/projects/{key}/boards/{id}", auth.Require(h.pool, h.updateBoard))
	mux.HandleFunc("DELETE /api/v1/projects/{key}/boards/{id}", auth.Require(h.pool, h.deleteBoard))
	mux.HandleFunc("POST /api/v1/projects/{key}/columns", auth.Require(h.pool, h.createColumn))
	mux.HandleFunc("PUT /api/v1/projects/{key}/columns/{id}", auth.Require(h.pool, h.updateColumn))
	mux.HandleFunc("PUT /api/v1/projects/{key}/columns/order", auth.Require(h.pool, h.orderColumns))
	mux.HandleFunc("GET /api/v1/projects/{key}/columns/{id}/impact", auth.Require(h.pool, h.columnImpact))
	mux.HandleFunc("POST /api/v1/projects/{key}/columns/{id}/delete", auth.Require(h.pool, h.deleteColumn))
}

// Scope by project even for deletes: a successful retry may no longer have
// a board or column row to resolve, but still requires current access.
func (h handler) configure(w http.ResponseWriter, r *http.Request, m change.Mutation) {
	m.Resolve = projects.ResolveByKey(r.PathValue("key"))
	m.Permission = "board.manage"
	change.Write(w, r, h.pool, m)
}

func auditConfiguration(ctx context.Context, tx *change.Tx, action string, before, after any) error {
	_, err := tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,action,before_state,after_state)
		VALUES ($1,$2,$3,$7,$4,$5,$6)`, tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID, action, before, after, change.Source(ctx, "api"))
	return err
}

func configurationName(name string, limit int) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !validName(trimmed, limit) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", change.Invalid("Enter a valid name within the character limit, without control characters.")
	}
	return trimmed, nil
}

func (h handler) createBoard(w http.ResponseWriter, r *http.Request) {
	var in api.CreateBoardInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusCreated, CheckReplay: checkBoardReplay,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			return saveBoard(ctx, tx, nil, in.Name, in.Kind, in.Scope)
		},
	})
}

func (h handler) updateBoard(w http.ResponseWriter, r *http.Request) {
	var in api.UpdateBoardInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK, CheckReplay: checkBoardReplay,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, err := boardForEdit(ctx, tx, r.PathValue("id"), in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return saveBoard(ctx, tx, &before, in.Name, in.Kind, in.Scope)
		},
	})
}

func (h handler) deleteBoard(w http.ResponseWriter, r *http.Request) {
	var in api.DeleteBoardInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, err := boardForEdit(ctx, tx, r.PathValue("id"), in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			if before.IsDefault {
				return nil, change.Conflict("default_board", "The default board cannot be removed.")
			}
			if _, err := tx.DB().Exec(ctx, `DELETE FROM boards WHERE project_id=$1 AND id=$2 AND NOT is_default`, tx.ProjectID, before.Id); err != nil {
				return nil, err
			}
			return api.DeletedBoard{Id: before.Id}, auditConfiguration(ctx, tx, "board.delete", before, nil)
		},
	})
}

func boardForEdit(ctx context.Context, tx *change.Tx, id string, version int64) (api.BoardSummary, error) {
	var empty api.BoardSummary
	if version < 1 {
		return empty, change.Invalid("Provide a board version.")
	}
	b, err := configuredBoard(ctx, tx, id)
	if err == nil && version != b.Version {
		return empty, change.Conflict("board_changed", "The board changed. Refresh and try again.")
	}
	return b, err
}

func configuredBoard(ctx context.Context, tx *change.Tx, id string) (api.BoardSummary, error) {
	b, _, err := lookupBoardView(ctx, tx, tx.ProjectID, id)
	return b, err
}

// A saved response contains the original target's label and possibly an
// issue reference. Recheck that target even if this board has changed scope.
func checkBoardReplay(ctx context.Context, tx *change.Tx, body json.RawMessage) error {
	var saved api.BoardSummary
	if err := json.Unmarshal(body, &saved); err != nil {
		return err
	}
	if _, err := configuredBoard(ctx, tx, saved.Id); err != nil {
		return err
	}
	return checkBoardScope(ctx, tx, saved.Scope)
}

func checkBoardScope(ctx context.Context, tx *change.Tx, s api.BoardScope) error {
	if !s.Kind.Valid() || (s.Kind == api.ScopeType) != (s.Type != nil) || s.Type != nil && !s.Type.Valid() ||
		(s.Kind == api.ScopeEpic) != (s.EpicId != nil) || (s.Kind == api.ScopeLabel) != (s.LabelId != nil) ||
		(s.Kind == api.ScopeAssignee) != (s.AssigneeId != nil) {
		return change.Invalid("Choose exactly one board scope and its matching value.")
	}
	for _, id := range []*string{s.EpicId, s.AssigneeId, s.LabelId} {
		if id != nil && !change.ValidID(*id) {
			return change.Invalid("Choose a valid scope target.")
		}
	}
	var present bool
	var err error
	switch s.Kind {
	case api.ScopeEpic:
		err = tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM issues WHERE project_id=$1 AND id=$2 AND type='epic' AND deleted_at IS NULL)`, tx.ProjectID, s.EpicId).Scan(&present)
	case api.ScopeLabel:
		err = tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM labels WHERE project_id=$1 AND id=$2)`, tx.ProjectID, s.LabelId).Scan(&present)
	case api.ScopeAssignee:
		people, lookupErr := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: tx.ProjectID, UserID: s.AssigneeId})
		present, err = len(people) == 1, lookupErr
	default:
		return nil
	}
	if err == nil && !present {
		return change.NotFound
	}
	return err
}

func saveBoard(ctx context.Context, tx *change.Tx, before *api.BoardSummary, raw string, kind api.BoardKind, s api.BoardScope) (any, error) {
	name, err := configurationName(raw, 100)
	if err != nil {
		return nil, err
	}
	if !kind.Valid() {
		return nil, change.Invalid("Choose a board kind.")
	}
	if err := checkBoardScope(ctx, tx, s); err != nil {
		return nil, err
	}
	var workspace *string
	if s.AssigneeId != nil {
		workspace = &tx.Actor.WorkspaceID
	}
	args := []any{tx.ProjectID, name, kind, s.Kind, s.Type, s.EpicId, workspace, s.AssigneeId, s.LabelId}
	var id string
	action := "board.create"
	if before == nil {
		err = tx.DB().QueryRow(ctx, `INSERT INTO boards(project_id,name,kind,scope_kind,scope_type,scope_epic_id,scope_workspace_id,scope_assignee_id,scope_label_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, args...).Scan(&id)
	} else {
		if before.IsDefault && s.Kind != api.ScopeAll {
			return nil, change.Conflict("default_board", "The default board must show all cards.")
		}
		action = "board.update"
		err = tx.DB().QueryRow(ctx, `UPDATE boards SET name=$2,kind=$3,scope_kind=$4,scope_type=$5,scope_epic_id=$6,
			scope_workspace_id=$7,scope_assignee_id=$8,scope_label_id=$9,version=version+1
			WHERE project_id=$1 AND id=$10 RETURNING id`, append(args, before.Id)...).Scan(&id)
	}
	if err != nil {
		return nil, nameConflict(err)
	}
	after, err := configuredBoard(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if !after.ScopeAvailable {
		return nil, change.NotFound
	}
	return after, auditConfiguration(ctx, tx, action, before, after)
}
