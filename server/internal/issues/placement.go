package issues

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func validatePosition(version int64, anchor *string, anchorVersion *int64) error {
	if version < 1 || (anchor == nil) != (anchorVersion == nil) ||
		(anchor != nil && (!change.ValidID(*anchor) || *anchorVersion < 1)) {
		return change.Invalid("Provide the current card version and, if placing before a card, its ID and version.")
	}
	return nil
}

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

// Stage the proposed row on the draft. checkPlacement validates its
// references together with the destination before any issue is updated.
func applyRowChange(draft, before *store.Issue, lane api.MoveLane) error {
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
	return nil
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

// Only on a missing destination, consult the anchor's scoped transition
// history. An old column, epic or assignee may itself have disappeared since
// the anchor left it. Require an actual departure: a title edit alone
// cannot turn a subsequently ineligible assignee into a moved anchor.
func missingMoveDestination(ctx context.Context, tx *change.Tx, in *api.MoveIssueInput) error {
	if in == nil || in.BeforeId == nil {
		return change.NotFound
	}
	prior := map[string]any{
		"column_id":        strings.ToLower(in.ColumnId),
		"position_version": *in.BeforePositionVersion,
		"deleted_at":       nil,
	}
	if lane := in.Lane; lane != nil {
		field := "parent_id"
		if lane.Field == api.LaneAssignee {
			field = "assignee_id"
		}
		prior[field] = nil
		if lane.Value != nil {
			prior[field] = strings.ToLower(*lane.Value)
		}
	}
	var known bool
	err := tx.DB().QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM issue_history h
		WHERE h.project_id=$1 AND h.issue_id=$2
		AND h.before_state @> $3::jsonb AND NOT (h.after_state @> $3::jsonb)
		AND h.before_state->>'type' IN ('story','task','bug')
		AND ($4::uuid IS NULL OR EXISTS (SELECT FROM boards b WHERE b.project_id=h.project_id AND b.id=$4))
	)`, tx.ProjectID, in.BeforeId, prior, in.BoardId).Scan(&known)
	if err != nil {
		return err
	}
	if !known {
		return change.NotFound
	}
	return change.Conflict("stale_anchor", "The destination changed. Refresh the board and try again.")
}
