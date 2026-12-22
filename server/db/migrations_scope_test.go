package db_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"still/internal/testdb"
)

func TestProjectConstraints(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	_, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('AA'), ('BB');
		INSERT INTO users(name,email,password_hash) VALUES ('AA','a@test.invalid','unused'),('BB','b@test.invalid','unused');
		INSERT INTO memberships(workspace_id,user_id,role)
			SELECT w.id,u.id,'admin' FROM workspaces w JOIN users u USING(name);
		INSERT INTO projects(workspace_id,key,name,lead_id)
			SELECT w.id,w.name,w.name,m.user_id FROM workspaces w JOIN memberships m ON m.workspace_id=w.id;
		INSERT INTO boards(project_id,name,is_default) SELECT id,'Board',true FROM projects;
		INSERT INTO columns(project_id,position,name,category,color)
			SELECT id,n,'To do','todo','#000000' FROM projects CROSS JOIN generate_series(1,2) AS n;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
			SELECT p.workspace_id,p.id,c.position,p.name,c.id,p.lead_id,c.position*100
			FROM projects p JOIN columns c ON c.project_id=p.id;`)
	if err != nil {
		t.Fatal(err)
	}
	var initial bool
	if err := pool.QueryRow(ctx, `SELECT bool_and(next_issue_no=1 AND revision=1 AND position_version=1)
		FROM projects p JOIN issues i ON i.project_id=p.id`).Scan(&initial); err != nil || !initial {
		t.Fatal("counters must start at 1")
	}
	for name, tc := range map[string]struct{ code, query string }{
		"lead": {"23503", `UPDATE projects SET lead_id=(SELECT id FROM users WHERE name='BB') WHERE key='AA'`},
		"grant": {"23503", `INSERT INTO project_access(workspace_id,project_id,user_id)
			SELECT p.workspace_id,p.id,u.id FROM projects p,users u WHERE p.key='AA' AND u.name='BB'`},
		"assignee": {"23503", `UPDATE issues SET assignee_id=(SELECT id FROM users WHERE name='BB') WHERE title='AA'`},
		"reporter": {"23503", `UPDATE issues SET reporter_id=(SELECT id FROM users WHERE name='BB') WHERE title='AA'`},
		"column":   {"23503", `UPDATE issues SET column_id=(SELECT column_id FROM issues WHERE title='BB' AND number=1) WHERE title='AA'`},
		"session": {"23503", `INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
			SELECT decode(repeat('00',32),'hex'),p.workspace_id,u.id,now() FROM projects p,users u WHERE p.key='AA' AND u.name='BB'`},
		"replay": {"23503", `INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,project_id)
			SELECT a.workspace_id,a.lead_id,'key','test',b.id FROM projects a,projects b WHERE a.key='AA' AND b.key='BB'`},
		"board":               {"23505", `INSERT INTO boards(project_id,name,is_default) SELECT id,'Duplicate',true FROM projects`},
		"number":              {"23505", `UPDATE issues SET number=1 WHERE title='AA'`},
		"rank across columns": {"23505", `UPDATE issues SET rank=100 WHERE title='AA'`},
		"priority":            {"23514", `UPDATE issues SET priority='invalid'`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(t.Context(), tc.query)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
				t.Errorf("expected SQLSTATE %s, got %v", tc.code, err)
			}
		})
	}
	// Renumbering can temporarily duplicate a rank inside a transaction.
	if _, err := pool.Exec(ctx, `BEGIN;
		UPDATE issues SET rank=200 WHERE number=1;
		UPDATE issues SET rank=100 WHERE number=2;
		COMMIT;`); err != nil {
		t.Fatalf("rank uniqueness must be deferred: %v", err)
	}
}
