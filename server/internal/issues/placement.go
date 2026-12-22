package issues

import (
	"context"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func checkMoveView(in api.MoveIssueInput) error {
	if (in.BoardId == nil) != (in.ExpectedBoardVersion == nil) ||
		(in.BoardId != nil && (!change.ValidID(*in.BoardId) || *in.ExpectedBoardVersion < 1)) {
		return change.Invalid("Provide the board ID and its current version together.")
	}
	if lane := in.Lane; lane != nil {
		if in.BoardId == nil || !lane.Field.Valid() ||
			(lane.Expected != nil && !change.ValidID(*lane.Expected)) ||
			(lane.Value != nil && !change.ValidID(*lane.Value)) {
			return change.Invalid("Provide the board, row type and valid current and destination rows.")
		}
	}
	return nil
}

func laneID(i *store.Issue, field api.MoveLaneField) *string {
	if field == api.LaneParent {
		return i.ParentID
	}
	return i.AssigneeID
}

// A row change is part of the same ranked movement. Validate its reference
// before the update and check any hierarchy change before writing history.
func applyRowChange(ctx context.Context, tx *change.Tx, draft, before *store.Issue, lane api.MoveLane) error {
	if !boardCard(before.Type) || !sameID(laneID(before, lane.Field), lane.Expected) {
		return change.Conflict("stale_row", "The card changed rows. Refresh the board and try again.")
	}
	switch lane.Field {
	case api.LaneAssignee:
		draft.AssigneeID = lane.Value
	case api.LaneParent:
		draft.ParentID = lane.Value
	default:
		return change.Invalid("Choose an assignee or epic row.")
	}
	refs := newReferences()
	if err := refs.validateIssue(*draft, before); err != nil {
		return err
	}
	return refs.check(ctx, tx)
}

// Hold the project lock throughout the membership check and update. An
// ordinary label or field edit may remove a card from a scoped board without
// changing its rank or position version. Such an anchor is no longer usable.
func checkBoardMembership(ctx context.Context, tx *change.Tx, in *api.MoveIssueInput, ids ...string) error {
	if in.BoardId == nil {
		return nil
	}
	view, _, err := lookupBoardView(ctx, tx, tx.ProjectID, *in.BoardId)
	if err != nil {
		return err
	}
	if view.Version != *in.ExpectedBoardVersion || !view.ScopeAvailable {
		return change.Conflict("stale_board", "The board changed. Refresh and try the move again.")
	}
	if view.Scope.Kind == api.ScopeAll {
		return nil
	}
	args := pgx.NamedArgs{"project": tx.ProjectID, "cards": ids}
	clause := boardSelection(view, args)
	var count int
	err = tx.DB().QueryRow(ctx, `SELECT count(*) FROM issues i
		WHERE i.project_id=@project AND i.deleted_at IS NULL AND i.id=ANY(@cards::text[]::uuid[])`+clause, args).Scan(&count)
	if err == nil && count != len(ids) {
		return change.Conflict("stale_scope", "The card or its destination is no longer on this board.")
	}
	return err
}
