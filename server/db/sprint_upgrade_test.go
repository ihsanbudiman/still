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

func TestSprintUpgradeConstraintsAndDowngrade(t *testing.T) {
	ctx, pool := t.Context(), testdb.Unmigrated(t)
	provider, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, q).Scan(&ok); err != nil || !ok {
			t.Fatalf("failed migration invariant: %v\n%s", err, q)
		}
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	exec(`
        INSERT INTO workspaces(name) VALUES ('AA'),('BB');
        INSERT INTO users(name,email,password_hash) SELECT name,lower(name)||'@test.invalid','unused' FROM workspaces;
        INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w JOIN users u USING(name);
        INSERT INTO projects(workspace_id,key,name,lead_id,next_issue_no,revision,workflow_version)
            SELECT w.id,w.name,w.name,m.user_id,3,11,4 FROM workspaces w JOIN memberships m ON w.id=m.workspace_id;
        INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'Ready','todo','#555555' FROM projects;
        INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,position_version,points,deleted_at)
            SELECT p.workspace_id,p.id,n,p.key,c.id,p.lead_id,100*n,3,0,CASE WHEN n=2 THEN now() END
            FROM projects p JOIN columns c ON c.project_id=p.id CROSS JOIN generate_series(1,2) n;
        INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,after_state)
            SELECT workspace_id,project_id,id,reporter_id,'api','create',title||'-'||number,title,'{"points":0}' FROM issues;
        INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,status,response,project_id)
            SELECT workspace_id,lead_id,'legacy','old',200,'{"old":true}',id FROM projects;`)
	const preserved = `SELECT count(*)=4 AND count(i.deleted_at)=2 AND bool_and(p.workflow_version=4 AND p.revision=11
        AND p.next_issue_no=3 AND i.rank=100*i.number AND i.position_version=3 AND i.points=0
        AND h.after_state='{"points":0}'::jsonb AND r.key='legacy' AND r.fingerprint='old' AND r.response='{"old":true}'::jsonb)
        FROM projects p JOIN issues i ON i.project_id=p.id JOIN issue_history h ON h.issue_id=i.id JOIN idempotency_keys r ON r.project_id=p.id`
	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	check(preserved)
	check(`SELECT NOT EXISTS(SELECT FROM issues WHERE sprint_id IS NOT NULL)
        AND ARRAY(SELECT role FROM role_permissions WHERE permission='sprint.manage' ORDER BY role)=ARRAY['admin','member']`)
	exec(`INSERT INTO sprints(workspace_id,project_id,name,timezone,state,start_date,end_date,started_at,baseline_at)
        SELECT workspace_id,id,'First','UTC','active',current_date,current_date,now(),now() FROM projects;
        INSERT INTO sprints(workspace_id,project_id,name,timezone) SELECT workspace_id,id,'Second','UTC' FROM projects;
        UPDATE issues i SET sprint_id=s.id FROM sprints s WHERE s.project_id=i.project_id AND s.name='First';`)
	check(`SELECT bool_and(non_working_days='{6,7}' AND tracking='tracked' AND version=1 AND event_seq=0) FROM sprints`)

	for name, tc := range map[string]struct{ code, sql string }{
		"names":          {"23505", `UPDATE sprints SET name='FIRST' WHERE name='Second'`},
		"single active":  {"23505", `UPDATE sprints SET state='active',started_at=now(),baseline_at=now(),start_date=current_date,end_date=current_date WHERE name='Second'`},
		"version":        {"23514", `UPDATE sprints SET version=0`},
		"event counter":  {"23514", `UPDATE sprints SET event_seq=-1`},
		"date pair":      {"23514", `UPDATE sprints SET end_date=current_date WHERE name='Second'`},
		"ordering":       {"23514", `UPDATE sprints SET start_date=current_date+1 WHERE state='active'`},
		"early close":    {"23514", `UPDATE sprints SET state='completed',completed_at=baseline_at-interval '1 second' WHERE state='active'`},
		"duplicate days": {"23514", `UPDATE sprints SET non_working_days='{1,1}'`},
		"bad day":        {"23514", `UPDATE sprints SET non_working_days='{8}'`},
		"epic":           {"23514", `UPDATE issues SET type='epic'`},
		"subtask":        {"23514", `UPDATE issues i SET type='subtask',parent_id=p.id FROM issues p WHERE i.project_id=p.project_id AND i.number=2 AND p.number=1`},
		"workspace":      {"23503", `INSERT INTO sprints(workspace_id,project_id,name,timezone) SELECT w.id,p.id,'Other','UTC' FROM workspaces w JOIN projects p ON p.workspace_id<>w.id`},
		"assignment":     {"23503", `UPDATE issues i SET sprint_id=s.id FROM sprints s WHERE i.project_id<>s.project_id AND s.name='First'`},
		"baseline": {"23503", `INSERT INTO sprint_baseline(workspace_id,project_id,sprint_id,issue_id,actor_id,source,action,occurred_at,state)
            SELECT s.workspace_id,s.project_id,s.id,i.id,p.lead_id,'api','start',now(),'{}'
            FROM sprints s JOIN projects p ON p.id=s.project_id JOIN issues i ON i.project_id<>p.id LIMIT 1`},
		"event": {"23503", `INSERT INTO sprint_events(workspace_id,project_id,sprint_id,seq,issue_id,actor_id,source,action,occurred_at,after_state)
            SELECT i.workspace_id,i.project_id,s.id,1,i.id,i.reporter_id,'api','add',now(),'{}'
            FROM sprints s JOIN issues i ON i.project_id<>s.project_id LIMIT 1`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.sql)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
				t.Errorf("want SQLSTATE %s, got %v", tc.code, err)
			}
		})
	}
	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	check(preserved)
	check(`SELECT NOT EXISTS (SELECT FROM role_permissions WHERE permission='sprint.manage')
        AND NOT EXISTS (SELECT FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='issues' AND column_name='sprint_id')
        AND NOT EXISTS (SELECT FROM pg_tables WHERE schemaname=current_schema() AND tablename IN ('sprints','sprint_baseline','sprint_events'))`)
	if _, err := provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	check(preserved)
}
