package issues

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

// A retry may arrive long after a successful write. Never return a stored
// card that has since disappeared from this project.
func checkReplay(ctx context.Context, tx *change.Tx, body json.RawMessage) error {
	var issue api.Issue
	if err := json.Unmarshal(body, &issue); err != nil {
		return err
	}
	_, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issue.Id})
	return err
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	var input api.CreateIssueInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "issue.write",
		Lock:        projects.LockByKey(r.PathValue("key")),
		CheckReplay: checkReplay,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			return create(ctx, tx, input)
		},
	})
}

func create(ctx context.Context, tx *change.Tx, in api.CreateIssueInput) (any, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > 255 || strings.ContainsRune(title, 0) {
		return nil, change.Invalid("Enter an issue title of 1–255 characters.")
	}
	var description string
	if in.Description != nil {
		description = *in.Description
	}
	if utf8.RuneCountInString(description) > 20000 || strings.ContainsRune(description, 0) {
		return nil, change.Invalid("Enter a description of at most 20,000 characters.")
	}
	kind, priority := api.Task, api.Medium
	if in.Type != nil {
		kind = *in.Type
	}
	if in.Priority != nil {
		priority = *in.Priority
	}
	if !kind.Valid() || !priority.Valid() {
		return nil, change.Invalid("Choose a valid issue type and priority.")
	}
	done, err := destination(ctx, tx, in.ColumnId)
	if err != nil {
		return nil, err
	}
	if in.AssigneeId != nil {
		if !change.ValidID(*in.AssigneeId) {
			return nil, change.Invalid("Choose a valid assignee.")
		}
		eligible, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: tx.ProjectID, UserID: in.AssigneeId})
		if err != nil {
			return nil, err
		}
		if len(eligible) == 0 {
			return nil, change.NotFound
		}
	}

	number, err := tx.Q.AllocateNumber(ctx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	rank, err := position(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	issue, err := tx.Q.InsertIssue(ctx, store.InsertIssueParams{
		WorkspaceID: tx.Actor.WorkspaceID, ProjectID: tx.ProjectID, Number: number, Title: title,
		Description: description, Type: string(kind), Priority: string(priority), ColumnID: in.ColumnId,
		AssigneeID: in.AssigneeId, ReporterID: tx.Actor.UserID, Rank: rank, Done: done,
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Record(ctx, "api", "create", nil, issue); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, issue.Number)
}

func destination(ctx context.Context, tx *change.Tx, id string) (bool, error) {
	if !change.ValidID(id) {
		return false, change.Invalid("Choose a valid column.")
	}
	category, err := tx.Q.ColumnCategory(ctx, store.ColumnCategoryParams{ProjectID: tx.ProjectID, ID: id})
	return category == string(api.Done), err
}

func (h handler) move(w http.ResponseWriter, r *http.Request) {
	var input api.MoveIssueInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write",
		CheckReplay: checkReplay,
		Lock: func(ctx context.Context, tx *change.Tx) (string, error) {
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			return tx.Q.LockIssueProject(ctx, store.LockIssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			return move(ctx, tx, id, input)
		},
	})
}

func move(ctx context.Context, tx *change.Tx, id string, in api.MoveIssueInput) (any, error) {
	if in.ExpectedPositionVersion < 1 || (in.BeforeId == nil) != (in.BeforePositionVersion == nil) ||
		(in.BeforeId != nil && (!change.ValidID(*in.BeforeId) || *in.BeforePositionVersion < 1)) {
		return nil, change.Invalid("Provide the current card version and, if placing before a card, its ID and version.")
	}
	before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: id})
	if err != nil {
		return nil, err
	}
	done, err := destination(ctx, tx, in.ColumnId)
	if err != nil {
		return nil, err
	}
	if before.PositionVersion != in.ExpectedPositionVersion {
		return nil, change.Conflict("stale_position", "This card moved. Refresh the board and try again.")
	}
	var anchor *store.Issue
	if in.BeforeId != nil {
		anchor, err = checkAnchor(ctx, tx, before.ID, in)
		if err != nil {
			return nil, err
		}
	}
	rank, err := position(ctx, tx, anchor)
	if err != nil {
		return nil, err
	}
	after, err := tx.Q.MoveIssue(ctx, store.MoveIssueParams{
		ProjectID: tx.ProjectID, ID: id, ColumnID: in.ColumnId, Rank: rank, Done: done,
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Record(ctx, "api", "move", &before, after); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, after.Number)
}

func checkAnchor(ctx context.Context, tx *change.Tx, movingID string, in api.MoveIssueInput) (*store.Issue, error) {
	stale := change.Conflict("stale_anchor", "The destination changed. Refresh the board and try again.")
	a, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: *in.BeforeId})
	if errors.Is(err, pgx.ErrNoRows) {
		foreign, err := tx.Q.ForeignAnchor(ctx, store.ForeignAnchorParams{ID: *in.BeforeId, ProjectID: tx.ProjectID})
		if err != nil {
			return nil, err
		}
		if foreign {
			return nil, change.NotFound
		}
		return nil, stale
	}
	if err != nil {
		return nil, err
	}
	if a.ID == movingID || !strings.EqualFold(a.ColumnID, in.ColumnId) || a.PositionVersion != *in.BeforePositionVersion {
		return nil, stale
	}
	return &a, nil
}
