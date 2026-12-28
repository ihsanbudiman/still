package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAgentsUpgradeAndDowngrade(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if _, err := migrator.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships;
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,assignee_id,rank)
		SELECT p.workspace_id,p.id,1,'Existing',c.id,p.lead_id,p.lead_id,100 FROM projects p JOIN columns c ON c.project_id=p.id;`); err != nil {
		t.Fatal(err)
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	const kept = `SELECT count(*)=1 AND bool_and(u.email='owner@example.test' AND i.assignee_id=u.id) FROM users u JOIN issues i ON i.reporter_id=u.id`
	if _, err := migrator.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	check(kept)
	check(`SELECT u.kind='person' AND u.avatar_color IS NULL AND i.delegate_id IS NULL FROM users u,issues i`)
	// Nothing used yet: the schema can go back and forth.
	if _, err := migrator.DownTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	check(kept)
	if _, err := migrator.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9')`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.DownTo(ctx, 12); err == nil || !strings.Contains(err.Error(), "pre-upgrade backup") {
		t.Fatalf("a downgrade dropped an agent: %v", err)
	}
	check(`SELECT count(*)=1 FROM users WHERE kind='agent'`)
}

func TestAgentRunnerUpgradeKeepsSessions(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if _, err := migrator.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE u.kind WHEN 'agent' THEN 'member' ELSE 'admin' END FROM workspaces w,users u;
		INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,key_name,max_minutes,max_cost_cents,created_by)
		SELECT a.user_id,a.workspace_id,'claude-code','anthropic','m','KEY',60,500,p.user_id FROM memberships a,memberships p WHERE a.role='member' AND p.role='admin';
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,1,'Existing',c.id,p.lead_id,100 FROM projects p JOIN columns c ON c.project_id=p.id;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings)
		SELECT i.workspace_id,i.project_id,i.id,a.id,i.reporter_id,'{}' FROM issues i,agent_profiles a;`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	var ready bool
	if err := pool.QueryRow(ctx, `SELECT leases=0 AND leased_until IS NULL AND due_at<=now() AND state='queued' FROM agent_sessions`).Scan(&ready); err != nil || !ready {
		t.Fatal("a session that was waiting cannot be claimed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE agent_sessions SET repository_id=1`); err == nil {
		t.Fatal("saved a repository without its commit")
	}
	if _, err := migrator.DownTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*)=1 FROM agent_sessions`).Scan(&ready); err != nil || !ready {
		t.Fatal("the downgrade lost a session", err)
	}
}

func TestAgentWaitingUpgrade(t *testing.T) { nullableColumn(t, 15, "waiting_since") }

func TestAgentCreateUpgrade(t *testing.T) { nullableColumn(t, 16, "create_requested_at") }

func TestAgentProvidersUpgrade(t *testing.T) {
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
	if _, err := migrator.UpTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	exec(`
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE u.kind WHEN 'agent' THEN 'member' ELSE 'admin' END FROM workspaces w,users u;
		INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,key_name,max_minutes,max_cost_cents,created_by)
		SELECT a.user_id,a.workspace_id,'pi','coralbricks','deepseek-v4.1-flash-abliterated-value','CORALBRICKS_KEY',60,500,p.user_id FROM memberships a,memberships p WHERE a.role='member' AND p.role='admin';
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'WR','Sample',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Existing',c.id,p.lead_id,n*100 FROM projects p JOIN columns c ON c.project_id=p.id,generate_series(1,3) n;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,state,finished_at,settings)
		SELECT i.workspace_id,i.project_id,i.id,a.id,i.reporter_id,CASE i.number WHEN 2 THEN 'done' ELSE 'queued' END,CASE i.number WHEN 2 THEN now() END,
			jsonb_build_object('tool',a.tool,'model',a.model,'provider',CASE i.number WHEN 3 THEN 'openai' ELSE a.provider END) FROM issues i,agent_profiles a;`)
	if _, err := migrator.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	const endpoint = `(SELECT settings->'endpoint' FROM agent_sessions s JOIN issues i ON i.id=s.issue_id WHERE i.number=`
	// The agent keeps its provider, and a waiting session can still run.
	check(`SELECT count(*)=1 FROM agent_profiles a JOIN agent_providers p ON p.workspace_id=a.workspace_id AND p.id=a.provider AND p.models @> jsonb_build_array(jsonb_build_object('id',a.model))`)
	check(`SELECT e->>'baseUrl'='https://inference.coralbricks.ai/v1' AND e->>'protocol'='openai-completions' AND e->>'name'='Coralbricks'
		AND e->'model'->>'id'='deepseek-v4.1-flash-abliterated-value' AND (e->'model'->>'inputPrice')::numeric=0.0938 FROM ` + endpoint + `1) AS t(e)`)
	check(`SELECT ` + endpoint + `2) IS NULL AND ` + endpoint + `3) IS NULL`)
	check(`SELECT bool_and((m->>'inputPrice')::numeric>0 AND (m->>'outputPrice')::numeric>0) FROM agent_providers,jsonb_array_elements(models) m`)
	exec(`INSERT INTO workspaces(name) VALUES ('New')`)
	check(`SELECT count(*)=6 AND count(DISTINCT workspace_id)=2 FROM agent_providers`)

	if _, err := migrator.DownTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=3 AND NOT bool_or(settings ? 'endpoint') FROM agent_sessions`)
	exec(`INSERT INTO workspaces(name) VALUES ('Without the trigger')`)
	if _, err := migrator.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE agent_providers SET version=2 WHERE id='coralbricks'`)
	if _, err := migrator.DownTo(ctx, 16); err == nil || !strings.Contains(err.Error(), "pre-upgrade backup") {
		t.Fatalf("a downgrade dropped a changed provider: %v", err)
	}
}

// nullableColumn checks that a version adds this column to agent_sessions, and
// that it can go back and forth.
func nullableColumn(t *testing.T, version int64, column string) {
	t.Helper()
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	columns := func(want int) {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='agent_sessions' AND column_name=$1 AND is_nullable='YES'`, column).Scan(&n); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	for _, step := range []struct {
		version int64
		columns int
	}{{version - 1, 0}, {version, 1}} {
		if _, err := migrator.UpTo(ctx, step.version); err != nil {
			t.Fatal(err)
		}
		columns(step.columns)
	}
	if _, err := migrator.DownTo(ctx, version-1); err != nil {
		t.Fatal(err)
	}
	columns(0)
	if _, err := migrator.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	columns(1)
}
