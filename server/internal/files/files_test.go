package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/testdb"
)

// Hooks run synchronously while a transfer is outstanding. Tests can make a
// concurrent project change at that exact point without sleeps or races.
type fakeStore struct {
	objects             map[string][]byte
	put, get, remove    func() error
	puts, gets, deletes int
}

func (f *fakeStore) Put(_ context.Context, key string, data []byte) error {
	f.puts++
	// Delay object creation until after the hook. Even a failed response
	// can mean the store accepted the bytes.
	var err error
	if f.put != nil {
		err = f.put()
	}
	f.objects[key] = bytes.Clone(data)
	return err
}

func (f *fakeStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	f.gets++
	if f.get != nil {
		if err := f.get(); err != nil {
			return nil, err
		}
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, errors.New("missing object")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *fakeStore) Delete(_ context.Context, key string) error {
	f.deletes++
	if f.remove != nil {
		if err := f.remove(); err != nil {
			return err
		}
	}
	delete(f.objects, key)
	return nil
}

type site struct {
	t          *testing.T
	pool       *pgxpool.Pool
	store      *fakeStore
	mux        *http.ServeMux
	issue, doc string
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{t: t, pool: testdb.New(t), store: &fakeStore{objects: map[string][]byte{}}, mux: http.NewServeMux()}
	Register(s.mux, s.pool, s.store)
	s.exec(`INSERT INTO workspaces(name) VALUES ('Files');
		INSERT INTO users(email,name,password_hash) SELECT n||'@example.invalid',n,'unused' FROM unnest(ARRAY['owner','member','admin','viewer']) n;
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,CASE WHEN u.name='owner' THEN 'member' ELSE u.name END FROM workspaces w, users u;
		INSERT INTO projects(workspace_id,key,name,lead_id) SELECT workspace_id,'FI','Files',user_id FROM memberships WHERE role='admin';
		INSERT INTO columns(project_id,name,category,color,position) SELECT id,'Todo','todo','#123456',1 FROM projects;
		INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		 SELECT p.workspace_id,p.id,n,'Issue',c.id,p.lead_id,n FROM projects p JOIN columns c ON c.project_id=p.id CROSS JOIN generate_series(1,2) n;
		INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id) SELECT workspace_id,project_id,id,reporter_id FROM issues;
		WITH page AS (INSERT INTO docs(workspace_id,project_id,title,created_by,updated_by)
		 SELECT workspace_id,id,'Page',lead_id,lead_id FROM projects RETURNING *)
		INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id)
		 SELECT workspace_id,project_id,id,version,title,'{}','',created_by FROM page;`)
	for _, user := range []string{"owner", "member", "admin", "viewer"} {
		token := sha256.Sum256([]byte(user))
		s.exec(`INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at) SELECT $1,m.workspace_id,u.id,now()+interval '1 day' FROM users u JOIN memberships m ON m.user_id=u.id WHERE u.name=$2`, token[:], user)
	}
	if err := s.pool.QueryRow(t.Context(), `SELECT '/api/v1/issues/'||i.id||'/attachments','/api/v1/docs/'||d.id||'/attachments' FROM issues i,docs d WHERE i.number=1`).Scan(&s.issue, &s.doc); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *site) exec(query string, args ...any) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, query, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) check(query string) {
	s.t.Helper()
	var ok bool
	if err := s.pool.QueryRow(s.t.Context(), query).Scan(&ok); err != nil || !ok {
		s.t.Fatalf("failed: %s (%v)", query, err)
	}
}

func (s *site) send(user, key string, r *http.Request, status int) *httptest.ResponseRecorder {
	s.t.Helper()
	if user != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: user})
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != status {
		s.t.Fatalf("%s %s: got %d, want %d: %s", r.Method, r.URL, w.Code, status, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "attachments/") || strings.Contains(w.Body.String(), "private failure") {
		s.t.Fatal("leaked storage details")
	}
	return w
}

func (s *site) request(user, method, path, key string, status int) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.send(user, key, httptest.NewRequest(method, path, strings.NewReader("{}")), status)
}

func (s *site) upload(path, key, name string, data []byte, status int) api.Attachment {
	s.t.Helper()
	w := s.send("owner", key, multipartRequest(s.t, path, name, "", data, false), status)
	var a api.Attachment
	if status == 201 {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Id == "" || a.Name != name || a.Author.Name != "owner" {
			s.t.Fatal("invalid upload response")
		}
	}
	return a
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (w *deadlineRecorder) SetReadDeadline(d time.Time) error  { w.read = d; return nil }
func (w *deadlineRecorder) SetWriteDeadline(d time.Time) error { w.write = d; return nil }

type wrappedWriter struct{ http.ResponseWriter }

func (w wrappedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestFileTransferDeadlines(t *testing.T) {
	s := setup(t)
	send := func(r *http.Request, status int) *deadlineRecorder {
		t.Helper()
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "owner"})
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		start := time.Now()
		s.mux.ServeHTTP(wrappedWriter{w}, r)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", r.Method, w.Code, status)
		}
		if w.write.Before(start.Add(2*transferTimeout)) || w.write.After(time.Now().Add(5*time.Minute)) {
			t.Fatalf("%s: unexpected write deadline %v", r.Method, w.write)
		}
		if r.Method == http.MethodPost {
			if w.read.Before(start.Add(transferTimeout)) || w.write.Sub(w.read) < transferTimeout {
				t.Fatalf("unexpected upload deadlines %v, %v", w.read, w.write)
			}
		} else if !w.read.IsZero() {
			t.Fatal("download extended the request body deadline")
		}
		return w
	}
	r := multipartRequest(t, s.issue, "note.txt", "", []byte("hello"), false)
	r.Header.Set("Idempotency-Key", "upload")
	var a api.Attachment
	if err := json.Unmarshal(send(r, 201).Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	send(httptest.NewRequest("GET", "/api/v1/attachments/"+a.Id+"/content", nil), 200)
}

type forbiddenBody struct{ t *testing.T }

func (f forbiddenBody) Read([]byte) (int, error) {
	f.t.Fatal("read request body before authorization")
	return 0, io.EOF
}

func TestPermissionsReplayAndRemoval(t *testing.T) {
	s := setup(t)
	for user, status := range map[string]int{"": 401, "viewer": 403} {
		r := multipartRequest(t, s.issue, "note.txt", "", nil, false)
		r.Body = io.NopCloser(forbiddenBody{t})
		s.send(user, "upload", r, status)
	}
	data := []byte("hello")
	a := s.upload(s.issue, "upload", "note.txt", data, 201)
	path := "/api/v1/attachments/" + a.Id
	if retry := s.upload(s.issue, "upload", "note.txt", data, 201); retry != a {
		t.Fatal("receipt changed")
	}
	s.upload(s.issue, "upload", "note.txt", []byte("world"), 409)
	s.upload(s.doc, "upload", "note.txt", data, 409)
	if s.store.puts != 1 {
		t.Fatal("replayed storage operation")
	}
	s.check(`SELECT (SELECT count(*) FROM issue_history)=1 AND (SELECT count(*) FROM notifications)=1 AND (SELECT count(*) FROM attachments)=1`)
	w := s.request("viewer", "GET", s.issue+"?limit=1", "", 200)
	var page api.AttachmentPage
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Total != 1 || page.PageCount != 1 || len(page.Items) != 1 || page.Items[0] != a {
		t.Fatal("incorrect page")
	}
	s.request("viewer", "GET", s.doc+"?limit=0", "", 400)
	w = s.request("viewer", "GET", path+"/content?inline=true", "", 200)
	if w.Body.String() != "hello" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal("unsafe content response")
	}
	// A lost response is still replayable during a storage outage. New
	// transfers must fail closed and must not allocate a staging row.
	online := s.mux
	s.mux = http.NewServeMux()
	Register(s.mux, s.pool, nil)
	s.upload(s.issue, "upload", "note.txt", data, 201)
	s.upload(s.issue, "new", "note.txt", data, 503)
	s.request("viewer", "GET", path+"/content", "", 503)
	s.check(`SELECT count(*)=1 FROM attachments`)
	s.mux = online
	s.exec(`UPDATE projects SET visibility='private'`)
	s.request("viewer", "GET", path+"/content", "", 404)
	s.request("owner", "GET", s.issue, "", 404)
	s.upload(s.issue, "upload", "note.txt", data, 404)
	s.exec(`UPDATE projects SET visibility='workspace'`)
	s.request("member", "DELETE", path, "delete", 403)
	s.request("viewer", "DELETE", path, "delete", 403)
	s.request("admin", "DELETE", path, "delete", 200)
	s.request("admin", "GET", path+"/content", "", 404)
	s.request("admin", "HEAD", path+"/content", "", 404)
	s.upload(s.issue, "upload", "note.txt", data, 404)
	if s.store.gets != 1 || s.store.deletes != 0 {
		t.Fatal("storage touched for hidden or removed file")
	}
	s.cleanup(true)
	s.request("admin", "DELETE", path, "delete", 200)
	s.request("admin", "DELETE", path, "different", 404)
	s.exec(`UPDATE memberships SET role='member' WHERE role='admin'`)
	s.request("admin", "DELETE", path, "delete", 403)
	s.check(`SELECT (SELECT count(*) FROM issue_history)=2 AND (SELECT count(*) FROM notifications)=1 AND state='deleted' FROM attachments`)
}

func TestRetainedImages(t *testing.T) {
	s := setup(t)
	pic := picture(t, 2)
	a := s.upload(s.doc, "upload", "image.png", pic, 201)
	path := "/api/v1/attachments/" + a.Id
	content := path + "/content?inline=true"
	if !a.Image || a.MediaType != "image/png" {
		t.Fatal("missing image metadata")
	}
	w := s.request("viewer", "HEAD", content, "", 200)
	if w.Body.Len() != 0 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline;") {
		t.Fatal("unsafe HEAD response")
	}
	s.exec(`INSERT INTO attachment_refs(project_id,attachment_id,doc_id,doc_version) SELECT project_id,id,doc_id,1 FROM attachments;
		INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id) SELECT workspace_id,project_id,id,2,title,'{}','',created_by FROM docs;
		UPDATE docs SET version=2`)
	s.request("owner", "DELETE", path, "remove", 409)
	s.exec(`UPDATE docs SET deleted_at=now()`)
	s.request("viewer", "GET", content, "", 404)
	s.exec(`INSERT INTO attachment_refs(project_id,attachment_id,issue_id) SELECT a.project_id,a.id,i.id FROM attachments a,issues i WHERE i.number=2`)
	w = s.request("viewer", "GET", content, "", 200)
	if !bytes.Equal(w.Body.Bytes(), pic) {
		t.Fatal("duplicate issue lost retained image")
	}
	s.exec(`UPDATE issues SET deleted_at=now();
		WITH page AS (INSERT INTO docs(workspace_id,project_id,title,created_by,updated_by)
		 SELECT workspace_id,id,'Copy',lead_id,lead_id FROM projects RETURNING *)
		INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id)
		 SELECT workspace_id,project_id,id,version,title,'{}','',created_by FROM page;
		INSERT INTO attachment_refs(project_id,attachment_id,doc_id,doc_version) SELECT a.project_id,a.id,d.id,1 FROM attachments a,docs d WHERE d.title='Copy'`)
	s.request("viewer", "GET", content, "", 200)
	s.exec(`UPDATE docs SET deleted_at=now()`)
	s.request("viewer", "GET", content, "", 404)
}
