package access

import (
	"testing"

	"still/internal/testdb"
)

func TestAccessMatrix(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	var a, outsider Actor
	var shared, private, foreign string
	setup := func(actor *Actor, name string) {
		t.Helper()
		err := pool.QueryRow(ctx, `WITH w AS (INSERT INTO workspaces(name) VALUES ($1) RETURNING id),
			u AS (INSERT INTO users(name,email,password_hash) VALUES ($1,$1||'@test.invalid','unused') RETURNING id)
			INSERT INTO memberships(workspace_id,user_id,role)
			SELECT w.id,u.id,'admin' FROM w,u RETURNING workspace_id,user_id,role`, name).
			Scan(&actor.WorkspaceID, &actor.UserID, &actor.Role)
		if err != nil {
			t.Fatal(err)
		}
	}
	setup(&a, "local")
	setup(&outsider, "other")
	project := func(actor Actor, key, visibility string, id *string) {
		t.Helper()
		err := pool.QueryRow(ctx, `INSERT INTO projects(workspace_id, lead_id, key, name, visibility)
			VALUES ($1,$2,$3,'Project',$4) RETURNING id`, actor.WorkspaceID, actor.UserID, key, visibility).Scan(id)
		if err != nil {
			t.Fatal(err)
		}
	}
	project(a, "FOO", "workspace", &shared)
	project(a, "BAR", "private", &private)
	project(outsider, "FOO", "workspace", &foreign)
	for _, tc := range []struct {
		role          string
		config, write int
	}{{"admin", 0, 0}, {"member", 403, 0}, {"viewer", 403, 403}} {
		t.Run(tc.role, func(t *testing.T) {
			ctx := t.Context()
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := tx.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			// The actor remains a lead with a stale admin role. Neither is authoritative.
			exec("UPDATE memberships SET role=$1 WHERE user_id=$2", tc.role, a.UserID)
			check := func(project, permission string, want int) {
				t.Helper()
				status, err := Check(ctx, tx, a, project, permission)
				if err != nil || status != want {
					t.Errorf("%s: got %d (%v), want %d", permission, status, err, want)
				}
			}
			check("", "project.create", tc.config)
			check("", "workspace.admin", tc.config)
			check(shared, "project.read", 0)
			check(shared, "comment.write", 0)
			check(shared, "issue.write", tc.write)
			check(shared, "unknown", 403)
			check(foreign, "project.read", 404)
			check(foreign, "issue.write", 404)
			check(foreign, "comment.write", 404)
			check(private, "project.read", 404)
			check(private, "comment.write", 404)
			check(private, "issue.write", 404)
			exec("INSERT INTO project_access(workspace_id,project_id,user_id) VALUES($1,$2,$3)", a.WorkspaceID, private, a.UserID)
			check(private, "project.read", 0)
			check(private, "comment.write", 0)
			check(private, "issue.write", tc.write)
			exec("DELETE FROM project_access")
			check(private, "project.read", 404)
			check(private, "comment.write", 404)
			exec("UPDATE memberships SET active=false WHERE user_id=$1", a.UserID)
			check(shared, "project.read", 404)
		})
	}
	if _, err := Check(ctx, pool, a, "bad-uuid", "project.read"); err == nil {
		t.Fatal("expected database error")
	}
}
