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

func TestPersistedM1CreateReceiptAfterUpgrade(t *testing.T) {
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
		SELECT workspace_id,'UP','Upgrade',user_id,2,2 FROM memberships;
		INSERT INTO boards(project_id,name,is_default) SELECT id,'Board',true FROM projects;
		INSERT INTO columns(project_id,position,name,category,color)
		SELECT id,0,'Ready','todo','#555555' FROM projects UNION ALL
		SELECT id,1,'Finished','done','#777777' FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT p.workspace_id,p.id,1,'First',c.id,p.lead_id,65536
		FROM projects p JOIN columns c ON c.project_id=p.id WHERE c.position=0`)
	var id, column string
	if err := s.db.QueryRow(ctx, "SELECT id,column_id FROM issues").Scan(&id, &column); err != nil {
		t.Fatal(err)
	}
	// Freeze the original M1 serialized request and response shapes. Deriving
	// them from the current Go client would conceal incompatible changes.
	fingerprint := sha256.Sum256([]byte(fmt.Sprintf(`["POST","/api/v1/projects/UP/issues",{"assigneeId":null,"columnId":"%s","title":"First"}]`, column)))
	s.exec(t, `INSERT INTO idempotency_keys(workspace_id,user_id,key,fingerprint,status,response,project_id)
		SELECT workspace_id,reporter_id,'old-create',$1,201,jsonb_build_object(
		 'assignee',null,'columnId',column_id,'description','','doneAt',null,'id',id,'key','UP-1',
		 'number',number,'positionVersion',position_version,'priority',priority,'title',title,'type',type),project_id
		FROM issues`, fingerprint[:])
	schema, err := db.NewTestSchema(s.db)
	if err != nil {
		t.Fatal(err)
	}
	defer schema.Close()
	if err := schema.Up(ctx); err != nil {
		t.Fatal(err)
	}
	issues.Register(s.mux, s.db)
	path := "/projects/UP/issues"
	input := fields{"title": "First", "columnId": column, "assigneeId": nil}
	replayed := decode[api.Issue](t, s.request(s.admin, path, "old-create", input), 201)
	if replayed.Id != id || replayed.Key != "UP-1" || replayed.Title != "First" {
		t.Fatal("did not replay the original issue")
	}
	input["title"] = "Changed"
	expect(t, s.request(s.admin, path, "old-create", input), 409)
	var unchanged bool
	if err := s.db.QueryRow(ctx, `SELECT revision=2 AND next_issue_no=2 AND
		(SELECT count(*) FROM issues)=1 AND (SELECT count(*) FROM idempotency_keys)=1 AND
		NOT EXISTS (SELECT FROM issue_history) FROM projects`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("replay changed project state: %v", err)
	}
}
