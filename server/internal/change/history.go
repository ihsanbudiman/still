package change

import (
	"context"
	"errors"
	"slices"

	"still/internal/store"
)

// Transition captures one issue before and after a logical change. Creation
// has no prior state. Include label names when modifying the join table.
type Transition struct {
	Before                    *store.Issue
	After                     store.Issue
	LabelsBefore, LabelsAfter []string
	// Recategorization replaces the source column in place before Record.
	PreviousColumn *store.Column
	Mentions       []string
}

type snapshot struct {
	store.Issue
	// Omit both document fields from the wire. The referenced version
	// contains the exact rich body and its searchable plain text.
	Body           [0]byte  `json:"body,omitempty"`
	Description    [0]byte  `json:"description,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	ColumnName     string   `json:"column_name,omitempty"`
	ColumnCategory string   `json:"column_category,omitempty"`
}

// Record is the single issue-change hook for history and sprint events.
// Large subtree operations send bounded groups, not a round trip per
// descendant. The caller holds the project lock through this entire change.
func (t *Tx) Record(ctx context.Context, source, action string, changes ...Transition) error {
	if len(changes) == 0 {
		return nil
	}
	// One logical write can span many Record calls. Stamp every chunk
	// after the project lock, including when the write crosses midnight.
	// Transaction start could predate waiting for the lock.
	if t.recordedAt.IsZero() {
		if err := t.db.QueryRow(ctx, "SELECT statement_timestamp()").Scan(&t.recordedAt); err != nil {
			return err
		}
	}
	// Notifications still depend on the kind of change, not on its client.
	stored := Source(ctx, source)
	// Bound label sets and metadata per statement while retaining the
	// transaction, issue order and project lock across the whole edit.
	for group := range slices.Chunk(changes, 16) {
		if err := t.recordHistory(ctx, stored, action, group); err != nil {
			return err
		}
	}
	// Each transition can emit up to two small events.
	for group := range slices.Chunk(changes, 64) {
		if err := t.recordSprintEvents(ctx, stored+"."+action, group); err != nil {
			return err
		}
	}
	return t.issueNotifications(ctx, source, action, changes)
}

func (t *Tx) recordHistory(ctx context.Context, source, action string, changes []Transition) error {
	type event struct {
		Previous *snapshot `json:"previous"`
		Current  snapshot  `json:"current_state"`
	}
	events := make([]event, len(changes))
	for j, c := range changes {
		if c.After.ProjectID != t.ProjectID || (c.Before != nil && (c.Before.ID != c.After.ID || c.Before.ProjectID != t.ProjectID)) {
			return errors.New("invalid issue history scope")
		}
		events[j].Current = snapshot{Issue: c.After, Labels: c.LabelsAfter}
		if c.Before != nil {
			events[j].Previous = &snapshot{Issue: *c.Before, Labels: c.LabelsBefore}
			if prior := c.PreviousColumn; prior != nil {
				if prior.ProjectID != t.ProjectID || prior.ID != c.Before.ColumnID {
					return errors.New("invalid history column")
				}
				events[j].Previous.ColumnName = prior.Name
				events[j].Previous.ColumnCategory = prior.Category
			}
		}
	}
	// Resolve both immutable keys without selecting either body. A missing
	// version must fail the transaction, just like a missing issue.
	tag, err := t.db.Exec(ctx, `INSERT INTO issue_history (workspace_id,project_id,issue_id,actor_id,source,action,
		issue_key,title,before_state,after_state,created_at)
		SELECT p.workspace_id,p.id,i.id,$2,$3,$4,p.key||'-'||i.number,i.title,
			jsonb_build_object('_body_ref',true,'column_name',prior.name,'column_category',prior.category,'sprint_name',old_sprint.name) || e.previous,
			e.current_state || jsonb_build_object('_body_ref',true,'column_name',col.name,'column_category',col.category,'sprint_name',new_sprint.name),
			$6
		FROM jsonb_to_recordset($5::jsonb) e(previous jsonb,current_state jsonb)
		JOIN issues i ON i.id=(e.current_state->>'id')::uuid AND i.body_version=(e.current_state->>'body_version')::bigint
		JOIN issue_documents curr ON curr.project_id=i.project_id AND curr.issue_id=i.id AND curr.body_version=i.body_version
		LEFT JOIN issue_documents prev ON prev.project_id=i.project_id AND prev.issue_id=i.id AND prev.body_version=(e.previous->>'body_version')::bigint
		JOIN columns col ON col.project_id=i.project_id AND col.id=(e.current_state->>'column_id')::uuid
		LEFT JOIN columns prior ON prior.project_id=i.project_id AND prior.id=(e.previous->>'column_id')::uuid
		LEFT JOIN sprints old_sprint ON old_sprint.project_id=i.project_id AND old_sprint.id=(e.previous->>'sprint_id')::uuid
		LEFT JOIN sprints new_sprint ON new_sprint.project_id=i.project_id AND new_sprint.id=(e.current_state->>'sprint_id')::uuid
		JOIN projects p ON p.id=i.project_id
		WHERE p.id=$1 AND (e.previous IS NULL OR prev.issue_id IS NOT NULL)`, t.ProjectID, t.Actor.UserID, source, action, events, t.recordedAt)
	if err == nil && tag.RowsAffected() != int64(len(changes)) {
		return errors.New("missing issue history row")
	}
	return err
}
