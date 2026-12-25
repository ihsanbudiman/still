package change

import (
	"context"
	"errors"
	"strconv"
	"time"

	"still/internal/store"
)

// CaptureSprintBaseline runs once at activation under the project lock. Keep
// even a large sprint in PostgreSQL and never materialize rich documents.
func (t *Tx) CaptureSprintBaseline(ctx context.Context, sprintID string, startedAt time.Time) error {
	tag, err := t.db.Exec(ctx, `INSERT INTO sprint_baseline
		(workspace_id,project_id,sprint_id,issue_id,actor_id,source,action,occurred_at,state)
		SELECT s.workspace_id,s.project_id,s.id,i.id,$3,$5,'start',$4,
			jsonb_build_object('id',i.id,'key',p.key||'-'||i.number,'title',i.title,'type',i.type,
				'columnId',c.id,'columnName',c.name,'points',i.points,'done',c.category='done')
		FROM sprints s JOIN projects p ON p.id=s.project_id
		JOIN issues i ON i.project_id=s.project_id AND i.sprint_id=s.id
		JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
		WHERE s.project_id=$1 AND s.id=$2 AND s.state='active' AND s.tracking='tracked'
		AND i.deleted_at IS NULL AND i.type IN ('story','task','bug')`, t.ProjectID, sprintID, t.Actor.UserID, startedAt, Source(ctx, "api"))
	if err == nil && tag.RowsAffected() == 0 {
		return Conflict("empty_sprint", "Add at least one card before starting the sprint.")
	}
	return err
}

// A nil state means absent. A present card with null points is distinct
// from a zero estimate, even though both contribute zero points.
type sprintState struct {
	ID         string `json:"id"`
	Key        string `json:"key"`
	Title      string `json:"title"`
	Type       string `json:"type"`
	ColumnID   string `json:"columnId"`
	ColumnName string `json:"columnName"`
	Points     *int32 `json:"points"`
	Done       bool   `json:"done"`
}

type sprintEvent struct {
	Action string       `json:"action"`
	Before *sprintState `json:"before,omitempty"`
	After  *sprintState `json:"after,omitempty"`
}

func appendSprintEvents(events []sprintEvent, before, after *sprintState) []sprintEvent {
	switch {
	case before == nil && after == nil:
		return events
	case before == nil:
		return append(events, sprintEvent{Action: "add", After: after})
	case after == nil:
		return append(events, sprintEvent{Action: "remove", Before: before})
	}
	if (before.Points == nil) != (after.Points == nil) || before.Points != nil && *before.Points != *after.Points {
		// Split a compound edit at the new estimate in the old status.
		estimated := after
		if before.Done != after.Done {
			intermediate := *before
			intermediate.Points = after.Points
			estimated = &intermediate
		}
		events = append(events, sprintEvent{Action: "estimate", Before: before, After: estimated})
		before = estimated
	}
	if before.Done != after.Done {
		action := "reopen"
		if after.Done {
			action = "complete"
		}
		events = append(events, sprintEvent{Action: action, Before: before, After: after})
	}
	return events
}

func (t *Tx) recordSprintEvents(ctx context.Context, source string, changes []Transition) error {
	// Include both sides: a departure may be the only tracked issue in the
	// batch. Resolve status from category, not the presence of a timestamp.
	var ids []string
	for _, c := range changes {
		if c.Before != nil && c.Before.SprintID != nil {
			ids = append(ids, c.Before.ColumnID)
		}
		if c.After.SprintID != nil {
			ids = append(ids, c.After.ColumnID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := t.db.Query(ctx, `SELECT s.id,p.key,c.id,c.name,c.category
		FROM sprints s JOIN projects p ON p.id=s.project_id JOIN columns c ON c.project_id=s.project_id
		WHERE s.project_id=$1 AND s.state='active' AND s.tracking='tracked' AND c.id=ANY($2::text[]::uuid[])`, t.ProjectID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	var sprintID, key string
	columns := make(map[string]store.Column)
	for rows.Next() {
		var col store.Column
		if err := rows.Scan(&sprintID, &key, &col.ID, &col.Name, &col.Category); err != nil {
			return err
		}
		columns[col.ID] = col
	}
	if err := rows.Err(); err != nil || sprintID == "" {
		return err
	}
	state := func(i *store.Issue, prior *store.Column) *sprintState {
		if i == nil || i.SprintID == nil || *i.SprintID != sprintID || i.DeletedAt.Valid ||
			(i.Type != "story" && i.Type != "task" && i.Type != "bug") {
			return nil
		}
		col := columns[i.ColumnID]
		if prior != nil {
			col = *prior
		}
		s := &sprintState{ID: i.ID, Key: key + "-" + strconv.FormatInt(i.Number, 10), Title: i.Title, Type: i.Type,
			ColumnID: i.ColumnID, ColumnName: col.Name, Done: col.Category == "done"}
		if i.Points.Valid {
			s.Points = &i.Points.Int32
		}
		return s
	}
	var events []sprintEvent
	for _, c := range changes {
		events = appendSprintEvents(events, state(c.Before, c.PreviousColumn), state(&c.After, nil))
	}
	if len(events) == 0 {
		return nil
	}
	// Reserve a contiguous range without changing the sprint's settings
	// version. The close handler freezes the sprint before carry-over.
	tag, err := t.db.Exec(ctx, `WITH reserved AS (
			UPDATE sprints SET event_seq=event_seq+$3
			WHERE project_id=$1 AND id=$2 AND state='active' AND tracking='tracked'
			RETURNING workspace_id,project_id,id,event_seq-$3 AS base
		) INSERT INTO sprint_events
			(workspace_id,project_id,sprint_id,seq,issue_id,actor_id,source,action,occurred_at,before_state,after_state)
			SELECT r.workspace_id,r.project_id,r.id,r.base+n,(coalesce(e->'after',e->'before')->>'id')::uuid,
				$4,$5,e->>'action',$7,e->'before',e->'after'
			FROM reserved r CROSS JOIN jsonb_array_elements($6::jsonb) WITH ORDINALITY events(e,n)`,
		t.ProjectID, sprintID, len(events), t.Actor.UserID, source, events, t.recordedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(events)) {
		return errors.New("incomplete sprint event capture")
	}
	return nil
}
