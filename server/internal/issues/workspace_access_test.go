package issues_test

import (
	"testing"
	"time"

	"still/internal/api"
)

func TestWorkspaceRevocationWhileWaitingForWriteOrReplay(t *testing.T) {
	for _, replay := range []bool{false, true} {
		name := "create"
		if replay {
			name = "replay"
		}
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			a := s.person(t, s.admin.workspace, "member")
			board := s.project(t, "WA", s.admin, api.Workspace)
			create := func() response {
				return s.request(a, "/projects/WA/issues", "attempt", api.CreateIssueInput{Title: "Queued", ColumnId: board.Columns[0].Id})
			}
			committed := 0
			if replay {
				expect(t, create(), 201)
				committed = 1
			}
			ctx := t.Context()
			tx, err := s.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, "SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE", a.workspace); err != nil {
				t.Fatal(err)
			}
			result := make(chan response, 1)
			go func() { result <- create() }()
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
				select {
				case got := <-result:
					t.Fatalf("write bypassed the workspace transaction (status %d)", got.status)
				case <-time.After(10 * time.Millisecond):
				}
				if time.Now().After(deadline) {
					t.Fatal("write did not wait for the outstanding policy change")
				}
			}
			if _, err := tx.Exec(ctx, "UPDATE memberships SET auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2", a.workspace, a.id); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			expect(t, <-result, 401)
			expect(t, s.request(a, "/projects/WA", "", nil), 401)
			s.assertWorkflow(t, `SELECT (SELECT count(*) FROM issues)=$1 AND (SELECT count(*) FROM issue_history)=$1
                AND (SELECT count(*) FROM idempotency_keys WHERE key='attempt')=$1`, committed)
		})
	}
}

func TestProjectCreationAuditIsAtomicAndUnique(t *testing.T) {
	s := setup(t)
	in := api.CreateProjectInput{Key: "HI", Name: "Example", LeadId: s.admin.id, Visibility: api.Private}
	post := func() response { return s.request(s.admin, "/projects", "add-project", in) }
	s.exec(t, `ALTER TABLE audit_log ADD CONSTRAINT fail_project CHECK(action<>'project.create')`)
	expect(t, post(), 500)
	s.assertWorkflow(t, `SELECT NOT EXISTS (SELECT FROM projects) AND NOT EXISTS (SELECT FROM idempotency_keys)`)
	s.exec(t, `ALTER TABLE audit_log DROP CONSTRAINT fail_project`)
	first := post()
	p := decode[api.Project](t, first, 201)
	if again := post(); again != first {
		t.Fatal("the project creation receipt changed")
	}
	s.assertWorkflow(t, `SELECT count(*)=1 AND bool_and(workspace_id=$1 AND actor_id=$2 AND project_id=$3 AND
            action='project.create' AND subject='HI' AND detail='Example' AND after_state->>'visibility'='private')
        FROM audit_log`, s.admin.workspace, s.admin.id, p.Id)
}
