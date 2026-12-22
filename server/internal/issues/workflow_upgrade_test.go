package issues_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"still/db"
	"still/internal/api"
	"still/internal/issues"
	"still/internal/testdb"
)

func TestWorkflowUpgradeWithLegacyHistoryAndMoveReceipt(t *testing.T) {
	ctx := t.Context()
	s := &site{db: testdb.Unmigrated(t), mux: http.NewServeMux()}
	legacy, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(s.db), os.DirFS("../../db/migrations"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	s.admin = s.person(t, "", "admin")
	s.exec(t, `INSERT INTO projects(workspace_id,key,name,lead_id,next_issue_no,revision)
		SELECT workspace_id,'UP','Upgrade',user_id,3,6 FROM memberships;
		INSERT INTO boards(project_id,name,is_default) SELECT id,'Board',true FROM projects;
		INSERT INTO columns(project_id,position,name,category,color)
		SELECT id,n,label,category,'#555555' FROM projects CROSS JOIN
		(VALUES (0,'Ready','todo'),(1,'Review','active'),(2,'Complete','done')) c(n,label,category);
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,position_version)
		SELECT p.workspace_id,p.id,c.position+1,'First '||c.position,c.id,p.lead_id,65536*(c.position+1),2
		FROM projects p JOIN columns c ON c.project_id=p.id WHERE c.position<2;
		UPDATE issues SET column_id=(SELECT id FROM columns WHERE position=1) WHERE number=1;
		INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state)
		SELECT workspace_id,project_id,id,reporter_id,'api','move','UP-1',title,
		to_jsonb(i)||jsonb_build_object('column_id',(SELECT id FROM columns WHERE position=0)),to_jsonb(i) FROM issues i WHERE number=1`)
	if _, err := legacy.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	s.exec(t, `INSERT INTO delete_batches(workspace_id,project_id,actor_id) SELECT workspace_id,id,lead_id FROM projects;
		UPDATE issues SET deletion_batch_id=(SELECT id FROM delete_batches),deleted_at=now() WHERE number=2;
		INSERT INTO delete_batch_issues SELECT project_id,deletion_batch_id,id FROM issues WHERE number=2;
		UPDATE issues SET column_id=(SELECT id FROM columns WHERE position=2),done_at='2026-11-14T08:00:00Z',position_version=3 WHERE number=1;
		INSERT INTO issue_history(workspace_id,project_id,issue_id,actor_id,source,action,issue_key,title,before_state,after_state)
		SELECT workspace_id,project_id,id,reporter_id,'api','move','UP-1',title,
		to_jsonb(i)||jsonb_build_object('column_id',(SELECT id FROM columns WHERE position=1),'done_at',NULL),to_jsonb(i) FROM issues i WHERE number=1;
		CREATE TABLE original_history AS SELECT * FROM issue_history`)
	var id, column, batch string
	if err := s.db.QueryRow(ctx, `SELECT id,column_id,(SELECT id FROM delete_batches) FROM issues WHERE number=1`).Scan(&id, &column, &batch); err != nil {
		t.Fatal(err)
	}
	// M2 had no board or row placement fields. Freeze the serialized payload.
	fingerprint := sha256.Sum256([]byte(fmt.Sprintf(`["POST","/api/v1/issues/%s/move",{"columnId":"%s","expectedPositionVersion":2}]`, id, column)))
	s.exec(t, `INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,status,response,project_id)
		SELECT workspace_id,reporter_id,'old-move',$1,200,jsonb_build_object('id',id,'key','UP-1','columnId',column_id,
		'positionVersion',position_version,'doneAt',done_at),project_id FROM issues WHERE number=1`, fingerprint[:])
	schema, err := db.NewTestSchema(s.db)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	if err := schema.Up(ctx); err != nil {
		t.Fatal(err)
	}
	issues.Register(s.mux, s.db)
	options := decode[api.IssueOptions](t, s.request(s.admin, "/projects/UP/issue-options", "", nil), 200)
	if options.WorkflowVersion != 1 || len(options.Boards) != 1 || !options.Boards[0].IsDefault || options.Boards[0].Scope.Kind != api.ScopeAll || options.Boards[0].Version != 1 || options.Columns[0].WipLimit != nil {
		t.Fatal("new configuration was not initialized", options)
	}
	replay := decode[api.Issue](t, s.request(s.admin, "/issues/"+id+"/move", "old-move", api.MoveIssueInput{ColumnId: column, ExpectedPositionVersion: 2}), 200)
	if replay.Key != "UP-1" || replay.ColumnId != column || replay.PositionVersion != 3 || replay.DoneAt == nil {
		t.Fatal("M2 move did not replay")
	}
	s.assertWorkflow(t, `SELECT revision=6 AND next_issue_no=3 AND (SELECT bool_and(rank=65536*number) FROM issues)
		AND (SELECT done_at='2026-11-14T08:00:00Z'::timestamptz AND position_version=3 FROM issues WHERE number=1)
		AND (SELECT count(*) FROM issue_history)=2 FROM projects`)
	const path = "/projects/UP/columns/"
	source, destination := options.Columns[1], options.Columns[0]
	expect(t, s.request(s.admin, path+source.Id+"/delete", "remove", api.DeleteColumnInput{ExpectedWorkflowVersion: 1, ExpectedProjectRevision: 6, DestinationId: &destination.Id}), 200)
	expect(t, s.send(s.admin, "PUT", path+column, "rename", api.UpdateColumnInput{ExpectedWorkflowVersion: 2, Name: "Closed", Category: api.Done}), 200)
	expect(t, s.request(s.admin, "/projects/UP/columns", "reuse-name", api.CreateColumnInput{ExpectedWorkflowVersion: 3, Name: "Review", Category: api.Done}), 201)
	expect(t, s.request(s.admin, "/delete-batches/"+batch+"/restore", "restore", fields{}), 200)
	restored := decode[api.Issue](t, s.request(s.admin, "/projects/UP/issues/2", "", nil), 200)
	if restored.Key != "UP-2" || restored.ColumnId != destination.Id || restored.PositionVersion != 4 {
		t.Fatal("lost batch or original key", restored)
	}
	page := decode[api.HistoryPage](t, s.request(s.admin, "/issues/"+id+"/history?direction=asc", "", nil), 200)
	if page.Total != 2 {
		t.Fatal(page)
	}
	for i, names := range [][4]string{{"Ready", "Review", "todo", "active"}, {"Review", "Complete", "active", "done"}} {
		changes := page.Items[i].Changes
		if len(changes) != 2 || *changes[0].Before != names[0] || *changes[0].After != names[1] || *changes[1].Before != names[2] || *changes[1].After != names[3] {
			t.Fatalf("changed legacy transition %d: %+v", i, changes)
		}
	}
	s.assertWorkflow(t, `SELECT NOT EXISTS (SELECT * FROM original_history EXCEPT SELECT * FROM issue_history)`)
}
