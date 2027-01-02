package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAgentReliabilityUpgradeAndDowngrade(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string, args ...any) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, sql, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	refuse := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err == nil {
			t.Fatalf("accepted %s", sql)
		}
	}

	if _, err := migrator.UpTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	exec(`
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE u.kind WHEN 'agent' THEN 'member' ELSE 'admin' END FROM workspaces w,users u;
		INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,key_name,max_minutes,max_cost_cents,created_by)
		SELECT a.user_id,a.workspace_id,'claude-code','anthropic','m','K',60,500,p.user_id FROM memberships a,memberships p WHERE a.role='member' AND p.role='admin';
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position)
		SELECT id,c.name,c.category,'#000000',c.position FROM projects,(VALUES ('To do','todo',0),('Done','done',1)) c(name,category,position);
		INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Issue '||n,'task',c.id,p.lead_id,n
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.name='To do', generate_series(1,2) n;`)

	// Seed failed sessions at v24: one blocked, one ordinary failure.
	exec(`
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,settings,finished_at,created_at)
		SELECT p.workspace_id,p.id,i.id,a.id,p.lead_id,'failed','{}',now()-interval '2 hours',now()-interval '3 hours'
		FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=1, agent_profiles a;
		INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT s.workspace_id,s.project_id,s.id,1,'error','Blocked: WR-2 must be finished first',s.delegated_by FROM agent_sessions s JOIN issues i ON i.id=s.issue_id AND i.number=1;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,settings,finished_at,created_at)
		SELECT p.workspace_id,p.id,i.id,a.id,p.lead_id,'failed','{}',now()-interval '1 hour',now()-interval '2 hours'
		FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=2, agent_profiles a;
		INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT s.workspace_id,s.project_id,s.id,1,'error','Tests failed.',s.delegated_by FROM agent_sessions s JOIN issues i ON i.id=s.issue_id AND i.number=2;`)

	if _, err := migrator.UpTo(ctx, 25); err != nil {
		t.Fatal(err)
	}
	check(`SELECT outcome='blocked' AND blocked_on='{}' FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=1`)
	check(`SELECT outcome IS NULL FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=2`)
	check(`SELECT agent_rearmed_at IS NULL FROM issues WHERE number=1`)
	refuse(`UPDATE agent_sessions SET outcome='other'`)
	exec(`UPDATE issues SET agent_rearmed_at=now() WHERE number=1`)
	check(`SELECT agent_rearmed_at IS NOT NULL FROM issues WHERE number=1`)

	if _, err := migrator.DownTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	check(`SELECT NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='agent_sessions' AND column_name IN ('outcome','blocked_on'))`)
	check(`SELECT NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='issues' AND column_name='agent_rearmed_at')`)

	if _, err := migrator.UpTo(ctx, 25); err != nil {
		t.Fatal(err)
	}
	check(`SELECT NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='agent_sessions' AND column_name='outcome') = false`)
}
