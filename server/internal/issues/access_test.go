package issues_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"still/internal/api"
)

func TestAccessAndRevokedReplays(t *testing.T) {
	s := setup(t)
	admin := s.admin
	viewer := s.person(t, admin.workspace, "viewer")
	member := s.person(t, admin.workspace, "member")
	otherAdmin := s.person(t, admin.workspace, "admin")
	outsider := s.person(t, "", "admin")
	inactive := s.person(t, admin.workspace, "member")
	s.exec(t, "UPDATE memberships SET active=false WHERE user_id=$1", inactive.id)

	project := api.CreateProjectInput{Key: "PR", Name: "Test", Visibility: api.Private, LeadId: viewer.id}
	for _, a := range []account{member, viewer} {
		expect(t, s.request(a, "/projects", "PR", project), 403)
	}
	for _, a := range []account{inactive, {}} {
		expect(t, s.request(a, "/projects", "PR", project), 401)
		expect(t, s.request(a, "/projects", "", nil), 401)
	}
	for _, lead := range []account{inactive, outsider} {
		bad := project
		bad.LeadId = lead.id
		expect(t, s.request(admin, "/projects", "PR", bad), 404)
	}

	b := s.project(t, "PR", viewer, api.Private)
	if len(b.People) != 2 || b.Project.Lead.Id != viewer.id {
		t.Fatal("expected only creator and lead as eligible assignees")
	}
	card := s.card(t, b, "private", 0)
	const path = "/projects/PR/issues"
	in := api.CreateIssueInput{Title: "Private issue", ColumnId: card.ColumnId}
	move := api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: 1}
	for _, a := range []account{admin, viewer, member, otherAdmin, outsider} {
		read, write, want := 404, 404, 0
		switch a {
		case admin:
			read, write, want = 200, 201, 1
		case viewer:
			read, write, want = 200, 403, 1
		}
		list := decode[[]api.Project](t, s.request(a, "/projects", "", nil), 200)
		if list == nil || len(list) != want {
			t.Fatalf("project exposure: %+v", list)
		}
		for _, route := range []string{"/projects/PR", boardPath(b.Project), path, path + "/1"} {
			expect(t, s.request(a, route, "", nil), read)
		}
		expect(t, s.request(a, path, "create", in), write)
		if a != admin {
			expect(t, s.request(a, movePath(card), "move", move), write)
		}
	}

	for _, a := range []account{member, otherAdmin, outsider, inactive} {
		bad := in
		bad.AssigneeId = &a.id
		expect(t, s.request(admin, path, "wrong-assignee", bad), 404)
	}
	// A private-project lead has only their workspace role. A grant can
	// make a member eligible, and removing it also denies stored responses.
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", member.workspace, b.Project.Id, member.id)
	expect(t, s.request(member, path, "create", in), 201) // same key, different actor
	expect(t, s.request(member, movePath(card), "move", move), 200)
	s.exec(t, "UPDATE memberships SET role='viewer' WHERE user_id=$1", member.id)
	expect(t, s.request(member, path, "create", in), 403)
	expect(t, s.request(member, movePath(card), "move", move), 403)
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id<>$2", b.Project.Id, viewer.id)
	expect(t, s.request(member, movePath(card), "move", move), 404)
	expect(t, s.request(admin, path, "create", in), 404)
	expect(t, s.request(admin, "/projects", "PR", project), 404)
	expect(t, s.request(admin, boardPath(b.Project), "", nil), 404)
	s.counts(t, b.Project.Id, 3, 1)
}

func TestRetryBoundToWorkspaceEvenForSameUser(t *testing.T) {
	s := setup(t)
	first := s.project(t, "WS", s.admin, api.Private)
	other := s.person(t, "", "admin")
	// Rebind this synthetic session to a second membership of the same
	// user and repeat an identical request, including key and lead ID.
	s.exec(t, "INSERT INTO memberships(workspace_id, user_id, role) VALUES ($1,$2,'admin')", other.workspace, s.admin.id)
	s.exec(t, "UPDATE sessions SET workspace_id=$1 WHERE user_id=$2", other.workspace, s.admin.id)
	second := s.project(t, "WS", s.admin, api.Private)
	if first.Project.Id == second.Project.Id {
		t.Fatal("replayed another workspace's response")
	}
	expect(t, s.request(s.admin, boardPath(first.Project), "", nil), 404)
	s.counts(t, first.Project.Id, 0, 0)
	s.counts(t, second.Project.Id, 0, 0)
}

func TestWorkspaceAndProjectIsolation(t *testing.T) {
	s := setup(t)
	member := s.person(t, s.admin.workspace, "member")
	viewer := s.person(t, s.admin.workspace, "viewer")
	outsider := s.person(t, "", "admin")
	b := s.project(t, "AA", s.admin, api.Workspace)
	other := s.project(t, "BB", s.admin, api.Workspace)
	foreign := &site{db: s.db, mux: s.mux, admin: outsider}
	cross := foreign.project(t, "AA", outsider, api.Workspace)
	const path = "/projects/AA/issues"
	in := api.CreateIssueInput{Title: "Shared", ColumnId: b.Columns[0].Id, AssigneeId: &member.id}
	expect(t, s.request(viewer, path, "create", in), 403)
	card := decode[api.Issue](t, s.request(member, path, "create", in), 201)
	expect(t, s.request(viewer, path+"/1", "", nil), 200)
	expect(t, s.request(outsider, path+"/1", "", nil), 404)
	expect(t, s.request(outsider, boardPath(b.Project), "", nil), 404)
	move := api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: 1}
	expect(t, s.request(viewer, movePath(card), "try", move), 403)
	expect(t, s.request(outsider, movePath(card), "try", move), 404)
	private := s.project(t, "CC", s.admin, api.Private)
	missing := "00000000-0000-0000-0000-000000000000"
	version := int64(1)
	unknown := s.request(member, movePath(card), "bad", api.MoveIssueInput{
		ColumnId: card.ColumnId, ExpectedPositionVersion: 1, BeforeId: &missing, BeforePositionVersion: &version,
	})
	expect(t, unknown, 404)
	for _, f := range []api.Issue{s.card(t, other, "other", 0), foreign.card(t, cross, "cross", 0), s.card(t, private, "private", 0)} {
		bad := in
		bad.ColumnId = f.ColumnId
		expect(t, s.request(member, path, "bad", bad), 404)
		wrong := move
		wrong.ColumnId = f.ColumnId
		if got := s.request(member, movePath(card), "bad", wrong); got != unknown {
			t.Fatalf("out-of-project column differed from unknown reference: %+v", got)
		}
		wrong.ColumnId, wrong.BeforeId, wrong.BeforePositionVersion = card.ColumnId, &f.Id, &f.PositionVersion
		if got := s.request(member, movePath(card), "bad", wrong); got != unknown {
			t.Fatalf("out-of-project anchor differed from unknown reference: %+v", got)
		}
	}
	expect(t, s.request(member, movePath(card), "try", move), 200)
	s.counts(t, b.Project.Id, 1, 1)
}

func TestDeniedWritesDoNotQueueBehindProjectLock(t *testing.T) {
	s := setup(t)
	viewer := s.person(t, s.admin.workspace, "viewer")
	member := s.person(t, s.admin.workspace, "member")
	b := s.project(t, "PR", viewer, api.Private)
	card := s.card(t, b, "private", 0)
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "SELECT id FROM projects WHERE id=$1 FOR NO KEY UPDATE", b.Project.Id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		account account
		status  int
	}{{member, 404}, {viewer, 403}} {
		reqs := make(chan response, 2)
		go func() {
			defer close(reqs)
			reqs <- s.request(tc.account, "/projects/PR/issues", "denied-create", api.CreateIssueInput{Title: "new", ColumnId: card.ColumnId})
			reqs <- s.request(tc.account, movePath(card), "denied-move", api.MoveIssueInput{ExpectedPositionVersion: 1, ColumnId: b.Columns[1].Id})
		}()
		for range 2 {
			select {
			case result := <-reqs:
				expect(t, result, tc.status)
			case <-time.After(2 * time.Second):
				_ = tx.Rollback(t.Context())
				for range reqs {
				}
				t.Fatal("denied write queued behind the project lock")
			}
		}
	}
	s.counts(t, b.Project.Id, 1, 0)
}

func TestNullMoveAnchorDoesNotAppend(t *testing.T) {
	s := setup(t)
	b := s.project(t, "MV", s.admin, api.Workspace)
	card := s.card(t, b, "first", 0)
	for _, fields := range []string{`"beforeId":null`, `"beforePositionVersion":null`, `"beforeId":null,"beforePositionVersion":null`, `"BeforeID":null`} {
		body := json.RawMessage(fmt.Sprintf(`{"columnId":%q,"expectedPositionVersion":1,%s}`, b.Columns[1].Id, fields))
		expect(t, s.request(s.admin, movePath(card), "not-a-move", body), 400)
	}
	s.counts(t, b.Project.Id, 1, 0)
}

func TestWriteRechecksGrantAfterLockWait(t *testing.T) {
	s := setup(t)
	member := s.person(t, s.admin.workspace, "member")
	b := s.project(t, "RW", member, api.Private)
	card := s.card(t, b, "first", 0)
	ctx := t.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id=$1 FOR NO KEY UPDATE", b.Project.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, member.id); err != nil {
		t.Fatal(err)
	}
	result := make(chan response, 1)
	go func() {
		result <- s.request(member, movePath(card), "race", api.MoveIssueInput{ColumnId: b.Columns[1].Id, ExpectedPositionVersion: 1})
	}()
	// Wait for the lock request itself, not an assumed scheduling delay.
	deadline := time.Now().Add(4 * time.Second)
	for {
		var waiting bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks l WHERE NOT l.granted
			AND pg_backend_pid() = ANY(pg_blocking_pids(l.pid)))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("move did not wait for the project lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, <-result, 404)
	s.counts(t, b.Project.Id, 1, 0)
}
