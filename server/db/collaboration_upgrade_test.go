package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestCollaborationUpgradeKeepsCommentAndReceiptScope(t *testing.T) {
	ctx := t.Context()
	pool := testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if _, err := migrator.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	exec := func(s string) {
		t.Helper()
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, q).Scan(&ok); err != nil || !ok {
			t.Fatalf("migration invariant: %s (%v)", q, err)
		}
	}
	exec(`
 INSERT INTO workspaces(name) VALUES ('Sample');
 INSERT INTO users(name,email,password_hash) VALUES ('Member','member@test.invalid','unused');
 INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'member' FROM workspaces w,users u;
 INSERT INTO projects(workspace_id,key,name,lead_id,revision,next_issue_no)
    SELECT workspace_id,k,k,user_id,11,3 FROM memberships CROSS JOIN (VALUES ('AA'),('BB')) v(k);
 INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'Ready','todo','#555555' FROM projects;
 INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
   SELECT p.workspace_id,p.id,n,p.key,c.id,p.lead_id,100*n
   FROM projects p JOIN columns c ON c.project_id=p.id CROSS JOIN generate_series(1,2) n;
 INSERT INTO comments(workspace_id,project_id,issue_id,author_id,body,version)
   SELECT workspace_id,project_id,id,reporter_id,'{"type":"doc","content":[{"type":"paragraph"}]}',4
   FROM issues WHERE number=1;
 INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,status,response,project_id)
   SELECT workspace_id,author_id,'old',decode(repeat('00',32),'hex'),201,jsonb_build_object('id',id),project_id FROM comments LIMIT 1;
 `)
	if _, err := migrator.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=2 AND bool_and(parent_id IS NULL AND doc_id IS NULL AND issue_id IS NOT NULL AND version=4 AND body->>'type'='doc') FROM comments`)
	check(`SELECT count(*)=1 FROM idempotency_keys k JOIN comments c ON c.project_id=k.project_id AND k.response->>'id'=c.id::text WHERE k.status=201 AND k.key='old'`)
	check(`SELECT bool_and(revision=11 AND next_issue_no=3) FROM projects`)
	check(`SELECT count(*)=8 AND bool_and(role<>'viewer') FROM role_permissions WHERE permission IN ('file.write','doc.write','worklog.write','link.write')`)
	for _, q := range []string{
		`INSERT INTO comments(workspace_id,project_id,issue_id,author_id,parent_id,body) SELECT i.workspace_id,i.project_id,i.id,i.reporter_id,c.id,'{}' FROM issues i JOIN comments c ON c.project_id=i.project_id WHERE i.number=2`,
		`INSERT INTO notifications(workspace_id,project_id,recipient_id,actor_id,issue_id,kind) SELECT workspace_id,project_id,reporter_id,reporter_id,id,'assignment' FROM issues`,
		`INSERT INTO issue_links(workspace_id,project_id,source_id,target_id,kind,created_by) SELECT a.workspace_id,a.project_id,a.id,b.id,'blocks',a.reporter_id FROM issues a JOIN issues b ON a.project_id<>b.project_id`,
		`INSERT INTO docs(workspace_id,project_id,title,created_by,updated_by) SELECT workspace_id,id,'Missing version',lead_id,lead_id FROM projects`,
	} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Fatalf("missing collaboration constraint for %s", q)
		}
	}
	exec(`INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,status,response) SELECT workspace_id,user_id,'personal',decode(repeat('00',32),'hex'),200,'{}' FROM memberships`)
	if _, err := migrator.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=2 AND bool_and(version=4) FROM comments`)
	check(`SELECT count(*)=1 AND bool_and(key='old') FROM idempotency_keys`)
	if _, err := migrator.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
}
