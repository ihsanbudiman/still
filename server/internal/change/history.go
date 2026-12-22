package change

import (
	"context"
	"encoding/json"

	"still/internal/store"
)

// Record is the single issue-change hook for history and, from M4, sprint
// events. Capture immutable states in the writer's transaction; never rebuild
// history from mutable issue fields later. Creation has no prior state.
func (t *Tx) Record(ctx context.Context, source, action string, before *store.Issue, after store.Issue) error {
	next, err := json.Marshal(after)
	if err != nil {
		return err
	}
	var previous []byte
	if before != nil {
		previous, err = json.Marshal(before)
		if err != nil {
			return err
		}
	}
	_, err = t.Q.RecordIssueChange(ctx, store.RecordIssueChangeParams{
		ProjectID: t.ProjectID, IssueID: after.ID, ActorID: t.Actor.UserID,
		Source: source, Action: action, BeforeState: previous, AfterState: next,
	})
	return err
}
