package issues_test

import (
	"fmt"
	"testing"

	"still/internal/api"
)

func TestConcurrentLastOpenColumnAndFrozenMoveHistory(t *testing.T) {
	s := setup(t)
	b := s.project(t, "FR", s.admin, api.Workspace)
	card := s.card(t, b, "Status history", 0)
	open, done := b.Columns[:2], b.Columns[3]
	expect(t, s.request(s.admin, movePath(card), "move", api.MoveIssueInput{
		ColumnId: open[1].Id, ExpectedPositionVersion: card.PositionVersion,
	}), 200)
	const path = "/projects/FR/columns/"
	remove := func(c api.Column, preview api.ColumnImpact, key string) response {
		return s.request(s.admin, path+c.Id+"/delete", key, api.DeleteColumnInput{
			DestinationId: &done.Id, ExpectedWorkflowVersion: preview.WorkflowVersion, ExpectedProjectRevision: preview.ProjectRevision,
		})
	}
	expect(t, remove(b.Columns[2], s.impact(t, b, b.Columns[2]), "empty"), 200)
	previews := []api.ColumnImpact{s.impact(t, b, open[0]), s.impact(t, b, open[1])}
	results := concurrent(2, func(j int) response { return remove(open[j], previews[j], fmt.Sprintf("remove-%d", j)) })
	winner := 0
	if results[1].status == 200 {
		winner = 1
	}
	expect(t, results[winner], 200)
	expect(t, results[1-winner], 409)
	kept := open[1-winner]
	fresh := s.impact(t, b, kept)
	expect(t, remove(kept, fresh, "last-open"), 409)
	expect(t, s.send(s.admin, "PUT", path+kept.Id, "rename", api.UpdateColumnInput{
		Name: "Renamed", Category: kept.Category, ExpectedWorkflowVersion: fresh.WorkflowVersion,
	}), 200)
	recreated := decode[api.Column](t, s.request(s.admin, "/projects/FR/columns", "recreate", api.CreateColumnInput{
		Name: open[winner].Name, Category: api.Done, ExpectedWorkflowVersion: fresh.WorkflowVersion + 1,
	}), 201)
	if recreated.Id == open[winner].Id {
		t.Fatal("reused a deleted status identity")
	}
	page := decode[api.HistoryPage](t, s.request(s.admin, issuePath(card)+"/history?direction=asc", "", nil), 200)
	move := page.Items[1]
	if move.Action != "move" || len(move.Changes) != 2 || *move.Changes[0].Before != "To do" || *move.Changes[0].After != "In progress" ||
		*move.Changes[1].Before != "todo" || *move.Changes[1].After != "active" {
		t.Fatal("move followed a renamed, deleted or recreated status", move)
	}
	s.assertWorkflow(t, `SELECT before_state->>'column_id'=$1 AND after_state->>'column_id'=$2
		FROM issue_history WHERE action='move'`, open[0].Id, open[1].Id)
}
