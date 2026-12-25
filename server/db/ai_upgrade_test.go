package db_test

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/internal/testdb"
)

func TestAiMigrationConstraints(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	_, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('AA'),('BB');
		INSERT INTO users(name,email,password_hash) VALUES ('A','a@test.invalid','unused'),('B','b@test.invalid','unused');
		INSERT INTO memberships(workspace_id,user_id,role)
		SELECT w.id,u.id,'admin' FROM workspaces w JOIN users u ON (u.name='A')=(w.name='AA');
		INSERT INTO ai_settings(workspace_id) SELECT id FROM workspaces WHERE name='AA';
		INSERT INTO ai_conversations(workspace_id,user_id,title,provider,model)
		SELECT m.workspace_id,m.user_id,'Chat','anthropic','test-model' FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE w.name='AA';
		INSERT INTO ai_messages(workspace_id,conversation_id,seq,content)
		SELECT workspace_id,id,1,'{"role":"user","text":"hi"}' FROM ai_conversations;
		INSERT INTO ai_actions(workspace_id,conversation_id,message_id,call_id,tool,arguments,risk,preview)
		SELECT m.workspace_id,m.conversation_id,m.id,'call_1','create_issue','{}','write','{}' FROM ai_messages m;
		INSERT INTO ai_usage(workspace_id,user_id,messages,input_tokens,output_tokens)
		SELECT m.workspace_id,m.user_id,1,10,5 FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE w.name='AA';
		INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,expires_at)
		SELECT m.workspace_id,m.user_id,'CLI','still_pat_ab',decode(repeat('11',32),'hex'),now()+interval '1 day'
		FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE w.name='AA';`)
	if err != nil {
		t.Fatal(err)
	}
	var defaults bool
	if err := pool.QueryRow(ctx, `SELECT enabled=false AND model='' AND checked_fingerprint IS NULL AND checked_at IS NULL
		AND daily_messages_per_user=100 AND monthly_tokens=5000000 AND token_max_days=90 AND version=1 FROM ai_settings`).Scan(&defaults); err != nil || !defaults {
		t.Fatalf("unexpected AI defaults: %v", err)
	}
	for name, tc := range map[string]struct{ code, query string }{
		"token days":            {"23514", `UPDATE ai_settings SET token_max_days=366`},
		"limits":                {"23514", `UPDATE ai_settings SET daily_messages_per_user=0`},
		"provider unknown":      {"23514", `UPDATE ai_settings SET provider='other', models=ARRAY['m']`},
		"provider empty models": {"23514", `UPDATE ai_settings SET provider='anthropic', models='{}'`},
		"empty provider url":    {"23514", `UPDATE ai_settings SET provider='', base_url='https://example.test'`},
		"foreign owner":         {"23503", `INSERT INTO ai_conversations(workspace_id,user_id,title,provider,model) SELECT w.id,u.id,'Chat','anthropic','m' FROM workspaces w, users u WHERE w.name='AA' AND u.name='B'`},
		"foreign message":       {"23503", `INSERT INTO ai_messages(workspace_id,conversation_id,seq,content) SELECT w.id,c.id,2,'{}' FROM workspaces w, ai_conversations c WHERE w.name='BB'`},
		"sequence":              {"23505", `INSERT INTO ai_messages(workspace_id,conversation_id,seq,content) SELECT workspace_id,conversation_id,1,'{}' FROM ai_messages`},
		"action call":           {"23505", `INSERT INTO ai_actions(workspace_id,conversation_id,message_id,call_id,tool,arguments,risk,preview) SELECT workspace_id,conversation_id,id,'call_1','x','{}','write','{}' FROM ai_messages`},
		"risk":                  {"23514", `UPDATE ai_actions SET risk='read'`},
		"status":                {"23514", `UPDATE ai_actions SET status='approved'`},
		"decided":               {"23514", `UPDATE ai_actions SET status='done'`},
		"scopes empty":          {"23514", `UPDATE personal_tokens SET scopes='{}'`},
		"scopes unknown":        {"23514", `UPDATE personal_tokens SET scopes=ARRAY['read','root']`},
		"token hash":            {"23505", `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,expires_at) SELECT workspace_id,user_id,'Other','still_pat_cd',hash,expires_at+interval '1 hour' FROM personal_tokens`},
		"token expiry":          {"23514", `UPDATE personal_tokens SET expires_at=created_at`},
		"revoked pair":          {"23514", `UPDATE personal_tokens SET revoked_at=now()`},
		"usage tokens":          {"23514", `UPDATE ai_usage SET input_tokens=-1`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.query)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
				t.Errorf("expected SQLSTATE %s, got %v", tc.code, err)
			}
		})
	}
	if _, err := pool.Exec(ctx, `UPDATE personal_tokens SET revoked_at=now(),revoked_by=user_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM ai_conversations`); err != nil {
		t.Fatal(err)
	}
	var remaining bool
	if err := pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM ai_messages) AND NOT EXISTS(SELECT FROM ai_actions)
		AND EXISTS(SELECT FROM ai_usage)`).Scan(&remaining); err != nil || !remaining {
		t.Fatalf("conversation delete did not cascade or removed usage: %v", err)
	}
}

func TestAiUpgradeKeepsExistingData(t *testing.T) {
	ctx := t.Context()
	pool := testdb.Unmigrated(t)
	migrator, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	if _, err := migrator.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces(name) VALUES ('Sample');
		INSERT INTO users(name,email,password_hash) VALUES ('Admin','admin@example.test','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w, users u;
		INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		SELECT decode(repeat('11',32),'hex'),workspace_id,user_id,now()+interval '1 hour' FROM memberships;`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(m.active AND s.expires_at>now())
		FROM memberships m JOIN sessions s USING(workspace_id,user_id)`).Scan(&ok); err != nil || !ok {
		t.Fatalf("upgrade changed existing data: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ai_settings(workspace_id) SELECT id FROM workspaces`); err != nil {
		t.Fatal(err)
	}
}
