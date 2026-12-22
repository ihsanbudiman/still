package change

import (
	"context"
	"encoding/json"
	"errors"

	"still/internal/store"
)

// Transition captures one issue before and after a logical change. Creation
// has no prior state. Include label names when modifying the join table.
type Transition struct {
	Before                    *store.Issue
	After                     store.Issue
	LabelsBefore, LabelsAfter []string
}

type snapshot struct {
	store.Issue
	// sqlc maps jsonb to []byte. Preserve the actual document, not base64.
	Body   json.RawMessage `json:"body"`
	Labels []string        `json:"labels,omitempty"`
}

// Record is the single issue-change hook for history and, from M4, sprint
// events. Large subtree operations send bounded groups, not a round trip per
// descendant. The caller holds the project lock through this entire change.
func (t *Tx) Record(ctx context.Context, source, action string, changes ...Transition) error {
	type event struct {
		Previous *snapshot `json:"previous"`
		Current  snapshot  `json:"current_state"`
	}
	events := make([]event, len(changes))
	for j, c := range changes {
		if c.After.ProjectID != t.ProjectID || (c.Before != nil && c.Before.ID != c.After.ID) {
			return errors.New("invalid issue history scope")
		}
		events[j].Current = snapshot{c.After, c.After.Body, c.LabelsAfter}
		if c.Before != nil {
			events[j].Previous = &snapshot{*c.Before, c.Before.Body, c.LabelsBefore}
		}
	}
	tag, err := t.db.Exec(ctx, `INSERT INTO issue_history (workspace_id,project_id,issue_id,actor_id,source,action,
		issue_key,title,before_state,after_state,created_at)
		SELECT p.workspace_id,p.id,i.id,$2,$3,$4,p.key||'-'||i.number,i.title,e.previous,e.current_state,statement_timestamp()
		FROM jsonb_to_recordset($5::jsonb) e(previous jsonb,current_state jsonb)
		JOIN issues i ON i.id=(e.current_state->>'id')::uuid
		JOIN projects p ON p.id=i.project_id WHERE p.id=$1`, t.ProjectID, t.Actor.UserID, source, action, events)
	if err == nil && tag.RowsAffected() != int64(len(changes)) {
		return errors.New("missing issue history row")
	}
	return err
}
