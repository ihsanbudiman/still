package issues

import (
	"context"

	"still/internal/change"
)

// MoveByAutomation moves one live issue to another column using the same
// validation, done timestamp and history recording as an ordinary status edit.
func MoveByAutomation(ctx context.Context, tx *change.Tx, issueID, columnID string) error {
	before, err := live(ctx, tx, issueID)
	if err != nil {
		return err
	}
	draft := before
	draft.ColumnID = columnID
	events := []change.Transition{{Before: &before, After: draft}}
	if err := save(ctx, tx, events, nil); err != nil {
		return err
	}
	return tx.Record(ctx, "api", "move", events...)
}
