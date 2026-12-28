package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestSandboxBackendsUpgrade(t *testing.T) {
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
	if _, err := migrator.UpTo(ctx, 18); err != nil {
		t.Fatal(err)
	}
	// Two workspaces: one uses InstaBox, the other one has disconnected it. Every
	// issue has one session, at another point of its life.
	exec(`
		INSERT INTO workspaces(name) VALUES ('Connected'),('Disconnected');
		INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused');
		INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE u.kind WHEN 'agent' THEN 'member' ELSE 'admin' END FROM workspaces w,users u WHERE w.name='Connected' OR u.kind='person';
		INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,key_name,max_minutes,max_cost_cents,created_by)
		SELECT a.user_id,a.workspace_id,'claude-code','anthropic','m','CALVIN_KEY',60,500,p.user_id
		FROM memberships a JOIN memberships p ON p.workspace_id=a.workspace_id AND p.role='admin' WHERE a.role='member';
		INSERT INTO agent_settings(workspace_id,api_key_ciphertext,connected_by,connected_at,version)
		SELECT w.id,'\x0102',u.id,'2026-01-02T03:04:05Z',4 FROM workspaces w,users u WHERE w.name='Connected' AND u.kind='person';
		INSERT INTO agent_settings(workspace_id,version) SELECT id,3 FROM workspaces WHERE name='Disconnected';
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT m.workspace_id,'WR','Sample',m.user_id FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE m.role='admin' AND w.name='Connected';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'To do','todo','#000000',0 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,n,'Issue '||n,c.id,p.lead_id,n*100 FROM projects p JOIN columns c ON c.project_id=p.id,generate_series(1,4) n;
		INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state,machine_id,create_requested_at,finished_at)
		SELECT i.workspace_id,i.project_id,i.id,a.id,i.reporter_id,'{"keyName":"CALVIN_KEY"}',
			CASE i.number WHEN 1 THEN 'queued' WHEN 2 THEN 'queued' WHEN 3 THEN 'working' ELSE 'done' END,
			CASE WHEN i.number>2 THEN 'm_'||i.number END,CASE i.number WHEN 2 THEN now() END,CASE i.number WHEN 4 THEN now() END
		FROM issues i,agent_profiles a;`)

	if _, err := migrator.UpTo(ctx, 19); err != nil {
		t.Fatal(err)
	}
	// The connection is the same one, with the same ciphertext and version.
	check(`SELECT s.provider='instabox' AND s.credentials_ciphertext='\x0102' AND s.config='{}' AND s.version=4
		AND s.connected_at='2026-01-02T03:04:05Z' AND s.connected_by IS NOT NULL FROM agent_settings s JOIN workspaces w ON w.id=s.workspace_id WHERE w.name='Connected'`)
	check(`SELECT s.provider IS NULL AND s.credentials_ciphertext IS NULL AND s.config='{}' AND s.version=3
		FROM agent_settings s JOIN workspaces w ON w.id=s.workspace_id WHERE w.name='Disconnected'`)
	check(`SELECT bool_and((s.sandbox_provider IS NOT DISTINCT FROM CASE i.number WHEN 1 THEN NULL ELSE 'instabox' END) AND s.settings->>'keyName'='CALVIN_KEY')
		AND count(*)=4 FROM agent_sessions s JOIN issues i ON i.id=s.issue_id`)
	check(`SELECT count(*)=6 AND bool_and(api_key_ciphertext IS NULL) FROM agent_providers`)
	check(`SELECT key_name='CALVIN_KEY' FROM agent_profiles`)

	for _, sql := range []string{
		`UPDATE agent_settings SET provider=NULL`,
		`UPDATE agent_settings SET connected_at=NULL WHERE provider IS NOT NULL`,
		`UPDATE agent_settings SET connected_by=NULL WHERE provider IS NOT NULL`,
		`UPDATE agent_settings SET provider='Insta Box' WHERE provider IS NOT NULL`,
		`UPDATE agent_settings SET config='[]' WHERE provider IS NOT NULL`,
		`UPDATE agent_settings SET credentials_ciphertext='\x01' WHERE provider IS NULL`,
		`UPDATE agent_settings SET config='{"image":"x"}' WHERE provider IS NULL`,
		`UPDATE agent_sessions SET sandbox_provider=''`,
		`UPDATE agent_profiles SET key_name=repeat('a',101)`,
	} {
		refuse(sql)
	}
	// Another service, one without credentials, needs no other schema.
	exec(`UPDATE agent_settings SET provider='boat-dev',credentials_ciphertext=NULL,config='{"serverUrl":"https://boat.example"}' WHERE provider IS NOT NULL;
		UPDATE agent_profiles SET key_name='';
		UPDATE agent_providers SET api_key_ciphertext='\x03' WHERE id='anthropic';`)

	// The version before cannot use any of these three.
	for _, sql := range []string{
		`UPDATE agent_settings SET provider=NULL,connected_by=NULL,connected_at=NULL,credentials_ciphertext=NULL,config='{}'`,
		`UPDATE agent_profiles SET key_name='CALVIN_KEY'`,
		`UPDATE agent_providers SET api_key_ciphertext=NULL`,
	} {
		if _, err := migrator.DownTo(ctx, 18); err == nil || !strings.Contains(err.Error(), "pre-upgrade backup") {
			t.Fatalf("a downgrade dropped what it cannot keep: %v", err)
		}
		exec(sql)
	}
	if _, err := migrator.DownTo(ctx, 18); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=4 FROM agent_sessions`)
	refuse(`UPDATE agent_profiles SET key_name=''`)
	refuse(`UPDATE agent_settings SET api_key_ciphertext='\x01'`)
	if _, err := migrator.UpTo(ctx, 19); err != nil {
		t.Fatal(err)
	}
	check(`SELECT count(*)=2 AND bool_and(provider IS NULL) FROM agent_settings`)
}
