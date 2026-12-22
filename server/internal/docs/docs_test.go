package docs_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/docs"
	"still/internal/issues"
	"still/internal/projects"
	"still/internal/richtext"
	"still/internal/testdb"
)

type site struct {
	db                                        *pgxpool.Pool
	mux                                       *http.ServeMux
	workspace, project, editor, viewer, other string
}

func (s *site) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *site) id(t *testing.T, query string, args ...any) string {
	t.Helper()
	var id string
	if err := s.db.QueryRow(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{db: testdb.New(t), mux: http.NewServeMux()}
	projects.Register(s.mux, s.db)
	docs.Register(s.mux, s.db)
	// Exercise the real collaboration routes and their calls into docs.
	issues.Register(s.mux, s.db)
	s.workspace = s.id(t, `INSERT INTO workspaces(name) VALUES ('Docs') RETURNING id`)
	person := func(role string) string {
		id := s.id(t, `INSERT INTO users(name,email,password_hash) VALUES ($1,gen_random_uuid()::text||'@example.test','unused') RETURNING id`, role)
		s.exec(t, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.workspace, id, role)
		digest := sha256.Sum256([]byte(id))
		s.exec(t, `INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at) VALUES ($1,$2,$3,now()+interval '1 hour')`, digest[:], s.workspace, id)
		return id
	}
	admin := person("admin")
	s.editor, s.viewer, s.other = person("member"), person("viewer"), person("viewer")
	p := decode[api.Project](t, s.send(admin, "POST", "/projects", "project", api.CreateProjectInput{Key: "DC", Name: "Docs", LeadId: s.viewer, Visibility: api.Private}), 201)
	s.project = p.Id
	for _, id := range []string{s.editor, s.other} {
		s.exec(t, `INSERT INTO project_access(workspace_id,project_id,user_id) VALUES ($1,$2,$3)`, s.workspace, p.Id, id)
	}
	return s
}

type response struct {
	status int
	body   string
}

func (s *site) send(actor, method, path, key string, in any) response {
	data, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return response{w.Code, w.Body.String()}
}

func (s *site) get(path string) response { return s.send(s.viewer, "GET", path, "", nil) }

func expect(t *testing.T, got response, status int) {
	t.Helper()
	if got.status != status {
		t.Fatalf("want %d, got %d: %.300s", status, got.status, got.body)
	}
}

func decode[T any](t *testing.T, got response, status int) T {
	t.Helper()
	expect(t, got, status)
	var out T
	if err := json.Unmarshal([]byte(got.body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const list = "/projects/DC/docs"

func (s *site) create(t *testing.T, title string, parent *string, body api.RichText) api.DocSummary {
	t.Helper()
	return decode[api.DocSummary](t, s.send(s.editor, "POST", list, title, api.CreateDocInput{Title: title, Body: body, ParentId: parent}), 201)
}

func TestConcurrentSavesHistoryAndRestore(t *testing.T) {
	s := setup(t)
	d := s.create(t, "Original", nil, richtext.Plain("Original text"))
	path := "/docs/" + d.Id
	first := decode[api.DocRevision](t, s.get(path+"/version?version=1"), 200)
	attempt := func(key string, version int64) response {
		return s.send(s.editor, "PUT", path, key, api.SaveDocInput{Title: key, Body: richtext.Plain(key), ExpectedVersion: version})
	}
	results := make(chan response, 2)
	for _, key := range []string{"First draft", "Second draft"} {
		go func() { results <- attempt(key, 1) }()
	}
	a, b := <-results, <-results
	if a.status == 409 {
		a, b = b, a
	}
	winner := decode[api.DocSummary](t, a, 200)
	expect(t, b, 409)
	if winner.Version != 2 || attempt(winner.Title, 1) != a {
		t.Fatal("concurrent edit or receipt mismatch")
	}
	restore := func(version int64) response {
		return s.send(s.editor, "POST", path+"/restore", "restore", api.RestoreDocInput{SourceVersion: 1, ExpectedVersion: version})
	}
	expect(t, restore(1), 409)
	result := restore(2)
	restored := decode[api.DocSummary](t, result, 200)
	if restored.Version != 3 || restored.Title != d.Title || result != restore(2) {
		t.Fatal("restore failed to append exactly one version")
	}
	expect(t, attempt("Unsaved", 2), 409)
	if after := decode[api.DocRevision](t, s.get(path+"/version?version=1"), 200); !reflect.DeepEqual(first, after) {
		t.Fatal("restore changed the source snapshot")
	}
	middle := decode[api.DocRevision](t, s.get(path+"/version?version=2"), 200)
	latest := decode[api.DocRevision](t, s.get(path+"/version?version=3"), 200)
	if middle.PlainText != winner.Title || latest.Entry.RestoredFrom == nil || *latest.Entry.RestoredFrom != 1 || !reflect.DeepEqual(latest.Body, first.Body) {
		t.Fatal("history no longer describes the saved versions")
	}
	history := s.get(path + "/versions?limit=2")
	page := decode[api.DocVersionPage](t, history, 200)
	if page.Total != 3 || page.PageCount != 2 || len(page.Items) != 2 || page.Items[0].Version != 3 || page.Items[1].Version != 2 || strings.Contains(history.body, `"body"`) {
		t.Fatal("version page must contain newest summaries only")
	}
	expect(t, s.get(path+"/version?version=4"), 404)
	expect(t, s.get(path+"/version?version=0"), 400)
	s.exec(t, `UPDATE memberships SET role='viewer' WHERE user_id=$1`, s.editor)
	expect(t, restore(2), 403)
	expect(t, attempt(winner.Title, 1), 403)
}

func TestTreeSearchDeletionAndRetryAccess(t *testing.T) {
	s := setup(t)
	body := richtext.Plain("Body")
	root := s.create(t, "A", nil, body)
	mid := s.create(t, "B", &root.Id, richtext.Plain("Needle 100%"))
	leaf := s.create(t, "C", &mid.Id, body)
	path := "/docs/" + mid.Id
	if summary := decode[api.DocSummary](t, s.get(path+"/summary"), 200); !reflect.DeepEqual(summary, mid) {
		t.Fatal("deep link did not resolve the current page in its project")
	}
	expect(t, s.get(path+"/summary?q=filter"), 400)
	for _, q := range []string{"needle", "%25"} {
		page := decode[api.DocPage](t, s.get(list+"?q="+q), 200)
		if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Id != mid.Id {
			t.Fatal("expected a literal, case-insensitive body match")
		}
	}
	move := func(id, key string, old, next *string) response {
		return s.send(s.editor, "PATCH", "/docs/"+id+"/parent", key, api.MoveDocInput{ExpectedParentId: old, ParentId: next})
	}
	expect(t, move(root.Id, "cycle", nil, &leaf.Id), 400)
	expect(t, move(mid.Id, "self", &root.Id, &mid.Id), 400)
	expect(t, move(mid.Id, "stale", nil, &root.Id), 409)
	expect(t, move(mid.Id, "missing", &root.Id, &s.editor), 404)
	expect(t, move(mid.Id, "top", &root.Id, nil), 200)
	moved := decode[api.DocSummary](t, move(mid.Id, "back", nil, &root.Id), 200)
	if !reflect.DeepEqual(mid, moved) {
		t.Fatal("a move modified the content version or editor")
	}
	remove := func(key string, version int64) response {
		return s.send(s.editor, "DELETE", path, key, api.ExpectedVersion{ExpectedVersion: version})
	}
	expect(t, remove("stale-delete", 2), 409)
	expect(t, s.send(s.viewer, "DELETE", path, "lead", api.ExpectedVersion{ExpectedVersion: 1}), 403)
	expect(t, remove("delete", 1), 200)
	expect(t, remove("delete", 1), 200)
	expect(t, remove("again", 1), 404)
	expect(t, move(mid.Id, "back", nil, &root.Id), 404)
	for _, suffix := range []string{"", "/summary", "/version?version=1", "/versions", "/comments"} {
		expect(t, s.get(path+suffix), 404)
	}
	after := decode[api.DocDetail](t, s.get("/docs/"+leaf.Id), 200)
	if after.Page.ParentId == nil || *after.Page.ParentId != root.Id || after.Page.Version != 1 {
		t.Fatal("child was not promoted to the deleted page's parent")
	}
	page := decode[api.DocPage](t, s.get(list+"?page=2&limit=1"), 200)
	if page.Total != 2 || page.PageCount != 2 || len(page.Items) != 1 || page.Items[0].Id != leaf.Id {
		t.Fatal("list included a removed page or changed ordering")
	}
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1`, s.project)
	expect(t, remove("delete", 1), 404)
	expect(t, s.get(list), 404)
	expect(t, s.get("/docs/"+leaf.Id), 404)
	expect(t, s.get("/docs/"+leaf.Id+"/summary"), 404)
	expect(t, s.send(s.editor, "POST", list, "A", api.CreateDocInput{Title: "A", Body: body}), 404)
}

func TestDepthIncludesMovingSubtree(t *testing.T) {
	s := setup(t)
	body := richtext.Plain("body")
	var parent *string
	for i := 1; i <= 15; i++ {
		page := s.create(t, fmt.Sprintf("Level %d", i), parent, body)
		parent = &page.Id
	}
	root := s.create(t, "Root", nil, body)
	child := s.create(t, "Child", &root.Id, body)
	move := func() response {
		return s.send(s.editor, "PATCH", "/docs/"+root.Id+"/parent", "move", api.MoveDocInput{ParentId: parent})
	}
	expect(t, move(), 400)
	expect(t, s.send(s.editor, "DELETE", "/docs/"+child.Id, "remove", api.ExpectedVersion{ExpectedVersion: 1}), 200)
	expect(t, move(), 200)
	expect(t, s.send(s.editor, "POST", list, "too-deep", api.CreateDocInput{Title: "Level 17", ParentId: &root.Id, Body: body}), 400)
}
