package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAgentMCPHandoffUpgradeAndDowngrade(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	refuse := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatalf("accepted %s", sql)
		}
	}

	if _, err := migrator.UpTo(ctx, 20); err != nil {
		t.Fatal(err)
	}
	exec(`
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE u.kind WHEN 'agent' THEN 'member' ELSE 'admin' END FROM workspaces w,users u;
		INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,max_minutes,max_cost_cents,created_by)
		SELECT a.user_id,a.workspace_id,'claude-code','anthropic','m',60,500,p.user_id FROM memberships a,memberships p WHERE a.role='member' AND p.role='admin';
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,1,'Issue 1',c.id,p.lead_id,100 FROM projects p JOIN columns c ON c.project_id=p.id;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state,repository_id,base_branch,base_commit)
		SELECT i.workspace_id,i.project_id,i.id,a.id,i.reporter_id,'{}','working',9001,'main',repeat('a1',20) FROM issues i,agent_profiles a;
		INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit)
		SELECT project_id,id,0,9001,'acme/app','.','main',repeat('a1',20) FROM agent_sessions;`)

	if _, err := migrator.UpTo(ctx, 21); err != nil {
		t.Fatal(err)
	}
	check(`SELECT branch IS NULL FROM agent_session_repositories`)
	exec(`UPDATE agent_session_repositories SET branch='WR-1-agent-12345678'`)
	refuse(`UPDATE agent_session_repositories SET branch=''`)
	refuse(`UPDATE agent_session_repositories SET branch=repeat('a',256)`)

	exec(`INSERT INTO agent_session_tokens(workspace_id,project_id,issue_id,session_id,user_id,hash,expires_at)
		SELECT workspace_id,project_id,issue_id,id,delegated_by,decode(repeat('11',32),'hex'),now()+interval '1 hour' FROM agent_sessions`)
	check(`SELECT count(*)=1 FROM agent_session_tokens`)
	// Duplicate hash and invalid hash length/expiry are rejected.
	refuse(`INSERT INTO agent_session_tokens(workspace_id,project_id,issue_id,session_id,user_id,hash,expires_at)
		SELECT workspace_id,project_id,issue_id,id,delegated_by,decode(repeat('11',32),'hex'),now()+interval '1 hour' FROM agent_sessions`)
	refuse(`INSERT INTO agent_session_tokens(workspace_id,project_id,issue_id,session_id,user_id,hash,expires_at)
		SELECT workspace_id,project_id,issue_id,id,delegated_by,decode('11','hex'),now()+interval '1 hour' FROM agent_sessions`)
	refuse(`INSERT INTO agent_session_tokens(workspace_id,project_id,issue_id,session_id,user_id,hash,expires_at)
		SELECT workspace_id,project_id,issue_id,id,delegated_by,decode(repeat('22',32),'hex'),now()-interval '1 minute' FROM agent_sessions`)

	// Deleting the session cascades to its tokens.
	exec(`DELETE FROM agent_sessions`)
	check(`SELECT count(*)=0 FROM agent_session_tokens`)

	// Downgrade and re-upgrade succeed cleanly.
	if _, err := migrator.DownTo(ctx, 20); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('agent_session_tokens') IS NULL`)
	if _, err := migrator.UpTo(ctx, 21); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('agent_session_tokens') IS NOT NULL`)
}
