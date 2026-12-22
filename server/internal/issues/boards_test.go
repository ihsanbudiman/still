package issues_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
)

func (s *site) assertWorkflow(t *testing.T, query string, args ...any) {
	t.Helper()
	var ok bool
	if err := s.db.QueryRow(t.Context(), query, args...).Scan(&ok); err != nil || !ok {
		t.Fatalf("failed workflow invariant: %v\n%s", err, query)
	}
}

func TestBoardManagementAccessVersionsAndLostResponses(t *testing.T) {
	s := setup(t)
	a := s.admin
	lead, viewer := s.person(t, a.workspace, "member"), s.person(t, a.workspace, "viewer")
	hidden, outside := s.person(t, a.workspace, "admin"), s.person(t, "", "admin")
	b := s.project(t, "BA", lead, api.Private)
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", a.workspace, b.Project.Id, viewer.id)
	other := s.project(t, "BB", a, api.Private)
	const path = "/projects/BA/boards"
	in := api.CreateBoardInput{Name: " Sprint board ", Kind: api.SprintBoard, Scope: api.BoardScope{Kind: api.ScopeAll}}
	create := func(actor account) response { return s.request(actor, path, "create", in) }
	for user, code := range map[account]int{lead: 403, viewer: 403, hidden: 404, outside: 404, {}: 401} {
		expect(t, create(user), code)
		expect(t, s.send(user, "DELETE", path+"/"+b.Id, "delete", api.DeleteBoardInput{ExpectedVersion: 1}), code)
		columns := "/projects/BA/columns"
		expect(t, s.request(user, columns+"/"+b.Columns[0].Id+"/impact", "", nil), code)
		expect(t, s.request(user, columns, "column", api.CreateColumnInput{Name: "Next", Category: api.Todo, ExpectedWorkflowVersion: 1}), code)
	}
	result := create(a)
	named := decode[api.BoardSummary](t, result, 201)
	if named.Name != "Sprint board" || named.Kind != api.SprintBoard || named.IsDefault || named.Version != 1 || !named.ScopeAvailable || result != create(a) {
		t.Fatal("create or retry diverged", named)
	}
	expect(t, s.request(a, path, "create", api.CreateBoardInput{Name: "Other", Kind: in.Kind, Scope: in.Scope}), 409)
	for _, name := range []string{" ", "bad\nname", "\u0085", strings.Repeat("界", 101)} {
		expect(t, s.request(a, path, "invalid", api.CreateBoardInput{Name: name, Kind: in.Kind, Scope: in.Scope}), 400)
	}
	for _, name := range []string{"board", " SpRint Board"} {
		expect(t, s.request(a, path, "duplicate", api.CreateBoardInput{Name: name, Kind: in.Kind, Scope: in.Scope}), 409)
	}
	update := api.UpdateBoardInput{Name: "Flow", Kind: api.Flow, Scope: in.Scope, ExpectedVersion: 1}
	put := func(id, key string) response { return s.send(a, "PUT", path+"/"+id, key, update) }
	expect(t, put(other.Id, "foreign"), 404)
	updated := put(named.Id, "update")
	if got := decode[api.BoardSummary](t, updated, 200); got.Kind != api.Flow || got.Version != 2 || got.Name != "Flow" || updated != put(named.Id, "update") || create(a) != result {
		t.Fatal("rename, version or replay failed", got)
	}
	expect(t, put(named.Id, "stale"), 409)
	remove := func(id string, version int64) response {
		return s.send(a, "DELETE", path+"/"+id, "remove", api.DeleteBoardInput{ExpectedVersion: version})
	}
	expect(t, remove(other.Id, 1), 404)
	expect(t, remove(b.Id, 1), 409)
	expect(t, remove(named.Id, 1), 409)
	update.Name, update.Kind = "Default", api.SprintBoard
	update.Scope = api.BoardScope{Kind: api.ScopeAssignee, AssigneeId: &a.id}
	expect(t, put(b.Id, "default"), 409)
	update.Scope = in.Scope
	if d := decode[api.BoardSummary](t, put(b.Id, "default"), 200); !d.IsDefault || d.Kind != api.SprintBoard || d.Name != "Default" || d.Version != 2 {
		t.Fatal("default identity lost")
	}
	deleted := remove(named.Id, 2)
	if got := decode[api.DeletedBoard](t, deleted, 200); got.Id != named.Id || deleted != remove(named.Id, 2) {
		t.Fatal("hard deletion replay failed")
	}
	expect(t, s.request(viewer, "/boards/"+named.Id+"/cards", "", nil), 404)
	s.assertWorkflow(t, `SELECT revision=5 AND workflow_version=1 AND (SELECT count(*) FROM boards WHERE project_id=$1)=1
		AND (SELECT count(*) FROM audit_log WHERE project_id=$1 AND actor_id=$2 AND action<>'project.create')=4
		AND EXISTS(SELECT FROM audit_log WHERE action='board.delete' AND before_state->>'name'='Flow' AND after_state IS NULL)
		FROM projects WHERE id=$1`, b.Project.Id, a.id)
	s.exec(t, `UPDATE memberships SET role='member' WHERE user_id=$1`, a.id)
	expect(t, remove(named.Id, 2), 403)
	s.exec(t, `DELETE FROM project_access WHERE user_id=$1`, a.id)
	expect(t, remove(named.Id, 2), 404)
}

func TestBoardDirectoryAndUnavailableScopes(t *testing.T) {
	s := setup(t)
	a := s.admin
	person := s.person(t, a.workspace, "viewer")
	b := s.project(t, "SC", person, api.Private)
	other := s.project(t, "OT", a, api.Private)
	const base = "/projects/SC"
	epic := s.child(t, b, api.Epic, nil, "Only visible when live")
	foreign := s.child(t, other, api.Epic, nil, "Other")
	task := s.card(t, b, "Not an epic", 1)
	label := decode[api.Label](t, s.request(a, base+"/labels", "tag", fields{"name": "UI"}), 201)
	hidden := s.person(t, a.workspace, "member")
	create := func(key string, scope fields) response {
		return s.request(a, base+"/boards", key, fields{"kind": "flow", "name": key, "scope": scope})
	}
	for _, scope := range []fields{{}, {"kind": "not-real"}, {"kind": "all", "assigneeId": person.id}, {"kind": "type", "type": "epic"}, {"kind": "label"}, {"kind": "epic", "epicId": "bad"}, {"kind": "assignee", "assigneeId": a.id, "type": "story"}} {
		expect(t, create("bad", scope), 400)
	}
	for _, scope := range []fields{{"kind": "epic", "epicId": foreign.Id}, {"kind": "epic", "epicId": task.Id}, {"kind": "label", "labelId": epic.Id}, {"kind": "assignee", "assigneeId": hidden.id}} {
		expect(t, create("bad", scope), 404)
	}
	scopes := []fields{{"kind": "all"}, {"kind": "type", "type": "bug"}, {"kind": "epic", "epicId": epic.Id}, {"kind": "assignee", "assigneeId": person.id}, {"kind": "label", "labelId": label.Id}}
	var saved []api.BoardSummary
	for j, scope := range scopes {
		saved = append(saved, decode[api.BoardSummary](t, create(fmt.Sprintf("A%d", j), scope), 201))
	}
	directory := func(actor account) api.IssueOptions {
		return decode[api.IssueOptions](t, s.request(actor, base+"/issue-options", "", nil), 200)
	}
	options := directory(person)
	if options.WorkflowVersion != 1 || len(options.Boards) != 6 || !options.Boards[0].IsDefault || options.Boards[0].Id != b.Id || !reflect.DeepEqual(options.Boards[1:], saved) {
		t.Fatal("inconsistent board directory", options.Boards)
	}
	view := func(j int) api.Board {
		return decode[api.Board](t, s.request(a, "/boards/"+saved[j].Id+"/cards", "", nil), 200)
	}
	if e := view(2); e.ScopeEpic == nil || e.ScopeEpic.Id != epic.Id || e.ScopeEpic.Key != epic.Key || e.ScopeEpic.Assignee.Id != a.id || !reflect.DeepEqual(e.ScopeEpic, saved[2].ScopeEpic) || len(e.Cards) != 0 || !strings.Contains(*e.ScopeLabel, epic.Title) || *saved[3].ScopeLabel != "viewer" || *saved[4].ScopeLabel != "UI" {
		t.Fatal("missing scope reference or label")
	}
	del := decode[api.BatchResult](t, s.send(a, "DELETE", issuePath(epic), "delete", fields{}), 200)
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, person.id)
	for _, j := range []int{2, 3} {
		v := view(j)
		d := directory(a).Boards[j+1]
		if v.ScopeAvailable || v.ScopeLabel != nil || v.ScopeEpic != nil || len(v.Cards) != 0 || d.ScopeAvailable || d.ScopeLabel != nil || d.ScopeEpic != nil {
			t.Fatalf("scope %d leaked details or broadened", j)
		}
		expect(t, create(fmt.Sprintf("A%d", j), scopes[j]), 404)
	}
	expect(t, s.request(a, "/delete-batches/"+*del.BatchId+"/restore", "restore", fields{}), 200)
	if !view(2).ScopeAvailable || view(2).ScopeEpic == nil {
		t.Fatal("restore did not reactivate scope")
	}
	expect(t, s.send(a, "PATCH", issuePath(epic), "type", edit(patch("type", "epic", "task"))), 200)
	if view(2).ScopeAvailable {
		t.Fatal("former epic still considered eligible")
	}
	expect(t, s.send(a, "PUT", base+"/boards/"+saved[3].Id, "repair", api.UpdateBoardInput{Name: "Repaired", Kind: api.Flow, Scope: api.BoardScope{Kind: api.ScopeAll}, ExpectedVersion: 1}), 200)
	if !view(3).ScopeAvailable || len(view(3).Cards) != 2 {
		t.Fatal("could not repair unavailable board")
	}
}

func TestAmbiguousWorkflowRequestsLeaveNoWrites(t *testing.T) {
	s := setup(t)
	b := s.project(t, "JSON", s.admin, api.Workspace)
	card := s.child(t, b, api.Task, nil, "One")
	extra := scopedView(t, s, b, "Triage", fields{"kind": "all"})
	const base = "/projects/JSON"
	path := base + "/boards/" + extra.Id
	expect(t, s.send(s.admin, "PUT", path, "rename", fields{"name": "Updated", "kind": "flow", "scope": fields{"kind": "all"}, "expectedVersion": 1}), 200)
	before := viewCards(t, s, b.Id)
	for _, tc := range []struct{ method, path, body string }{
		{"DELETE", path, `{"expectedVersion":1,"ExpectedVersion":2}`},
		{"DELETE", path, `{"expectedVersion":1,"expectedVersion":2}`},
		{"DELETE", path, `{"expectedVersion":1,"expected\u0056ersion":2}`},
		{"PUT", path, `{"name":"Changed","kind":"flow","scope":{"kind":"epic","Kind":"all"},"expectedVersion":2}`},
		{"POST", base + "/columns", `{"name":"New","category":"active","wipLimit":3,"WipLimit":2,"expectedWorkflowVersion":1}`},
		{"POST", movePath(card), fmt.Sprintf(`{"columnId":"%s","boardId":"%s","expectedBoardVersion":1,"expectedPositionVersion":1,"lane":{"field":"assigneeId","expected":"%s","value":null,"Value":"%s"}}`, b.Columns[1].Id, b.Id, s.admin.id, s.admin.id)},
	} {
		expect(t, s.send(s.admin, tc.method, tc.path, "ambiguous", json.RawMessage(tc.body)), 400)
	}
	if after := viewCards(t, s, b.Id); !reflect.DeepEqual(before, after) {
		t.Fatal("malformed input changed board, revision, columns or issues")
	}
	s.assertWorkflow(t, `SELECT (SELECT count(*) FROM audit_log WHERE project_id=$1 AND action<>'project.create')=2
		AND EXISTS (SELECT FROM boards WHERE project_id=$1 AND id=$2 AND name='Updated' AND version=2)
		AND NOT EXISTS (SELECT FROM idempotency_keys WHERE key='ambiguous')`, b.Project.Id, extra.Id)
}
