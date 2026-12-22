package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"still/internal/testdb"
)

func TestM7KeepsExistingSessionsAndAuditHistory(t *testing.T) {
	ctx := t.Context()
	pool := testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if _, err := migrator.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
        INSERT INTO workspaces(name) VALUES ('Sample');
        INSERT INTO users(name,email,password_hash) VALUES ('Admin','admin@example.test','unused');
        INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w, users u;
        INSERT INTO projects(workspace_id,key,name,lead_id,revision,next_issue_no)
            SELECT workspace_id,'AA','Project',user_id,15,8 FROM memberships;
        INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
            SELECT decode(repeat('11',32),'hex'),workspace_id,user_id,now()+interval '1 hour' FROM memberships;
        INSERT INTO audit_log(workspace_id,project_id,actor_id,source,action,after_state)
            SELECT workspace_id,id,lead_id,'api','board.create','{"name":"Legacy"}' FROM projects;
    `); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := pool.QueryRow(ctx, `
        SELECT count(*)=1 AND bool_and(w.timezone='Asia/Jakarta' AND w.week_start='monday' AND NOT w.require_totp AND
            m.active AND m.auth_version=s.auth_version AND NOT s.second_factor AND p.revision=15 AND p.next_issue_no=8
            AND a.category='project' AND a.after_state->>'name'='Legacy' AND a.action='board.create')
        FROM workspaces w JOIN memberships m ON m.workspace_id=w.id JOIN sessions s USING(workspace_id,user_id)
        JOIN projects p ON p.workspace_id=w.id JOIN audit_log a ON a.project_id=p.id
    `).Scan(&ok); err != nil || !ok {
		t.Fatalf("membership, session or audit changed on upgrade: %v", err)
	}
	for _, stmt := range []string{"UPDATE audit_log SET subject='changed'", "DELETE FROM audit_log"} {
		if _, err := pool.Exec(ctx, stmt); err == nil {
			t.Fatal("prior activity was editable")
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO audit_log(workspace_id,actor_id,source,action,category,after_state)
         SELECT workspace_id,user_id,'api','workspace.updated','workspace','{}' FROM memberships`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Down(ctx); err == nil {
		t.Fatal("downgrade would delete workspace history")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*)=2 FROM audit_log`).Scan(&ok); err != nil || !ok {
		t.Fatal("failed downgrade lost activity")
	}
}
