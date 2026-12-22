package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/db"
	"still/internal/api"
	"still/internal/richtext"
	"still/internal/testdb"
)

func TestUpgradeFromFirstWorkflow(t *testing.T) {
	ctx := t.Context()
	pool := testdb.Unmigrated(t)
	conn := stdlib.OpenDBFromPool(pool)
	legacy, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
 INSERT INTO workspaces(name) VALUES ('Example');
 INSERT INTO users(name,email,password_hash) VALUES ('Test','member@test.invalid','unused');
 INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w, users u;
 INSERT INTO projects(workspace_id,key,name,lead_id,next_issue_no,revision)
   SELECT workspace_id,'AA','First',user_id,4,3 FROM memberships;
 INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'Ready','todo','#555555' FROM projects;
 INSERT INTO issues(workspace_id,project_id,number,title,description,column_id,reporter_id,rank)
   SELECT p.workspace_id,p.id,s.n,'Original',s.body,c.id,p.lead_id,65536*s.n
   FROM projects p JOIN columns c ON c.project_id=p.id
   CROSS JOIN (VALUES(1,E'One <&>\n\nTwo 🌱\n'),(2,''),(3,repeat(E'a\n',10000))) AS s(n,body);`); err != nil {
		t.Fatal(err)
	}
	schema, err := db.NewTestSchema(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	if err := schema.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err := pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(i.rank=65536*i.number AND i.position_version=1 AND i.body_version=1
 AND i.type='task' AND p.revision=3 AND p.next_issue_no=4 AND i.points IS NULL
 AND ((i.number=1 AND i.description=E'One <&>\n\nTwo 🌱\n'
 AND i.body='{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"One <&>"}]},{"type":"paragraph"},{"type":"paragraph","content":[{"type":"text","text":"Two 🌱"}]},{"type":"paragraph"}]}'::jsonb)
 OR (i.number=2 AND i.description='' AND i.body='{"type":"doc","content":[{"type":"paragraph"}]}'::jsonb)))
 FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.number IN (1,2)`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("original issues were not preserved: %v", err)
	}
	var description string
	var body api.RichText
	if err := pool.QueryRow(ctx, "SELECT description,body FROM issues WHERE number=3").Scan(&description, &body); err != nil {
		t.Fatal(err)
	}
	if got, err := richtext.Validate(body, 20000); err != nil || got != description || len(description) != 20000 {
		t.Fatalf("maximum multiline description not editable after upgrade: %v", err)
	}
}
