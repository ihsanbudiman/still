package db_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/richtext"
	"still/internal/testdb"
)

func TestLargeDocumentUpgrade(t *testing.T) {
	if os.Getenv("STILL_RUN_LOAD_TESTS") != "1" {
		t.Skip("run make test-scale to measure the document backfill")
	}
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	provider, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err = provider.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
        INSERT INTO workspaces(name) VALUES ('Scale');
        INSERT INTO users(name,email,password_hash) VALUES ('Sample','sample@test.invalid','unused');
        INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
        INSERT INTO projects(workspace_id,key,name,lead_id,next_issue_no)
            SELECT workspace_id,'LH','Document population',user_id,10001 FROM memberships;
        INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'To do','todo','#555555' FROM projects;
    `); err != nil {
		t.Fatal(err)
	}
	// Measure a populated upgrade separately from new-document write costs.
	text := strings.Repeat("a\n", 10000)
	body, err := json.Marshal(richtext.Plain(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,body_version,description,body)
        SELECT p.workspace_id,p.id,n,'Card '||n,c.id,p.lead_id,n*100,7,
            CASE WHEN n<=200 THEN $1 ELSE '' END,
            CASE WHEN n<=200 THEN $2::jsonb ELSE '{"type":"doc","content":[{"type":"paragraph"}]}'::jsonb END
        FROM projects p JOIN columns c ON c.project_id=p.id CROSS JOIN generate_series(1,10000) n`, text, body); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err = provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	var matches bool
	var size int64
	if err = pool.QueryRow(ctx, `SELECT count(*)=10000 AND bool_and(d.body=i.body AND d.body_version=i.body_version AND d.description=i.description),
        pg_total_relation_size('issue_documents') FROM issues i JOIN issue_documents d ON (d.project_id,d.issue_id)=(i.project_id,i.id)`).Scan(&matches, &size); err != nil || !matches {
		t.Fatalf("backfill lost a document: %v", err)
	}
	t.Logf("10,000-issue upgrade including 200 maximum multiline documents: %s, storage including indexes %d bytes", elapsed, size)
}
