package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func TestMultilineCommentRequests(t *testing.T) {
	s := setup(t)
	b := s.project(t, "MC", s.admin, api.Workspace)
	issue := s.card(t, b, "Paragraphs", 0)
	path := issuePath(issue) + "/comments"
	// The text fits exactly. Its editor JSON exceeds the ordinary 256 KiB
	// budget because every line is a paragraph containing a text node.
	body := richtext.Plain(strings.Repeat("a\n", 5000))
	posted := s.request(s.admin, path, "many-lines", api.CreateCommentInput{Body: body})
	comment := decode[api.IssueComment](t, posted, 201)
	if !reflect.DeepEqual(comment.Body, body) {
		t.Fatal("multiline comment not preserved")
	}
	path = "/comments/" + comment.Id
	update := api.EditCommentInput{Body: richtext.Plain(strings.Repeat("界\n", 5000)), ExpectedVersion: comment.Version}
	send := func() response { return s.send(s.admin, "PATCH", path, "edit-lines", update) }
	r := send()
	edited := decode[api.IssueComment](t, r, 200)
	if edited.Version != 2 || !reflect.DeepEqual(edited.Body, update.Body) || r != send() {
		t.Fatal("edit or retry changed the multiline comment")
	}
	update.ExpectedVersion = edited.Version
	update.Body = richtext.Plain(strings.Repeat("x\n", 5000) + "y")
	expect(t, s.send(s.admin, "PATCH", path, "over-text-limit", update), 400)
}

func TestBulkMultibyteTitleRequests(t *testing.T) {
	s := setup(t)
	b := s.project(t, "MB", s.admin, api.Workspace)
	items := make([]fields, 200)
	next := strings.Repeat("臺", 255)
	for i := range items {
		old := fmt.Sprintf("%03d", i) + strings.Repeat("界", 252)
		card := s.card(t, b, old, 0)
		items[i] = fields{"id": card.Id, "edit": edit(patch("title", old, next))}
	}
	input := fields{"action": "edit", "items": items}
	send := func() response { return s.request(s.admin, "/projects/MB/issues/bulk", "large-edit", input) }
	// The final history statement fails after earlier groups have succeeded.
	// Neither the edited issues nor any preceding snapshots may commit.
	s.exec(t, `ALTER TABLE issue_history ADD CONSTRAINT stop_last_edit CHECK (issue_key <> 'MB-200' OR action <> 'edit')`)
	expect(t, send(), 500)
	s.counts(t, b.Project.Id, 200, 0)
	s.exec(t, "ALTER TABLE issue_history DROP CONSTRAINT stop_last_edit")
	r := send()
	changes := decode[api.BatchResult](t, r, 200)
	if changes.AffectedCount != len(items) || r != send() {
		t.Fatal("large bulk edit or replay was incomplete")
	}
	board := decode[api.Board](t, s.request(s.admin, boardPath(b.Project), "", nil), 200)
	if len(board.Cards) != len(items) {
		t.Fatal("bulk edit changed the number of cards")
	}
	for _, card := range board.Cards {
		if card.Title != next {
			t.Fatalf("wrong title for %s", card.Key)
		}
	}
}

func TestHistoryKeepsDocumentVersions(t *testing.T) {
	s := setup(t)
	b := s.project(t, "HV", s.admin, api.Private)
	const path = "/projects/HV/issues"
	old := richtext.Plain("First\nversion")
	next := richtext.Plain("Second version")
	i := decode[api.Issue](t, s.request(s.admin, path, "create", api.CreateIssueInput{Title: "Test", ColumnId: b.Columns[0].Id, Body: &old}), 201)
	replace := func() response {
		return s.send(s.admin, "PUT", issuePath(i)+"/body", "replace", api.SaveBodyInput{Body: next, ExpectedBodyVersion: 1})
	}
	s.exec(t, "ALTER TABLE issue_history ADD CONSTRAINT fail_body CHECK (action <> 'body')")
	expect(t, replace(), 500)
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(body_version=1 AND body=$2::jsonb)
		FROM issue_documents WHERE issue_id=$1`, i.Id, old)
	s.exec(t, "ALTER TABLE issue_history DROP CONSTRAINT fail_body")
	saved := replace()
	expect(t, saved, 200)
	if saved != replace() {
		t.Fatal("body retry changed the receipt")
	}
	expect(t, s.request(s.admin, movePath(i), "move", api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: 1}), 200)
	var intact bool
	err := s.db.QueryRow(t.Context(), `SELECT count(*)=3 AND bool_and((CASE action
		 WHEN 'create' THEN before_state IS NULL AND after_state->'body'=$2::jsonb
		 WHEN 'body' THEN before_state->'body'=$2::jsonb AND after_state->'body'=$3::jsonb
		 WHEN 'move' THEN before_state->'body'=$3::jsonb AND after_state->'body'=$3::jsonb
		 ELSE false END) IS TRUE)
		FROM issue_history_full WHERE issue_id=$1`, i.Id, old, next).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("historical bodies did not retain their versions: %v", err)
	}
	// Later writes must neither rewrite earlier snapshots nor copy the
	// current body into every scalar edit and deletion event.
	deleted := decode[api.BatchResult](t, s.send(s.admin, "DELETE", issuePath(i), "delete", fields{}), 200)
	expect(t, s.request(s.admin, "/delete-batches/"+*deleted.BatchId+"/restore", "restore", fields{}), 200)
	last := richtext.Plain("Third version")
	expect(t, s.send(s.admin, "PUT", issuePath(i)+"/body", "latest", api.SaveBodyInput{Body: last, ExpectedBodyVersion: 2}), 200)
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM issue_documents WHERE issue_id=$1)=3
		AND (SELECT count(*) FROM issue_history WHERE issue_id=$1 AND NOT (after_state ?| array['body','description'])
			AND (before_state IS NULL OR NOT (before_state ?| array['body','description'])))=6
		AND count(*)=6 AND bool_and((NOT (after_state ? '_body_ref')
		 AND (before_state IS NULL OR NOT (before_state ? '_body_ref'))
		 AND after_state->'body'=CASE (after_state->>'body_version')::bigint
			WHEN 1 THEN $2::jsonb WHEN 2 THEN $3::jsonb WHEN 3 THEN $4::jsonb END
		 AND (before_state IS NULL OR before_state->'body'=CASE (before_state->>'body_version')::bigint
			WHEN 1 THEN $2::jsonb WHEN 2 THEN $3::jsonb END)) IS TRUE)
		FROM issue_history_full WHERE issue_id=$1`, i.Id, old, next, last)
}
