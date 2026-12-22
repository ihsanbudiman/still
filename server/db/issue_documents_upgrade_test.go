package db_test

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestIssueDocumentsUpgrade(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	provider, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, q).Scan(&ok); err != nil || !ok {
			t.Fatalf("failed migration invariant: %v\n%s", err, q)
		}
	}
	if _, err := provider.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	// A legacy state can lack a version, lack a body, or have its own body
	// even for the same version as the issue. None may be inferred or replaced.
	exec(`
		INSERT INTO workspaces(name) VALUES ('Example');
		INSERT INTO users(name,email,password_hash) VALUES ('Member','member@test.invalid','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
		INSERT INTO projects(workspace_id,key,name,lead_id,next_issue_no)
			SELECT workspace_id,k,k,user_id,3 FROM memberships CROSS JOIN (VALUES ('AA'),('BB')) p(k);
		INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'Ready','todo','#555555' FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,body_version,body,description,deleted_at)
			SELECT p.workspace_id,p.id,n,p.key||'-'||n,c.id,p.lead_id,n*100,7,
				jsonb_build_object('text',p.key||'-'||n),p.key||'-'||n,CASE WHEN n=2 THEN now() END
			FROM projects p JOIN columns c ON c.project_id=p.id CROSS JOIN generate_series(1,2) n;
		INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state)
			SELECT workspace_id,project_id,id,reporter_id,'legacy',action,title,title,before_state,after_state
			FROM issues CROSS JOIN (VALUES
				('create',NULL::jsonb,'{"description":"original"}'::jsonb),
				('body','{"body_version":6,"body":{"text":"earlier"}}','{"body_version":7,"body":{"text":"embedded"}}'),
				('move','{"body_version":7}','{"body_version":7,"rank":100}')
			) h(action,before_state,after_state) WHERE title='AA-1';
		CREATE TABLE original_history AS SELECT * FROM issue_history;`)
	const legacy = `SELECT (SELECT count(*) FROM issue_history WHERE source='legacy')=3
		AND NOT EXISTS (SELECT * FROM original_history EXCEPT SELECT * FROM issue_history)
		AND NOT EXISTS (SELECT * FROM original_history EXCEPT SELECT * FROM issue_history_full)`
	const backfilled = `SELECT (SELECT count(*) FROM issue_documents)=4 AND count(*)=4 AND count(i.deleted_at)=2
		AND bool_and(d.body_version=7 AND d.body=i.body AND d.description=i.description AND d.body->>'text'=i.title)
		FROM issues i JOIN issue_documents d ON d.project_id=i.project_id AND d.issue_id=i.id AND d.body_version=i.body_version`
	if _, err := provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	check(legacy)
	check(backfilled)
	// An unused upgrade must still be reversible on a populated installation.
	if _, err := provider.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('issue_documents') IS NULL AND to_regclass('issue_history_full') IS NULL
		AND NOT EXISTS (SELECT * FROM original_history EXCEPT SELECT * FROM issue_history)`)
	if _, err := provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct{ code, query string }{
		"foreign project": {"23503", `INSERT INTO issue_documents SELECT p.id,i.id,8,i.body,i.description FROM projects p,issues i WHERE p.id<>i.project_id`},
		"invalid version": {"23514", `INSERT INTO issue_documents SELECT project_id,id,0,body,description FROM issues`},
		"duplicate":       {"23505", `INSERT INTO issue_documents SELECT * FROM issue_documents`},
		"overwrite":       {"P0001", `UPDATE issue_documents SET body='{}'`},
		"delete":          {"P0001", `DELETE FROM issue_documents`},
		"truncate":        {"P0001", `TRUNCATE issue_documents`},
		"same version":    {"P0001", `UPDATE issues SET body='{}' WHERE title='AA-1'`},
		"plain text":      {"P0001", `UPDATE issues SET description='new' WHERE title='AA-1'`},
		"regression":      {"P0001", `UPDATE issues SET body_version=6 WHERE title='AA-1'`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.query)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
				t.Errorf("want SQLSTATE %s, got %v", tc.code, err)
			}
		})
	}
	exec(`UPDATE issues SET priority='high'; UPDATE issues SET body=body;`)
	exec(`BEGIN; UPDATE issues SET body_version=8,body='{"text":"aborted"}' WHERE title='AA-1'; ROLLBACK;`)
	check(backfilled)

	exec(`INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,body)
			SELECT workspace_id,project_id,3,'AA-3',column_id,reporter_id,300,'{"text":"new"}' FROM issues WHERE title='AA-1';
		UPDATE issues SET body_version=8,body='{"text":"revised"}',description='revised' WHERE title='AA-1';
		INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state)
			SELECT workspace_id,project_id,id,reporter_id,'compact',action,title,title,before_state,after_state
			FROM issues JOIN (VALUES
				('AA-3','create',NULL::jsonb,'{"_body_ref":true,"body_version":1}'::jsonb),
				('AA-1','body','{"_body_ref":true,"body_version":7,"labels":["Z","A"]}',
					'{"_body_ref":true,"body_version":8}')
			) h(issue_key,action,before_state,after_state) ON h.issue_key=issues.title;
		UPDATE issues SET body_version=body_version+1,body='{"text":"later"}',description='later' WHERE title IN ('AA-1','AA-3');`)
	var pgErr *pgconn.PgError
	if _, err := provider.Down(ctx); !errors.As(err, &pgErr) || pgErr.Code != "P0001" {
		t.Fatalf("expected compact history to prevent downgrade, got %v", err)
	}
	check(legacy)
	check(`SELECT count(*)=2 AND bool_and((CASE action
		WHEN 'create' THEN before_state IS NULL AND after_state='{"body_version":1,"body":{"text":"new"},"description":""}'::jsonb
		WHEN 'body' THEN before_state='{"body_version":7,"labels":["Z","A"],"body":{"text":"AA-1"},"description":"AA-1"}'::jsonb
			AND after_state='{"body_version":8,"description":"revised","body":{"text":"revised"}}'::jsonb END) IS TRUE)
		FROM issue_history_full WHERE source='compact'`)
}
