package db_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAgentAutoPickupUpgradeAndDowngrade(t *testing.T) {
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

	if _, err := migrator.UpTo(ctx, 21); err != nil {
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
		SELECT id,c.name,c.category,'#000000',c.position FROM projects,(VALUES ('To do','todo',0),('Ready','todo',1),('Doing','active',2),('Done','done',3)) c(name,category,position);`)

	if _, err := migrator.UpTo(ctx, 22); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=0 FROM project_agent_auto_pickup`)
	check(`SELECT count(*)=2 FROM pg_indexes WHERE schemaname=current_schema() AND indexname IN ('project_agent_auto_pickup_enabled','agent_sessions_project_unfinished')`)

	const insert = `INSERT INTO project_agent_auto_pickup(project_id,workspace_id,enabled,agent_id,column_id,enabled_by) `
	refuse(insert + `SELECT p.id,p.workspace_id,true,NULL,c.id,p.lead_id FROM projects p JOIN columns c ON c.project_id=p.id AND c.name='Ready'`)
	refuse(insert + `SELECT p.id,p.workspace_id,true,a.id,NULL,p.lead_id FROM projects p,agent_profiles a`)
	// An agent cannot be the person behind it, and neither can it take over.
	refuse(insert + `SELECT p.id,p.workspace_id,false,NULL,NULL,a.id FROM projects p,agent_profiles a`)
	exec(insert + `SELECT p.id,p.workspace_id,true,a.id,c.id,p.lead_id FROM agent_profiles a,projects p JOIN columns c ON c.project_id=p.id AND c.name='Ready'`)
	check(`SELECT max_concurrent=1 AND blocker_mode='done_column' AND enabled FROM project_agent_auto_pickup`)
	refuse(`UPDATE project_agent_auto_pickup SET enabled_by=agent_id`)
	refuse(`UPDATE project_agent_auto_pickup SET max_concurrent=0`)
	refuse(`UPDATE project_agent_auto_pickup SET max_concurrent=6`)
	refuse(`UPDATE project_agent_auto_pickup SET blocker_mode='merged'`)
	refuse(`UPDATE project_agent_auto_pickup SET column_id=gen_random_uuid()`)

	// Changes that keep the column usable leave the settings alone.
	exec(`UPDATE columns SET category='active' WHERE name='Ready'; UPDATE columns SET category='done' WHERE name='Doing'; DELETE FROM columns WHERE name='To do'`)
	check(`SELECT enabled AND column_id IS NOT NULL FROM project_agent_auto_pickup`)
	exec(`UPDATE columns SET category='done' WHERE name='Ready'`)
	check(`SELECT NOT enabled AND column_id IS NULL AND agent_id IS NOT NULL FROM project_agent_auto_pickup`)
	exec(`UPDATE columns SET category='todo' WHERE name='Ready';
		UPDATE project_agent_auto_pickup SET enabled=true,column_id=(SELECT id FROM columns WHERE name='Ready')`)
	exec(`DELETE FROM columns WHERE name='Ready'`)
	check(`SELECT NOT enabled AND column_id IS NULL FROM project_agent_auto_pickup`)

	// The settings go with their project.
	exec(`DELETE FROM columns; DELETE FROM projects`)
	check(`SELECT count(*)=0 FROM project_agent_auto_pickup`)

	if _, err := migrator.DownTo(ctx, 21); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('project_agent_auto_pickup') IS NULL AND to_regclass('agent_sessions_project_unfinished') IS NULL`)
	check(`SELECT count(*)=0 FROM pg_proc WHERE pronamespace=current_schema()::regnamespace AND proname IN ('reject_agent_auto_pickup','release_auto_pickup_column')`)
	exec(`INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		UPDATE columns SET category='done'; DELETE FROM columns`)
	if _, err := migrator.UpTo(ctx, 22); err != nil {
		t.Fatal(err)
	}
	check(`SELECT to_regclass('project_agent_auto_pickup') IS NOT NULL`)
}
