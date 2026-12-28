package github

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"still/internal/change"
	"still/internal/issues"
	"still/internal/store"
)

type rule struct {
	Event    string
	ColumnID string
	Enabled  bool
}

type ruleSet struct {
	rules   map[string]rule
	columns map[string]store.Column
	actorID string
}

func loadRuleSet(ctx context.Context, tx *change.Tx) (*ruleSet, error) {
	rs := &ruleSet{rules: map[string]rule{}, columns: map[string]store.Column{}}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	for _, col := range columns {
		rs.columns[col.ID] = col
	}
	rows, err := tx.DB().Query(ctx, `SELECT r.event, r.enabled, c.id, c.category, c.position
		FROM github_rules r JOIN columns c ON c.project_id=r.project_id AND c.id=r.column_id
		WHERE r.project_id=$1`, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r rule
		var category string
		var position int32
		if err := rows.Scan(&r.Event, &r.Enabled, &r.ColumnID, &category, &position); err != nil {
			return nil, err
		}
		rs.rules[r.Event] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	actor, err := ruleActor(ctx, tx)
	if err != nil {
		return nil, err
	}
	rs.actorID = actor
	return rs, nil
}

func ruleActor(ctx context.Context, tx *change.Tx) (string, error) {
	var actor string
	err := tx.DB().QueryRow(ctx, `SELECT updated_by FROM github_rule_settings WHERE project_id=$1`, tx.ProjectID).Scan(&actor)
	if err == nil {
		return actor, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var connected *string
	err = tx.DB().QueryRow(ctx, `SELECT connected_by FROM github_connections WHERE workspace_id=$1`, tx.Actor.WorkspaceID).Scan(&connected)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Actor.UserID, nil
	}
	if err != nil {
		return "", err
	}
	if connected == nil || *connected == "" {
		return tx.Actor.UserID, nil
	}
	return *connected, nil
}

type issueState struct {
	id       string
	typ      string
	columnID string
	category string
	position int32
}

func readIssueState(ctx context.Context, tx *change.Tx, issueID string) (issueState, bool, error) {
	var s issueState
	err := tx.DB().QueryRow(ctx, `SELECT i.id, i.type, i.column_id, c.category, c.position
		FROM issues i JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
		WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL`, tx.ProjectID, issueID).
		Scan(&s.id, &s.typ, &s.columnID, &s.category, &s.position)
	if errors.Is(err, pgx.ErrNoRows) {
		return issueState{}, false, nil
	}
	if err != nil {
		return issueState{}, false, err
	}
	return s, true, nil
}

func categoryRank(category string) (int, bool) {
	switch category {
	case "todo":
		return 0, true
	case "active":
		return 1, true
	case "done":
		return 2, true
	default:
		return 0, false
	}
}

func forwardMove(current, target store.Column) bool {
	currentRank, ok := categoryRank(current.Category)
	if !ok {
		return false
	}
	targetRank, ok := categoryRank(target.Category)
	if !ok {
		return false
	}
	if targetRank != currentRank {
		return targetRank > currentRank
	}
	return target.Position > current.Position
}

// apply evaluates one rule event against the issue's current state. It always
// re-reads the issue so multiple events in one sync see earlier moves.
func (rs *ruleSet) apply(ctx context.Context, tx *change.Tx, issueID, event string) (bool, error) {
	r, ok := rs.rules[event]
	if !ok || !r.Enabled {
		return false, nil
	}
	current, live, err := readIssueState(ctx, tx, issueID)
	if err != nil || !live {
		return false, err
	}
	if current.typ == "epic" {
		return false, nil
	}
	if current.columnID == r.ColumnID {
		return false, nil
	}
	target, ok := rs.columns[r.ColumnID]
	if !ok {
		return false, nil
	}
	if event == "pull_closed" {
		if current.category != "active" {
			return false, nil
		}
		// A fork pull request never moves an issue, so it must not hold one either.
		var open int
		err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM github_pull_issues pi
			JOIN github_pulls p ON p.project_id=pi.project_id AND p.repository_id=pi.repository_id AND p.number=pi.number
			WHERE pi.project_id=$1 AND pi.issue_id=$2 AND p.state='open' AND NOT p.fork`, tx.ProjectID, issueID).Scan(&open)
		if err != nil {
			return false, err
		}
		if open > 0 {
			return false, nil
		}
	} else {
		if event == "pull_opened" && current.category == "done" {
			return false, nil
		}
		if event == "branch_created" && current.category != "todo" {
			return false, nil
		}
		currentColumn, ok := rs.columns[current.columnID]
		if !ok || !forwardMove(currentColumn, target) {
			return false, nil
		}
	}
	oldActor := tx.Actor
	if rs.actorID != "" {
		tx.Actor.UserID = rs.actorID
	}
	defer func() { tx.Actor = oldActor }()
	moveCtx := change.WithOrigin(ctx, change.GitHub)
	if err := issues.MoveByAutomation(moveCtx, tx, issueID, r.ColumnID); err != nil {
		return false, err
	}
	return true, nil
}
