package issues_test

import (
	"fmt"
	"sync"
	"testing"

	"still/internal/api"
)

// Start all requests together. Assertions run on the test goroutine.
func concurrent(n int, f func(int) response) []response {
	out := make([]response, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			out[i] = f(i)
		})
	}
	close(start)
	wg.Wait()
	return out
}

func TestConcurrentNumberingAndOrdering(t *testing.T) {
	s := setup(t)
	b := s.project(t, "CC", s.admin, api.Workspace)
	const n = 50
	const path = "/projects/CC/issues"
	created := concurrent(n, func(i int) response {
		key := fmt.Sprintf("card-%d", i)
		return s.request(s.admin, path, key, api.CreateIssueInput{Title: key, ColumnId: b.Columns[i%3].Id})
	})
	cards := make([]api.Issue, n)
	for _, r := range created {
		card := decode[api.Issue](t, r, 201)
		if card.Number < 1 || card.Number > n || cards[card.Number-1].Id != "" {
			t.Fatalf("invalid or duplicate issue number: %d", card.Number)
		}
		cards[card.Number-1] = card
	}
	s.counts(t, b.Project.Id, n, 0)

	// Converge on one gap. More insertions than bits of initial spacing
	// force rebalances under contention without invalidating the anchor.
	anchor := cards[0]
	move := api.MoveIssueInput{ColumnId: anchor.ColumnId, ExpectedPositionVersion: 1,
		BeforeId: &anchor.Id, BeforePositionVersion: &anchor.PositionVersion}
	moved := concurrent(n-1, func(i int) response {
		return s.request(s.admin, movePath(cards[i+1]), fmt.Sprintf("move-%d", i), move)
	})
	for _, r := range moved {
		got := decode[api.Issue](t, r, 200)
		if got.PositionVersion != 2 || got.ColumnId != anchor.ColumnId {
			t.Fatal(got)
		}
	}
	s.counts(t, b.Project.Id, n, n-1)
	rows := decode[[]api.Issue](t, s.request(s.admin, path, "", nil), 200)
	if len(rows) != n || rows[n-1].Id != anchor.Id || rows[n-1].PositionVersion != 1 {
		t.Fatal("rebalance moved or invalidated the anchor")
	}
	// Distinct conditional moves of the same version cannot both apply.
	attempts := concurrent(10, func(i int) response {
		return s.request(s.admin, movePath(anchor), fmt.Sprintf("compete-%d", i),
			api.MoveIssueInput{ColumnId: b.Columns[1+i%3].Id, ExpectedPositionVersion: 1})
	})
	wins := 0
	for _, r := range attempts {
		if r.status == 200 {
			wins++
		} else {
			expect(t, r, 409)
		}
	}
	if wins != 1 {
		t.Fatalf("expected one winner, got %d", wins)
	}
	s.counts(t, b.Project.Id, n, n)
}

func TestConcurrentReplays(t *testing.T) {
	s := setup(t)
	repeat := func(path, key string, in any, status int) response {
		t.Helper()
		results := concurrent(16, func(i int) response {
			return s.request(s.admin, path, key, in)
		})
		for _, r := range results {
			expect(t, r, status)
			if r != results[0] {
				t.Fatal("replay response differs")
			}
		}
		return results[0]
	}
	p := decode[api.Project](t, repeat("/projects", "project", api.CreateProjectInput{
		Key: "RE", Name: "Replay", Visibility: api.Private, LeadId: s.admin.id,
	}, 201), 201)
	b := decode[api.Board](t, s.request(s.admin, boardPath(p), "", nil), 200)
	card := decode[api.Issue](t, repeat("/projects/RE/issues", "card", api.CreateIssueInput{
		Title: "Only one", ColumnId: b.Columns[0].Id,
	}, 201), 201)
	repeat(movePath(card), "move", api.MoveIssueInput{
		ColumnId: b.Columns[3].Id, ExpectedPositionVersion: 1,
	}, 200)
	s.counts(t, p.Id, 1, 1)
}

func TestBoardEligibilityInvalidatesPlacement(t *testing.T) {
	s := setup(t)
	b := s.project(t, "EL", s.admin, api.Workspace)
	target := s.card(t, b, "changes type", 0)
	other := s.card(t, b, "other", 0)
	changeType := func(from, to string, bulk bool, version int64) api.Issue {
		t.Helper()
		key := from + "-" + to
		in := edit(patch("type", from, to))
		if bulk {
			items := []fields{{"id": target.Id, "edit": in}}
			expect(t, s.request(s.admin, "/projects/EL/issues/bulk", key, fields{"action": "edit", "items": items}), 200)
		} else {
			expect(t, s.send(s.admin, "PATCH", issuePath(target), key, in), 200)
		}
		got := s.detail(t, target)
		if got.PositionVersion != version || got.ColumnId != target.ColumnId {
			t.Fatalf("%s: position version=%d, column=%s", key, got.PositionVersion, got.ColumnId)
		}
		return got
	}
	reject := func(i api.Issue) {
		t.Helper()
		move := api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: i.PositionVersion}
		if got := decode[api.APIError](t, s.request(s.admin, movePath(i), "rejected", move), 409); got.Code != "stale_position" {
			t.Fatal(got)
		}
		before := api.MoveIssueInput{ColumnId: i.ColumnId, ExpectedPositionVersion: other.PositionVersion,
			BeforeId: &i.Id, BeforePositionVersion: &i.PositionVersion}
		if got := decode[api.APIError](t, s.request(s.admin, movePath(other), "rejected", before), 409); got.Code != "stale_anchor" {
			t.Fatal(got)
		}
	}

	epic := changeType("task", "epic", false, 2)
	reject(target) // old placement
	reject(epic)   // even a current version cannot move an epic on the board
	s.counts(t, b.Project.Id, 2, 1)
	changeType("epic", "story", true, 3)
	reject(target) // leaving and rejoining cannot revive the old placement
	changeType("story", "bug", false, 3)
	cards := decode[api.Board](t, s.request(s.admin, boardPath(b.Project), "", nil), 200).Cards
	if len(cards) != 2 || cards[0].Id != target.Id {
		t.Fatal("type change reordered the board")
	}
	reject(changeType("bug", "epic", true, 4))
	s.counts(t, b.Project.Id, 2, 4)

	status := edit(patch("columnId", target.ColumnId, b.Columns[3].Id))
	done := decode[api.Issue](t, s.send(s.admin, "PATCH", issuePath(target), "status", status), 200)
	if done.DoneAt == nil || done.PositionVersion != 5 {
		t.Fatal("status edit did not complete the epic")
	}
	reject(s.child(t, b, api.Subtask, &other, "subtask"))
	s.counts(t, b.Project.Id, 3, 5)
}

func TestStaleAnchors(t *testing.T) {
	s := setup(t)
	b := s.project(t, "ST", s.admin, api.Workspace)
	card := s.card(t, b, "card", 0)
	a := s.card(t, b, "anchor", 1)
	in := api.MoveIssueInput{ColumnId: a.ColumnId, ExpectedPositionVersion: 1, BeforeId: &a.Id, BeforePositionVersion: &a.PositionVersion}
	try := func(v api.MoveIssueInput, status int) {
		t.Helper()
		expect(t, s.request(s.admin, movePath(card), "failed", v), status)
	}
	bad := in
	bad.BeforePositionVersion = nil
	try(bad, 400)
	bad = in
	bad.BeforeId = nil
	try(bad, 400)
	bad = in
	bad.BeforeId = &card.Id
	try(bad, 409)
	missing := "00000000-0000-0000-0000-000000000000"
	bad.BeforeId = &missing
	try(bad, 404)
	bad = in
	bad.ColumnId = missing
	try(bad, 404)
	bad.ColumnId = s.project(t, "OT", s.admin, api.Private).Columns[0].Id
	try(bad, 404)
	s.counts(t, b.Project.Id, 2, 0)

	moved := decode[api.Issue](t, s.request(s.admin, movePath(a), "away", api.MoveIssueInput{
		ColumnId: b.Columns[2].Id, ExpectedPositionVersion: 1,
	}), 200)
	try(in, 409) // displaced
	in.ColumnId = moved.ColumnId
	try(in, 409) // right column, stale anchor version
	in.BeforePositionVersion = &moved.PositionVersion
	s.exec(t, "UPDATE issues SET deleted_at=now() WHERE id=$1", moved.Id)
	try(in, 409)
	expect(t, s.request(s.admin, "/projects/ST/issues/2", "", nil), 404)
	viewer := s.person(t, s.admin.workspace, "viewer")
	expect(t, s.request(viewer, movePath(a), "gone", api.MoveIssueInput{
		ColumnId: b.Columns[0].Id, ExpectedPositionVersion: 2,
	}), 404)
	expect(t, s.request(s.admin, movePath(a), "away", api.MoveIssueInput{
		ColumnId: b.Columns[2].Id, ExpectedPositionVersion: 1,
	}), 404)
	s.counts(t, b.Project.Id, 2, 1)
}
