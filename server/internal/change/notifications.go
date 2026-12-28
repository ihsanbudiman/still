package change

import (
	"context"
	"strings"

	"still/internal/notify"
)

// Issue mutations use one fan-out for assignments, mentions and subscriptions.
// Collaboration commands know their comment and attachment targets and emit
// their own event instead of notifying again from their activity entry.
func (t *Tx) issueNotifications(ctx context.Context, source, action string, changes []Transition) error {
	family, _, _ := strings.Cut(action, ".")
	switch family {
	case "comment", "reply", "reaction", "worklog", "estimate", "link", "attachment", "watch", "doc", "delegate":
		return nil
	}
	if source == "import" {
		return nil
	}
	var created []string
	pending := make([]notify.Event, 0, len(changes))
	for _, change := range changes {
		after := change.After
		if after.DeletedAt.Valid {
			continue
		}
		before := change.Before
		e := notify.Event{IssueID: after.ID, Kind: "updated", Watch: true, Mentions: change.Mentions}
		if before == nil {
			created = append(created, after.ID)
			e.Watch = false
		} else if before.ColumnID != after.ColumnID {
			e.Kind = "moved"
		}
		if after.AssigneeID != nil && (before == nil || before.AssigneeID == nil || *after.AssigneeID != *before.AssigneeID) {
			e.AssignedTo = *after.AssigneeID
		}
		if e.Watch || e.AssignedTo != "" || len(e.Mentions) > 0 {
			pending = append(pending, e)
		}
	}
	if len(created) > 0 {
		_, err := t.db.Exec(ctx, `INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id)
     SELECT $1,$2,issue_id,$3 FROM unnest($4::uuid[]) ids(issue_id) ON CONFLICT DO NOTHING`,
			t.Actor.WorkspaceID, t.ProjectID, t.Actor.UserID, created)
		if err != nil {
			return err
		}
	}
	return notify.Batch(ctx, t.db, t.Actor, t.ProjectID, pending)
}
