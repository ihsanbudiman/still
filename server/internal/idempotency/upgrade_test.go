package idempotency

import (
	"net/http/httptest"
	"testing"

	"still/internal/api"
)

// New optional fields must not change the fingerprint of an M1 create
// that is retried after an upgrade. The original assignee could be null.
func TestFirstWorkflowCreateReplayAfterUpgrade(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/projects/AA/issues", nil)
	r.Header.Set("Idempotency-Key", "repeat")
	old, err := New(r, map[string]any{"assigneeId": nil, "columnId": "test-column", "title": "First"})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := New(r, api.CreateIssueInput{ColumnId: "test-column", Title: "First"})
	if err != nil || latest != old {
		t.Fatalf("new optional fields changed the create request identity: %v", err)
	}
}

func TestMoveReplayAfterBoardUpgrade(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/issues/first/move", nil)
	r.Header.Set("Idempotency-Key", "earlier-move")
	column := "column"
	anchor := "anchor"
	var version int64 = 6
	for _, anchored := range []bool{false, true} {
		old := map[string]any{"columnId": column, "expectedPositionVersion": 3}
		input := api.MoveIssueInput{ColumnId: column, ExpectedPositionVersion: 3}
		if anchored {
			old["beforeId"], old["beforePositionVersion"] = anchor, version
			input.BeforeId, input.BeforePositionVersion = &anchor, &version
		}
		want, err := New(r, old)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := New(r, input); err != nil || got != want {
			t.Fatalf("placement lost its retry identity (anchored %t): %v", anchored, err)
		}
	}
}
