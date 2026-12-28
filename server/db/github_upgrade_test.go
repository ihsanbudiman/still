package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestGithubProjectRepositoriesUpgradeAndDowngrade(t *testing.T) {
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
	if _, err := migrator.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	exec(`
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,k,k,user_id FROM memberships,unnest(ARRAY['ONE','TWO']) k;
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,1,'Existing',c.id,p.lead_id,100 FROM projects p JOIN columns c ON c.project_id=p.id;
		INSERT INTO github_connections(workspace_id) SELECT id FROM workspaces;
		INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch,project_id,base_branch,baselined_at,known_issues,synced_at,branches_etag)
		SELECT workspace_id,1,7,'acme/app','https://github.example/a','main',id,'develop','2026-01-02T03:04:05Z',4,now(),'etag' FROM projects WHERE key='ONE';
		INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		SELECT id,2,7,'acme/unlinked','https://github.example/u','main' FROM workspaces;`)
	// Code that names both projects.
	const code = `
		INSERT INTO github_branches(project_id,repository_id,name,url) SELECT p.id,r.id,'ONE-1-TWO-1','https://github.example/b' FROM projects p,github_repositories r WHERE p.key='KEY' AND r.external_id=1;
		INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id) SELECT b.project_id,b.repository_id,b.name,i.id FROM github_branches b JOIN issues i ON i.project_id=b.project_id JOIN projects p ON p.id=b.project_id AND p.key='KEY';
		INSERT INTO github_pulls(project_id,repository_id,number,title,url,head_branch,base_branch,head_sha,state,draft,fork,updated_at) SELECT p.id,r.id,7,'ONE-1 TWO-1','https://github.example/p','h','develop','abc','open',false,false,now() FROM projects p,github_repositories r WHERE p.key='KEY' AND r.external_id=1;
		INSERT INTO github_pull_issues(project_id,repository_id,number,issue_id,state) SELECT b.project_id,b.repository_id,b.number,i.id,'open' FROM github_pulls b JOIN issues i ON i.project_id=b.project_id JOIN projects p ON p.id=b.project_id AND p.key='KEY';`
	const owns = `SELECT (SELECT count(*) FROM github_branch_issues x JOIN projects p ON p.id=x.project_id AND p.key='KEY')=#
		AND (SELECT count(*) FROM github_pull_issues x JOIN projects p ON p.id=x.project_id AND p.key='KEY')=#
		AND (SELECT count(*) FROM github_branches x JOIN projects p ON p.id=x.project_id AND p.key='KEY')=#
		AND (SELECT count(*) FROM github_pulls x JOIN projects p ON p.id=x.project_id AND p.key='KEY')=#`
	has := func(key, n string) string { return strings.NewReplacer("KEY", key, "#", n).Replace(owns) }
	exec(strings.ReplaceAll(code, "KEY", "ONE"))

	if _, err := migrator.UpTo(ctx, 18); err != nil {
		t.Fatal(err)
	}
	const linked = `SELECT count(*)=1 AND bool_and(p.key='ONE' AND l.base_branch='develop' AND l.baselined_at='2026-01-02T03:04:05Z' AND l.known_issues=4 AND r.external_id=1)
		FROM github_project_repositories l JOIN projects p ON p.id=l.project_id JOIN github_repositories r ON r.id=l.repository_id`
	check(linked)
	check(has("ONE", "1"))
	check(`SELECT count(*)=2 AND bool_or(branches_etag='etag' AND synced_at IS NOT NULL) FROM github_repositories`)

	exec(`INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
		SELECT p.workspace_id,p.id,r.id,'main' FROM projects p,github_repositories r WHERE p.key='TWO' AND r.external_id=1`)
	exec(strings.ReplaceAll(code, "KEY", "TWO"))
	check(has("ONE", "1"))
	check(has("TWO", "1"))
	if _, err := migrator.DownTo(ctx, 17); err == nil || !strings.Contains(err.Error(), "pre-upgrade backup") {
		t.Fatalf("a downgrade dropped a shared repository link: %v", err)
	}
	exec(`DELETE FROM github_project_repositories l USING projects p WHERE p.id=l.project_id AND p.key='TWO'`)
	check(has("ONE", "1"))
	check(has("TWO", "0"))

	if _, err := migrator.DownTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=2 AND count(*) FILTER (WHERE r.project_id=p.id AND r.base_branch='develop' AND r.baselined_at='2026-01-02T03:04:05Z' AND r.known_issues=4)=1
		AND count(*) FILTER (WHERE r.project_id IS NULL AND r.base_branch IS NULL)=1 FROM github_repositories r JOIN projects p ON p.key='ONE'`)
	check(has("ONE", "1"))
	if _, err := migrator.UpTo(ctx, 18); err != nil {
		t.Fatal(err)
	}
	check(linked)
	check(has("ONE", "1"))
}
