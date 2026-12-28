package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestProjectAgentInstructionsUpgradeAndDowngrade(t *testing.T) {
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
	if _, err := migrator.UpTo(ctx, 19); err != nil {
		t.Fatal(err)
	}
	// Issue 1 is queued without code. 2 works on a linked repository, 3 opened a
	// pull request there. 4 and 5 worked on repositories that are gone by now.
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
		SELECT p.workspace_id,p.id,n,'Issue '||n,c.id,p.lead_id,n*100 FROM projects p JOIN columns c ON c.project_id=p.id,generate_series(1,5) n;
		INSERT INTO github_connections(workspace_id) SELECT id FROM workspaces;
		INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		SELECT id,9001,7,'acme/app','https://github.example/acme/app','main' FROM workspaces;
		INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch) SELECT r.workspace_id,p.id,r.id,'develop' FROM github_repositories r,projects p;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state,repository_id,base_branch,base_commit,pull_url,finished_at)
		SELECT i.workspace_id,i.project_id,i.id,a.id,i.reporter_id,'{}',
			CASE i.number WHEN 1 THEN 'queued' WHEN 2 THEN 'working' ELSE 'done' END,
			CASE i.number WHEN 1 THEN NULL WHEN 4 THEN 8 WHEN 5 THEN 9 ELSE 9001 END,
			CASE WHEN i.number>1 THEN 'develop' END,CASE WHEN i.number>1 THEN repeat('a1',20) END,
			CASE i.number WHEN 3 THEN 'https://github.example/acme/app/pull/3' WHEN 4 THEN 'https://github.example/acme/gone/pull/4' END,
			CASE WHEN i.number>2 THEN now() END
		FROM issues i,agent_profiles a;`)

	const backfilled = `SELECT count(*)=4 AND bool_and(r.position=0 AND r.dir_name='.' AND r.base_branch='develop' AND r.base_commit=repeat('a1',20) AND r.notes=''
			AND r.repository_id=s.repository_id AND r.pull_url IS NOT DISTINCT FROM s.pull_url
			AND r.full_name=CASE i.number WHEN 4 THEN 'acme/gone' WHEN 5 THEN 'repository 9' ELSE 'acme/app' END)
		FROM agent_session_repositories r JOIN agent_sessions s ON s.project_id=r.project_id AND s.id=r.session_id JOIN issues i ON i.id=s.issue_id`
	if _, err := migrator.UpTo(ctx, 20); err != nil {
		t.Fatal(err)
	}
	check(backfilled)
	check(`SELECT agent_instructions='' AND agent_instructions_version=1 FROM projects`)
	check(`SELECT agent_notes='' AND base_branch='develop' FROM github_project_repositories`)
	exec(`UPDATE projects SET agent_instructions=repeat('🪶',10000)`)
	exec(`UPDATE github_project_repositories SET agent_notes=repeat('🪶',500)`)
	const second = `INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit)
		SELECT project_id,session_id,1,77,'acme/api',DIR,'main',base_commit FROM agent_session_repositories WHERE full_name='acme/gone'`
	for _, sql := range []string{
		`UPDATE projects SET agent_instructions=repeat('a',10001)`,
		`UPDATE projects SET agent_instructions_version=0`,
		`UPDATE github_project_repositories SET agent_notes=repeat('a',501)`,
		`UPDATE agent_session_repositories SET pull_url='http://github.example/p'`,
		`UPDATE agent_session_repositories SET base_commit='main'`,
		strings.ReplaceAll(second, "DIR", `'.'`),
		strings.ReplaceAll(second, "DIR", `'..'`),
		strings.ReplaceAll(second, "DIR", `'-api'`),
		strings.ReplaceAll(second, "DIR", `'a/b'`),
		strings.ReplaceAll(second, "DIR", `''`),
	} {
		refuse(sql)
	}
	exec(strings.ReplaceAll(second, "DIR", `'.github'`))

	// The version before cannot keep any of these three.
	for _, sql := range []string{
		`UPDATE projects SET agent_instructions=''`,
		`UPDATE github_project_repositories SET agent_notes=''`,
		`DELETE FROM agent_session_repositories WHERE position>0`,
	} {
		if _, err := migrator.DownTo(ctx, 19); err == nil || !strings.Contains(err.Error(), "pre-upgrade backup") {
			t.Fatalf("a downgrade dropped what it cannot keep: %v", err)
		}
		exec(sql)
	}
	if _, err := migrator.DownTo(ctx, 19); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=5 AND count(pull_url)=2 AND count(repository_id)=4 FROM agent_sessions`)
	check(`SELECT to_regclass('agent_session_repositories') IS NULL`)
	if _, err := migrator.UpTo(ctx, 20); err != nil {
		t.Fatal(err)
	}
	check(backfilled)
	// The rows go with their session.
	exec(`DELETE FROM agent_sessions`)
	check(`SELECT count(*)=0 FROM agent_session_repositories`)
}
