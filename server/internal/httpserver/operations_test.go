package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/cache"
	"still/internal/metrics"
	"still/internal/testdb"
)

type degradedCache struct{}

func (degradedCache) Get(context.Context, string, any) bool { return false }
func (degradedCache) Set(context.Context, string, any)      {}
func (degradedCache) Metrics() cache.Metrics {
	return cache.Metrics{Open: true, Failures: 3, Bypassed: 10}
}

func TestOperationsRequiresAdminAndScopesPendingCleanup(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	_, err := pool.Exec(ctx, `
 INSERT INTO workspaces(name) VALUES ('Operations');
 INSERT INTO users(name,email,password_hash) SELECT r,r||'@example.test','unused' FROM unnest(ARRAY['admin','member','viewer']) r;
 INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,u.name FROM workspaces w,users u;
 INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
 SELECT sha256(convert_to(role,'UTF8')),workspace_id,user_id,now()+interval '1 hour' FROM memberships;
 INSERT INTO projects(workspace_id,key,name,lead_id,visibility)
 SELECT workspace_id,k,'private detail',user_id,vis FROM memberships CROSS JOIN (VALUES('AA','workspace'),('BB','private')) v(k,vis) WHERE role='member';
 INSERT INTO columns(project_id,position,name,category,color) SELECT id,0,'Ready','todo','#555555' FROM projects;
 INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
 SELECT p.workspace_id,p.id,1,'private detail',c.id,p.lead_id,65536 FROM projects p JOIN columns c ON c.project_id=p.id;
 INSERT INTO attachments(workspace_id,project_id,issue_id,author_id,name,media_type,size,image,digest,object_key,cleanup_at,attempts)
 SELECT workspace_id,project_id,id,reporter_id,'private detail','text/plain',1,false,decode(repeat('11',32),'hex'),
    'private/'||id::text,now()-interval '2 minutes',2 FROM issues;`)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m := metrics.New()
	registerOperations(mux, pool, m, degradedCache{}, true)
	h := m.Wrap(mux)
	read := func(role string, expected int) api.OperationsSnapshot {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/admin/operations", nil)
		if role != "" {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: role})
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != expected || strings.Contains(out.Body.String(), "private") || strings.Contains(out.Body.String(), "example.test") {
			t.Fatalf("unsafe response, role %q got %d", role, out.Code)
		}
		var result api.OperationsSnapshot
		if expected == 200 {
			if out.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cacheable status response")
			}
			if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	read("", 401)
	read("member", 403)
	read("viewer", 403)
	snapshot := read("admin", 200)
	if !snapshot.Cache.Bypassing || snapshot.Cache.Failures != 3 || snapshot.Database.InUse < 1 || snapshot.Requests[0].ClientErrors != 3 {
		t.Fatalf("invalid metrics: %+v", snapshot)
	}
	if q := snapshot.Cleanup; !q.Configured || q.Pending != 1 || q.Due != 1 || q.Retried != 1 || q.OldestDueSeconds < 119 {
		t.Fatalf("invalid cleanup results: %+v", q)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_access(workspace_id,project_id,user_id) SELECT p.workspace_id,p.id,m.user_id FROM projects p JOIN memberships m USING(workspace_id) WHERE m.role='admin' AND p.key='BB'`); err != nil {
		t.Fatal(err)
	}
	if read("admin", 200).Cleanup.Pending != 2 {
		t.Fatal("cleanup did not respect the new grant")
	}
}
