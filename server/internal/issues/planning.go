package issues

import (
	"context"
	"net/http"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func (h handler) planIssue(w http.ResponseWriter, r *http.Request) {
	var input api.PlanIssueInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", Resolve: resolveIssue(id), CheckReplay: checkReplay,
		Nullable: []string{"expectedSprintId", "sprintId"},
		Apply:    func(ctx context.Context, tx *change.Tx) (any, error) { return plan(ctx, tx, id, input) },
	})
}

// Resolve only the referenced sprints, once even for a bulk edit. The
// project lock keeps these states stable until the issue updates commit.
type planningStates map[string]api.SprintState

func (states planningStates) get(id *string) api.SprintState {
	if id == nil {
		return ""
	}
	return states[strings.ToLower(*id)]
}

func loadPlanningStates(ctx context.Context, tx *change.Tx, ids ...*string) (planningStates, error) {
	var refs []string
	for _, id := range ids {
		if id != nil {
			if !change.ValidID(*id) {
				return nil, change.Invalid("Choose a valid sprint.")
			}
			refs = append(refs, *id)
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	rows, err := tx.DB().Query(ctx, `SELECT id,state FROM sprints WHERE project_id=$1 AND id=ANY($2::text[]::uuid[])`, tx.ProjectID, refs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(planningStates)
	for rows.Next() {
		var id string
		var state api.SprintState
		if err := rows.Scan(&id, &state); err != nil {
			return nil, err
		}
		states[id] = state
	}
	return states, rows.Err()
}

func (states planningStates) assignable(id *string) error {
	if id == nil {
		return nil
	}
	switch states.get(id) {
	case api.SprintPlanned, api.SprintActive:
		return nil
	case api.SprintCompleted:
		return change.Conflict("sprint_completed", "Choose a planned or active sprint, or move the issue to the backlog.")
	default:
		return change.NotFound
	}
}

// A deleted sprint can no longer be looked up. Return a conflict only for
// an actual departure by this version of a card in this project.
func missingPlanSprint(ctx context.Context, tx *change.Tx, sprint, issue string, version int64, code string) error {
	prior := map[string]any{"sprint_id": strings.ToLower(sprint), "position_version": version, "deleted_at": nil}
	var known bool
	err := tx.DB().QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM issue_history WHERE project_id=$1 AND issue_id=$2
		AND before_state @> $3::jsonb AND NOT (after_state @> $3::jsonb)
		AND before_state->>'type' IN ('story','task','bug')
	)`, tx.ProjectID, issue, prior).Scan(&known)
	if err != nil {
		return err
	}
	if known {
		return change.Conflict(code, "The sprint changed. Refresh the backlog and try again.")
	}
	return change.NotFound
}

func plan(ctx context.Context, tx *change.Tx, id string, in api.PlanIssueInput) (any, error) {
	if err := validatePosition(in.ExpectedPositionVersion, in.BeforeId, in.BeforePositionVersion); err != nil {
		return nil, err
	}
	before, err := live(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	states, err := loadPlanningStates(ctx, tx, in.ExpectedSprintId, in.SprintId)
	if err != nil {
		return nil, err
	}
	var anchor *store.Issue
	if in.BeforeId != nil {
		i, err := tx.Q.MoveAnchor(ctx, store.MoveAnchorParams{ProjectID: tx.ProjectID, ID: *in.BeforeId})
		if err != nil {
			return nil, err
		}
		anchor = &i
	}
	if in.ExpectedSprintId != nil && states.get(in.ExpectedSprintId) == "" {
		return nil, missingPlanSprint(ctx, tx, *in.ExpectedSprintId, id, in.ExpectedPositionVersion, "stale_position")
	}
	if err := states.assignable(in.SprintId); err != nil {
		if err == change.NotFound && anchor != nil {
			return nil, missingPlanSprint(ctx, tx, *in.SprintId, anchor.ID, *in.BeforePositionVersion, "stale_anchor")
		}
		return nil, err
	}
	if !boardCard(before.Type) || !sameID(before.SprintID, in.ExpectedSprintId) || before.PositionVersion != in.ExpectedPositionVersion {
		return nil, change.Conflict("stale_position", "This card changed. Refresh the backlog and try again.")
	}
	if anchor != nil && (anchor.ID == before.ID || !boardCard(anchor.Type) || anchor.DeletedAt.Valid ||
		anchor.PositionVersion != *in.BeforePositionVersion || !sameID(anchor.SprintID, in.SprintId)) {
		return nil, change.Conflict("stale_anchor", "The destination changed. Refresh the backlog and try again.")
	}
	rank, err := position(ctx, tx, anchor, 1)
	if err != nil {
		return nil, err
	}
	// A backlog placement never changes column or completion time.
	p := updateParams(before)
	p.Rank, p.Moving, p.SprintID = rank, true, in.SprintId
	events := []change.Transition{{Before: &before}}
	if err := updateIssues(ctx, tx, []store.UpdateIssueParams{p}, events); err != nil {
		return nil, err
	}
	if err := tx.Record(ctx, "api", "plan", events...); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, before.Number)
}
