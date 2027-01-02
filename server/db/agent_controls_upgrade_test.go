package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAgentControlsUpgradeAndDowngrade(t *testing.T) {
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

	if _, err := migrator.UpTo(ctx, 23); err != nil {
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
		SELECT id,c.name,c.category,'#000000',c.position FROM projects,(VALUES ('To do','todo',0),('Doing','active',1),('Done','done',2)) c(name,category,position);
		INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Issue '||n,'task',c.id,p.lead_id,n
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.name='To do', generate_series(1,3) n;`)

	// Seed finished sessions with different first activities at v23.
	exec(`
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,settings,finished_at,created_at)
		SELECT p.workspace_id,p.id,i.id,a.id,p.lead_id,'done','{}',now()-interval '3 hours',now()-interval '4 hours'
		FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=1, agent_profiles a;
		INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT s.workspace_id,s.project_id,s.id,1,'note','Auto-picked by Calvin.',s.delegated_by FROM agent_sessions s JOIN issues i ON i.id=s.issue_id AND i.number=1;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,settings,finished_at,created_at)
		SELECT p.workspace_id,p.id,i.id,a.id,p.lead_id,'done','{}',now()-interval '2 hours',now()-interval '3 hours'
		FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=2, agent_profiles a;
		INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT s.workspace_id,s.project_id,s.id,1,'note','Delegated to Calvin from a comment.',s.delegated_by FROM agent_sessions s JOIN issues i ON i.id=s.issue_id AND i.number=2;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,settings,finished_at,created_at)
		SELECT p.workspace_id,p.id,i.id,a.id,p.lead_id,'done','{}',now()-interval '1 hour',now()-interval '2 hours'
		FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=3, agent_profiles a;
		INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT s.workspace_id,s.project_id,s.id,1,'note','Delegated to Calvin.',s.delegated_by FROM agent_sessions s JOIN issues i ON i.id=s.issue_id AND i.number=3;
		INSERT INTO project_agent_auto_pickup(project_id,workspace_id,enabled,agent_id,column_id,enabled_by)
		SELECT p.id,p.workspace_id,true,a.id,c.id,p.lead_id
		FROM projects p JOIN columns c ON c.project_id=p.id AND c.name='To do', agent_profiles a;`)

	if _, err := migrator.UpTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	check(`SELECT origin='auto' FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=1`)
	check(`SELECT origin='comment' FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=2`)
	check(`SELECT origin='manual' FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=3`)
	check(`SELECT count(*)=1 FROM pg_indexes WHERE schemaname=current_schema() AND indexname='agent_sessions_project_created'`)
	check(`SELECT failure_limit=3 AND pickup_delay_seconds=0 AND scope_kind='all' AND NOT active_sprint_only
		AND failures_since IS NOT NULL AND last_error='' AND paused_at IS NULL FROM project_agent_auto_pickup`)
	refuse(`UPDATE project_agent_auto_pickup SET paused_reason='other'`)
	refuse(`UPDATE project_agent_auto_pickup SET failure_limit=0`)
	refuse(`UPDATE project_agent_auto_pickup SET failure_limit=11`)
	refuse(`UPDATE project_agent_auto_pickup SET daily_budget_cents=0`)
	refuse(`UPDATE project_agent_auto_pickup SET pickup_delay_seconds=-1`)
	refuse(`UPDATE project_agent_auto_pickup SET scope_kind='other'`)
	refuse(`UPDATE project_agent_auto_pickup SET scope_type='epic'`)
	exec(`UPDATE project_agent_auto_pickup SET paused_at=now(),paused_reason='manual'`)

	// Holds belong to a live issue and go away with it.
	exec(`INSERT INTO agent_issue_holds(workspace_id,project_id,issue_id,held_by)
		SELECT p.workspace_id,p.id,i.id,p.lead_id FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=1`)
	refuse(`INSERT INTO agent_issue_holds(workspace_id,project_id,issue_id)
		SELECT p.workspace_id,p.id,i.id FROM projects p JOIN issues i ON i.project_id=p.id AND i.number=1`)
	refuse(`INSERT INTO agent_issue_holds(workspace_id,project_id,issue_id)
		SELECT p.workspace_id,p.id,gen_random_uuid() FROM projects p`)
	check(`SELECT count(*)=1 FROM agent_issue_holds`)

	// Workspace pause upsert works even without a sandbox connection.
	exec(`INSERT INTO agent_settings(workspace_id,starts_paused_at,starts_paused_by)
		SELECT w.id,now(),u.id FROM workspaces w, users u WHERE u.name='Owner'
		ON CONFLICT (workspace_id) DO UPDATE SET starts_paused_at=excluded.starts_paused_at,starts_paused_by=excluded.starts_paused_by`)
	check(`SELECT starts_paused_at IS NOT NULL AND starts_paused_by IS NOT NULL AND provider IS NULL
		AND credentials_ciphertext IS NULL AND connected_by IS NULL FROM agent_settings`)
	exec(`INSERT INTO agent_settings(workspace_id,starts_paused_at,starts_paused_by)
		SELECT w.id,NULL,NULL FROM workspaces w
		ON CONFLICT (workspace_id) DO UPDATE SET starts_paused_at=NULL,starts_paused_by=NULL`)
	check(`SELECT starts_paused_at IS NULL AND starts_paused_by IS NULL FROM agent_settings`)

	if _, err := migrator.DownTo(ctx, 23); err != nil {
		t.Fatal(err)
	}
	check(`SELECT NOT enabled AND NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='project_agent_auto_pickup' AND column_name='paused_at') FROM project_agent_auto_pickup`)
	check(`SELECT to_regclass('agent_issue_holds') IS NULL AND to_regclass('agent_sessions_project_created') IS NULL`)
	check(`SELECT NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='agent_sessions' AND column_name IN ('origin','cycle','cancelled_before_start'))`)
	check(`SELECT NOT EXISTS(SELECT 1 FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='agent_settings' AND column_name IN ('starts_paused_at','starts_paused_by'))`)

	if _, err := migrator.UpTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('agent_issue_holds') IS NOT NULL`)
}
