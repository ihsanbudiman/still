package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/richtext"
	"still/internal/store"
)

func resolveIssue(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		return tx.Q.IssueProject(ctx, store.IssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
	}
}

func live(ctx context.Context, tx *change.Tx, id string) (store.Issue, error) {
	return tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: id})
}

func requireLive(ctx context.Context, tx *change.Tx, ids []string) error {
	var count int
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM issues WHERE project_id=$1 AND id=ANY($2::text[]::uuid[]) AND deleted_at IS NULL`, tx.ProjectID, ids).Scan(&count)
	if err == nil && count != len(ids) {
		return change.NotFound
	}
	return err
}

// A saved detail can contain other issues. Don't replay their titles after
// deletion, even when the original issue has since been reparented.
func checkReplay(ctx context.Context, tx *change.Tx, body json.RawMessage) error {
	var i api.Issue
	if err := json.Unmarshal(body, &i); err != nil {
		return err
	}
	ids := []string{i.Id}
	if i.Parent != nil {
		ids = append(ids, i.Parent.Id)
	}
	for _, c := range valueOr(i.Children, nil) {
		ids = append(ids, c.Id)
	}
	return requireLive(ctx, tx, ids)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	var input api.CreateIssueInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "issue.write", CheckReplay: checkReplay,
		Nullable: []string{"assigneeId", "parentId", "releaseId", "startDate", "dueDate", "points", "body.*"},
		Resolve:  projects.ResolveByKey(r.PathValue("key")),
		Apply:    func(ctx context.Context, tx *change.Tx) (any, error) { return create(ctx, tx, input) },
	})
}

const descriptionLimit = 20000

func document(body api.RichText) ([]byte, string, error) {
	text, err := richtext.Validate(body, descriptionLimit)
	if err != nil {
		return nil, "", change.Invalid("This " + err.Error() + ".")
	}
	data, err := json.Marshal(body)
	return data, text, err
}

func create(ctx context.Context, tx *change.Tx, in api.CreateIssueInput) (any, error) {
	i := store.Issue{
		Title: strings.TrimSpace(in.Title), Type: string(valueOr(in.Type, api.Task)), Priority: string(valueOr(in.Priority, api.Medium)),
		ColumnID: in.ColumnId, AssigneeID: in.AssigneeId, ReporterID: valueOr(in.ReporterId, tx.Actor.UserID),
		ParentID: in.ParentId, ReleaseID: in.ReleaseId, Flagged: valueOr(in.Flagged, false),
	}
	var err error
	if i.StartDate, err = date(in.StartDate); err != nil {
		return nil, err
	}
	if i.DueDate, err = date(in.DueDate); err != nil {
		return nil, err
	}
	if i.Points, err = points(in.Points); err != nil {
		return nil, err
	}
	if in.Body != nil && in.Description != nil {
		return nil, change.Invalid("Provide either a description or a rich document, not both.")
	}
	body := in.Body
	if body == nil {
		// Bound paragraph expansion before allocating a node per line.
		text := valueOr(in.Description, "")
		if utf8.RuneCountInString(text) > descriptionLimit {
			return nil, change.Invalid("The description exceeds its size limit.")
		}
		plain := richtext.Plain(text)
		body = &plain
	}
	i.Body, i.Description, err = document(*body)
	if err != nil {
		return nil, err
	}
	return insert(ctx, tx, i, valueOr(in.LabelIds, nil), "create")
}

func (h handler) duplicate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusCreated, Permission: "issue.write", Resolve: resolveIssue(id),
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return err
			}
			return checkReplay(ctx, tx, data)
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			i, err := live(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			var ids []string
			err = tx.DB().QueryRow(ctx, `SELECT ARRAY(SELECT label_id::text FROM issue_labels WHERE project_id=$1 AND issue_id=$2)`, tx.ProjectID, i.ID).Scan(&ids)
			if err != nil {
				return nil, err
			}
			const suffix = " (copy)"
			title := []rune(i.Title)
			i.Title = strings.TrimSpace(string(title[:min(len(title), 255-len(suffix))])) + suffix
			i.ReporterID = tx.Actor.UserID
			return insert(ctx, tx, i, ids, "duplicate")
		},
	})
}

func insert(ctx context.Context, tx *change.Tx, i store.Issue, labels []string, action string) (any, error) {
	refs := newReferences()
	if err := refs.validateIssue(i, nil); err != nil {
		return nil, err
	}
	if err := refs.check(ctx, tx); err != nil {
		return nil, err
	}
	done, err := destination(ctx, tx, i.ColumnID)
	if err != nil {
		return nil, err
	}
	number, err := tx.Q.AllocateNumber(ctx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	rank, err := position(ctx, tx, nil, 1)
	if err != nil {
		return nil, err
	}
	saved, err := tx.Q.InsertIssue(ctx, store.InsertIssueParams{
		WorkspaceID: tx.Actor.WorkspaceID, ProjectID: tx.ProjectID, Number: number, Rank: rank, Done: done,
		Title: i.Title, Description: i.Description, Body: i.Body, Type: i.Type, Priority: i.Priority, ColumnID: i.ColumnID,
		AssigneeID: i.AssigneeID, ReporterID: i.ReporterID, ParentID: i.ParentID, ReleaseID: i.ReleaseID,
		Points: i.Points, StartDate: i.StartDate, DueDate: i.DueDate, Flagged: i.Flagged,
	})
	if err != nil {
		return nil, err
	}
	if saved.ParentID != nil {
		if err := checkTree(ctx, tx, []string{saved.ID}); err != nil {
			return nil, err
		}
	}
	events := []change.Transition{{After: saved}}
	if len(labels) > 0 {
		if err := updateLabels(ctx, tx, events, []labelEdit{{Issue: saved.ID, Add: labels}}); err != nil {
			return nil, err
		}
	}
	if err := tx.Record(ctx, "api", action, events...); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, number)
}

func (h handler) body(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var input api.SaveBodyInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", Resolve: resolveIssue(id), CheckReplay: checkReplay,
		Nullable: []string{"body.*"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, err := live(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			if input.ExpectedBodyVersion < 1 {
				return nil, change.Invalid("Provide the current description version.")
			}
			body, text, err := document(input.Body)
			if err != nil {
				return nil, err
			}
			if before.BodyVersion != input.ExpectedBodyVersion {
				return nil, change.Conflict("stale_body", "The description changed. Refresh the issue and try again.")
			}
			after, err := tx.Q.UpdateBody(ctx, store.UpdateBodyParams{ProjectID: tx.ProjectID, ID: id, Description: text, Body: body})
			if err != nil {
				return nil, err
			}
			if err := tx.Record(ctx, "api", "body", change.Transition{Before: &before, After: after}); err != nil {
				return nil, err
			}
			return single(ctx, tx, tx.ProjectID, after.Number)
		},
	})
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
		Input: &input, Status: http.StatusOK, Permission: "issue.write", CheckReplay: checkReplay, Resolve: resolveIssue(id),
		Nullable: []string{"lane.expected", "lane.value"},
		Apply:    func(ctx context.Context, tx *change.Tx) (any, error) { return move(ctx, tx, id, input) },
	})
}

func move(ctx context.Context, tx *change.Tx, id string, in api.MoveIssueInput) (any, error) {
	if in.ExpectedPositionVersion < 1 || (in.BeforeId == nil) != (in.BeforePositionVersion == nil) ||
		(in.BeforeId != nil && (!change.ValidID(*in.BeforeId) || *in.BeforePositionVersion < 1)) {
		return nil, change.Invalid("Provide the current card version and, if placing before a card, its ID and version.")
	}
	if err := checkMoveView(in); err != nil {
		return nil, err
	}
	before, err := live(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	draft := before
	if in.Lane != nil {
		if err := applyRowChange(&draft, &before, *in.Lane); err != nil {
			return nil, err
		}
	}
	draft.ColumnID = in.ColumnId
	events := []change.Transition{{Before: &before, After: draft}}
	if err := save(ctx, tx, events, &in); err != nil {
		return nil, err
	}
	if !sameID(before.ParentID, draft.ParentID) {
		if err := checkTree(ctx, tx, []string{before.ID}); err != nil {
			return nil, err
		}
	}
	if err := tx.Record(ctx, "api", "move", events...); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, events[0].After.Number)
}

func boardCard(kind string) bool {
	switch api.IssueType(kind) {
	case api.Story, api.Task, api.Bug:
		return true
	}
	return false
}

func checkPlacement(ctx context.Context, tx *change.Tx, event change.Transition, in *api.MoveIssueInput) (*store.Issue, error) {
	before := event.Before
	if !boardCard(before.Type) || before.PositionVersion != in.ExpectedPositionVersion {
		return nil, change.Conflict("stale_position", "This card changed. Refresh the board and try again.")
	}
	// Removing an epic also removes its children. Check a known, in-project
	// anchor first so this race remains a placement conflict, while an unknown
	// or foreign anchor still fails the scoped lookup.
	var anchor *store.Issue
	if in.BeforeId != nil {
		a, err := tx.Q.MoveAnchor(ctx, store.MoveAnchorParams{ProjectID: tx.ProjectID, ID: *in.BeforeId})
		if err != nil {
			return nil, err
		}
		if a.DeletedAt.Valid || !boardCard(a.Type) || a.ID == before.ID ||
			!strings.EqualFold(a.ColumnID, in.ColumnId) || a.PositionVersion != *in.BeforePositionVersion {
			return nil, change.Conflict("stale_anchor", "The destination changed. Refresh the board and try again.")
		}
		anchor = &a
	}
	if in.Lane != nil {
		refs := newReferences()
		if err := refs.validateIssue(event.After, before); err != nil {
			return nil, err
		}
		if err := refs.check(ctx, tx); err != nil {
			return nil, err
		}
		if anchor != nil && !sameID(laneID(anchor, in.Lane.Field), in.Lane.Value) {
			return nil, change.Conflict("stale_anchor", "The destination row changed. Refresh the board and try again.")
		}
	}
	if anchor == nil {
		return nil, checkBoardMembership(ctx, tx, in, before.ID)
	}
	return anchor, checkBoardMembership(ctx, tx, in, before.ID, anchor.ID)
}

// Scalar status changes and drag/drop must agree about order, version and
// completion. Entering or leaving the board invalidates placements without
// changing the project-wide rank or completion time.
func save(ctx context.Context, tx *change.Tx, events []change.Transition, move *api.MoveIssueInput) error {
	params := make([]store.UpdateIssueParams, len(events))
	moves := 0
	for j, event := range events {
		i := event.After
		moving := move != nil || !strings.EqualFold(event.Before.ColumnID, i.ColumnID)
		if moving {
			moves++
		}
		params[j] = store.UpdateIssueParams{
			ProjectID: tx.ProjectID, ID: i.ID, Title: i.Title, Type: i.Type, Priority: i.Priority, ColumnID: i.ColumnID,
			AssigneeID: i.AssigneeID, ReporterID: i.ReporterID, ParentID: i.ParentID, ReleaseID: i.ReleaseID,
			Points: i.Points, StartDate: i.StartDate, DueDate: i.DueDate, Flagged: i.Flagged, Moving: moving,
			EligibilityChanged: boardCard(event.Before.Type) != boardCard(i.Type),
		}
	}
	if moves > 0 {
		columns, err := tx.Q.Columns(ctx, tx.ProjectID)
		if err != nil {
			return err
		}
		done := make(map[string]bool, len(columns))
		for _, c := range columns {
			done[c.ID] = c.Category == string(api.Done)
		}
		for j, p := range params {
			if !p.Moving {
				continue
			}
			if !change.ValidID(p.ColumnID) {
				return change.Invalid("Choose a valid column.")
			}
			complete, ok := done[strings.ToLower(p.ColumnID)]
			if !ok {
				return change.NotFound
			}
			params[j].Done = complete
		}
		// Scope every destination before evaluating board preconditions.
		var anchor *store.Issue
		if move != nil {
			anchor, err = checkPlacement(ctx, tx, events[0], move)
			if err != nil {
				return err
			}
		}
		first, err := position(ctx, tx, anchor, moves)
		if err != nil {
			return err
		}
		var index int64
		for j, p := range params {
			if p.Moving {
				params[j].Rank = first + index*rankGap
				index++
			}
		}
	}
	// sqlc sends all conditional updates in one pgx batch. Use RETURNING
	// values rather than draft values for each immutable history snapshot.
	var failure error
	tx.Q.UpdateIssue(ctx, params).QueryRow(func(j int, saved store.UpdateIssueRow, err error) {
		if failure == nil {
			failure = err
		}
		events[j].After = store.Issue(saved)
	})
	return failure
}
