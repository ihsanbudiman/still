package issues_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
)

func (s *site) commandRevision(t *testing.T, b api.Board) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow(t.Context(), `SELECT revision FROM projects WHERE id=$1`, b.Project.Id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *site) commandSprint(t *testing.T, b api.Board, name string) api.Sprint {
	t.Helper()
	return decode[api.Sprint](t, s.request(s.admin, "/projects/"+b.Project.Key+"/sprints", b.Project.Key+"-plan-"+name,
		api.SprintFields{Name: name, Timezone: "UTC", NonWorkingDays: []int{6, 7}}), 201)
}

func (s *site) commandStart(t *testing.T, b api.Board, sprint api.Sprint) api.Sprint {
	t.Helper()
	start, end := "2020-01-01", "2020-01-14"
	return decode[api.Sprint](t, s.request(s.admin, "/sprints/"+sprint.Id+"/start", "start-"+sprint.Id,
		api.SprintStart{Name: sprint.Name, StartDate: &start, EndDate: &end, Timezone: "UTC", NonWorkingDays: []int{6, 7},
			ExpectedVersion: sprint.Version, ExpectedProjectRevision: s.commandRevision(t, b)}), 200)
}

func (s *site) commandCard(t *testing.T, b api.Board, sprint api.Sprint, title string, column int) api.Issue {
	t.Helper()
	return decode[api.Issue](t, s.request(s.admin, "/projects/"+b.Project.Key+"/issues", "card-"+title,
		api.CreateIssueInput{Title: title, ColumnId: b.Columns[column].Id, SprintId: &sprint.Id}), 201)
}

func commandPlan(i api.Issue, sprint *string, anchor *api.Issue) api.PlanIssueInput {
	in := api.PlanIssueInput{ExpectedPositionVersion: i.PositionVersion, ExpectedSprintId: i.SprintId, SprintId: sprint}
	if anchor != nil {
		in.BeforeId, in.BeforePositionVersion = &anchor.Id, &anchor.PositionVersion
	}
	return in
}

func TestIssuePlanningScopePlacementAndRetry(t *testing.T) {
	s := setup(t)
	member := s.person(t, s.admin.workspace, "member")
	viewer := s.person(t, s.admin.workspace, "viewer")
	b := s.project(t, "PC", viewer, api.Workspace)
	foreign := s.project(t, "PF", s.admin, api.Private)
	plan := s.commandSprint(t, b, "Next")
	other := s.commandSprint(t, foreign, "Private")
	outside := s.card(t, foreign, "Hidden", 1)
	first := s.card(t, b, "Other column", 0)
	anchor := s.commandCard(t, b, plan, "Destination", 1)
	card := s.card(t, b, "Finished", 3)
	path := issuePath(card) + "/plan"
	input := commandPlan(card, &plan.Id, &anchor)
	send := func(actor account, body any) response { return s.request(actor, path, "position", body) }
	expect(t, send(viewer, input), 403)
	expect(t, s.request(member, issuePath(outside)+"/plan", "hidden", commandPlan(outside, nil, nil)), 404)
	for _, body := range []fields{
		{"expectedPositionVersion": 1, "sprintId": nil}, {"expectedPositionVersion": 1, "expectedSprintId": nil},
		{"expectedPositionVersion": 1, "expectedSprintId": nil, "sprintId": nil, "beforeId": anchor.Id},
		{"expectedPositionVersion": 1, "expectedSprintId": nil, "sprintId": "not-a-sprint"},
	} {
		expect(t, send(member, body), 400)
	}
	for _, in := range []api.PlanIssueInput{commandPlan(card, &other.Id, nil), commandPlan(card, nil, &outside)} {
		expect(t, send(member, in), 404)
	}
	wrong := commandPlan(card, nil, nil)
	wrong.ExpectedSprintId = &other.Id
	expect(t, send(member, wrong), 404)
	wrong.ExpectedSprintId = &plan.Id
	expect(t, send(member, wrong), 409)
	for _, in := range []api.PlanIssueInput{commandPlan(card, nil, &card), commandPlan(card, nil, &anchor), commandPlan(card, &plan.Id, &first)} {
		expect(t, send(member, in), 409)
	}
	// Exhaust the gap across columns. Rebalancing keeps the other versions.
	s.exec(t, `UPDATE issues SET rank=number WHERE project_id=$1`, b.Project.Id)
	revision := s.commandRevision(t, b)
	results := concurrent(4, func(int) response { return send(member, input) })
	moved := decode[api.Issue](t, results[0], 200)
	for _, got := range results {
		if got != results[0] {
			t.Fatal("same-key placement did not return the same result")
		}
	}
	if moved.SprintId == nil || *moved.SprintId != plan.Id || moved.PositionVersion != 2 || moved.ColumnId != card.ColumnId ||
		!reflect.DeepEqual(moved.DoneAt, card.DoneAt) || s.commandRevision(t, b) != revision+1 {
		t.Fatal("placement changed status, failed to assign, or advanced more than once")
	}
	cards := viewCards(t, s, b.Id).Cards
	if len(cards) != 3 || cards[0].Id != first.Id || cards[1].Id != card.Id || cards[2].Id != anchor.Id || cards[2].PositionVersion != 1 {
		t.Fatal("anchor did not use project-wide order")
	}
	expect(t, s.request(member, path, "stale", input), 409)
	expect(t, send(member, commandPlan(card, nil, nil)), 409)
	expect(t, send(member, fields{"expectedPositionVersion": 1, "sprintId": plan.Id, "beforeId": anchor.Id, "beforePositionVersion": 1}), 400)
	s.exec(t, `UPDATE memberships SET role='viewer' WHERE user_id=$1`, member.id)
	expect(t, send(member, input), 403)
	// A scalar transfer invalidates existing anchors without reordering.
	old := commandPlan(first, &plan.Id, &anchor)
	newAnchor := decode[api.Issue](t, s.send(s.admin, "PATCH", issuePath(anchor), "depart", edit(patch("sprintId", plan.Id, nil))), 200)
	if newAnchor.PositionVersion != 2 || newAnchor.SprintId != nil || viewCards(t, s, b.Id).Cards[2].Id != anchor.Id {
		t.Fatal("scalar assignment changed order or kept an old position version")
	}
	expect(t, s.request(s.admin, issuePath(first)+"/plan", "left", old), 409)
	expect(t, s.send(s.admin, "DELETE", issuePath(anchor), "delete", fields{}), 200)
	expect(t, s.request(s.admin, path, "deleted-anchor", commandPlan(moved, nil, &newAnchor)), 409)
	revision = s.commandRevision(t, b)
	expect(t, s.send(s.admin, "DELETE", "/projects/PC/sprints/"+plan.Id, "discard", api.SprintDelete{ExpectedVersion: plan.Version, ExpectedProjectRevision: revision}), 200)
	lost := commandPlan(first, &plan.Id, &moved)
	if problem := decode[api.APIError](t, s.request(s.admin, issuePath(first)+"/plan", "lost", lost), 409); problem.Code != "stale_anchor" {
		t.Fatal("missing sprint hid a known departure", problem.Code)
	}
	lost.SprintId = &other.Id
	expect(t, s.request(s.admin, issuePath(first)+"/plan", "unknown", lost), 404)
	page := decode[api.HistoryPage](t, s.request(viewer, issuePath(card)+"/history?direction=asc", "", nil), 200)
	if page.Total != 3 || page.Items[1].Action != "plan" || !reflect.DeepEqual(page.Items[1].Changes, []api.HistoryChange{{Field: "Sprint", After: &plan.Name}}) ||
		!reflect.DeepEqual(page.Items[2].Changes, []api.HistoryChange{{Field: "Sprint", Before: &plan.Name}}) {
		t.Fatal("lost historical sprint name after deletion", page)
	}
}

func TestIssuePlanningEligibilityAndConditions(t *testing.T) {
	s := setup(t)
	b := s.project(t, "PE", s.admin, api.Workspace)
	other := s.project(t, "OE", s.admin, api.Workspace)
	plan := s.commandSprint(t, b, "Plan")
	foreign := s.commandSprint(t, other, "Other")
	const path = "/projects/PE/issues"
	in := fields{"title": "Shared", "columnId": b.Columns[0].Id, "sprintId": foreign.Id}
	expect(t, s.request(s.admin, path, "issue", in), 404)
	in["sprintId"], in["type"] = plan.Id, "epic"
	expect(t, s.request(s.admin, path, "issue", in), 400)
	in["type"] = "task"
	created := s.request(s.admin, path, "issue", in)
	card := decode[api.Issue](t, created, 201)
	in["sprintId"] = nil
	expect(t, s.request(s.admin, path, "issue", in), 409)
	in["sprintId"] = plan.Id
	copy := decode[api.Issue](t, s.request(s.admin, issuePath(card)+"/duplicate", "copy", fields{}), 201)
	sub := s.child(t, b, api.Subtask, &card, "Inherited")
	for _, i := range []api.Issue{card, copy, sub} {
		if i.SprintId == nil || *i.SprintId != plan.Id {
			t.Fatalf("%s missing effective sprint", i.Key)
		}
	}
	s.assertWorkflow(t, `SELECT sprint_id IS NULL FROM issues WHERE id=$1`, sub.Id)
	expect(t, s.send(s.admin, "PATCH", issuePath(sub), "sub", edit(patch("sprintId", nil, plan.Id))), 400)
	expect(t, s.request(s.admin, issuePath(sub)+"/plan", "plan-sub", commandPlan(sub, &plan.Id, nil)), 409)
	expect(t, s.send(s.admin, "PATCH", issuePath(copy), "foreign", edit(patch("sprintId", plan.Id, foreign.Id))), 404)
	expect(t, s.send(s.admin, "PATCH", issuePath(card), "stale", edit(patch("sprintId", nil, plan.Id))), 409)
	revision := s.commandRevision(t, b)
	for j, expected := range []any{nil, plan.Id} {
		bulk := fields{"action": "edit", "items": []fields{
			{"id": card.Id, "edit": edit(patch("sprintId", plan.Id, nil))},
			{"id": copy.Id, "edit": edit(patch("sprintId", expected, nil), patch("type", "task", "epic"))},
		}}
		r := s.request(s.admin, path+"/bulk", "atomic", bulk)
		if j == 0 {
			expect(t, r, 409)
			if s.commandRevision(t, b) != revision || s.detail(t, card).SprintId == nil {
				t.Fatal("stale membership committed part of the batch")
			}
		} else if decode[api.BatchResult](t, r, 200).AffectedCount != 2 || s.request(s.admin, path+"/bulk", "atomic", bulk) != r {
			t.Fatal("bulk replay changed")
		}
	}
	if got := s.detail(t, copy); got.Type != api.Epic || got.SprintId != nil || got.PositionVersion != 2 || s.detail(t, sub).SprintId != nil || s.commandRevision(t, b) != revision+1 {
		t.Fatal("type and membership changes did not invalidate placement exactly once")
	}
	if s.request(s.admin, path, "issue", in) != created {
		t.Fatal("create replay must return original membership")
	}
	// A stale position cannot overwrite a concurrent sprint decision.
	card = s.detail(t, card)
	responses := concurrent(2, func(j int) response {
		return s.request(s.admin, issuePath(card)+"/plan", fmt.Sprintf("compete-%d", j), commandPlan(card, &plan.Id, nil))
	})
	if responses[0].status+responses[1].status != 200+409 {
		t.Fatalf("expected one successful placement, got %d and %d", responses[0].status, responses[1].status)
	}
	bad := commandPlan(card, &plan.Id, nil)
	bad.BeforeId = &foreign.Id
	bad.ExpectedSprintId = &plan.Id
	bad.BeforePositionVersion = &card.PositionVersion
	expect(t, s.request(s.admin, issuePath(card)+"/plan", "missing", bad), 404)
	if got := s.detail(t, sub); got.SprintId == nil || !strings.EqualFold(*got.SprintId, plan.Id) {
		t.Fatal("inherited membership did not follow parent")
	}
}
