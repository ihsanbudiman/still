package inbox_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/inbox"
	"still/internal/notify"
	"still/internal/testdb"
)

type site struct {
	t                                                             *testing.T
	pool                                                          *pgxpool.Pool
	mux                                                           *http.ServeMux
	workspace, project, author, reader, peer, issue, doc, comment string
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{t: t, pool: testdb.New(t), mux: http.NewServeMux()}
	inbox.Register(s.mux, s.pool)
	s.workspace = s.id("INSERT INTO workspaces(name) VALUES ('Synthetic') RETURNING id")
	member := func(role, name string) string {
		id := s.id("INSERT INTO users(name,email,password_hash) VALUES ($1,$1||'@example.test','unused') RETURNING id", name)
		s.exec("INSERT INTO memberships(workspace_id,user_id,role) VALUES($1,$2,$3)", s.workspace, id, role)
		hash := sha256.Sum256([]byte(id))
		s.exec("INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", hash[:], s.workspace, id)
		return id
	}
	s.author = member("member", "sender")
	s.reader = member("viewer", "reader")
	s.peer = member("admin", "peer")
	s.project = s.id("INSERT INTO projects(workspace_id,key,name,lead_id,visibility) VALUES ($1,'QA','Private room',$2,'private') RETURNING id", s.workspace, s.author)
	for _, u := range []string{s.author, s.reader} {
		s.exec("INSERT INTO project_access VALUES ($1,$2,$3)", s.workspace, s.project, u)
	}
	col := s.id("INSERT INTO columns(project_id,position,name,category,color) VALUES ($1,0,'Ready','todo','#555555') RETURNING id", s.project)
	s.issue = s.id("INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank) VALUES($1,$2,1,'Private task',$3,$4,100) RETURNING id", s.workspace, s.project, col, s.author)
	s.exec("INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id) SELECT $1,$2,$3,user_id FROM memberships WHERE workspace_id=$1", s.workspace, s.project, s.issue)
	s.comment = s.id(`INSERT INTO comments(workspace_id,project_id,issue_id,author_id,body)
   VALUES($1,$2,$3,$4,'{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hidden message"}]}]}') RETURNING id`, s.workspace, s.project, s.issue, s.author)
	s.doc = s.id(`WITH d AS (INSERT INTO docs(workspace_id,project_id,title,created_by,updated_by) VALUES ($1,$2,'Private page',$3,$3) RETURNING *)
   INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id)
   SELECT workspace_id,project_id,id,1,title,'{}','Private notes',created_by FROM d RETURNING doc_id`, s.workspace, s.project, s.author)
	return s
}

func (s *site) id(q string, args ...any) string {
	s.t.Helper()
	var id string
	if err := s.pool.QueryRow(s.t.Context(), q, args...).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	return id
}
func (s *site) exec(q string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.t.Context(), q, args...); err != nil {
		s.t.Fatal(err)
	}
}
func (s *site) deliver(events ...notify.Event) {
	s.t.Helper()
	err := pgx.BeginFunc(s.t.Context(), s.pool, func(tx pgx.Tx) error {
		return notify.Batch(s.t.Context(), tx, access.Actor{WorkspaceID: s.workspace, UserID: s.author}, s.project, events)
	})
	if err != nil {
		s.t.Fatal(err)
	}
}
func (s *site) request(as, method, path, key string, input any, status int, output any) string {
	s.t.Helper()
	raw, _ := json.Marshal(input)
	r := httptest.NewRequestWithContext(context.Background(), method, "/api/v1/inbox"+path, bytes.NewReader(raw))
	if as != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: as})
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != status {
		s.t.Fatalf("%s %s got %d want %d", method, path, w.Code, status)
	}
	if output != nil {
		if err := json.Unmarshal(w.Body.Bytes(), output); err != nil {
			s.t.Fatal(err)
		}
	}
	return w.Body.String()
}
func (s *site) read(as, filter string) api.InboxPage {
	s.t.Helper()
	var got api.InboxPage
	raw := s.request(as, "GET", filter, "", nil, 200, &got)
	if got.Items == nil || strings.Contains(raw, "Hidden message") || strings.Contains(raw, "Private notes") {
		s.t.Fatal("invalid or unbounded inbox payload")
	}
	return got
}
func (s *site) assertCount(n int64) {
	s.t.Helper()
	var count api.InboxCount
	s.request(s.reader, "GET", "/unread-count", "", nil, 200, &count)
	if count.Unread != n || s.read(s.reader, "").Unread != n {
		s.t.Fatalf("badge and list must both show %d, badge got %d", n, count.Unread)
	}
}

func TestDeliveryVisibilityAndRevocation(t *testing.T) {
	s := setup(t)
	s.request("", "GET", "", "", nil, 401, nil)
	for _, q := range []string{"?before=0", "?before=03", "?unread=yes", "?limit=101", "?limit=0", "?limit=2&limit=2", "?other=1", "/unread-count?q=1"} {
		s.request(s.reader, "GET", q, "", nil, 400, nil)
	}
	s.deliver(notify.Event{IssueID: s.issue, CommentID: s.comment, Kind: "comment", ReplyTo: s.reader, AssignedTo: s.reader, Watch: true, Mentions: []string{s.reader, s.reader, s.author, s.peer}},
		notify.Event{DocID: s.doc, Kind: "doc", OwnerID: s.reader})
	s.assertCount(2)
	items := s.read(s.reader, "").Items
	if len(items) != 2 || items[1].Kind != "mention" || items[1].CommentId == nil || *items[1].CommentId != s.comment || *items[1].IssueKey != "QA-1" || items[0].Title != "Private page" || items[0].DocId == nil || *items[0].DocId != s.doc || items[0].IssueKey != nil {
		t.Fatalf("inconsistent targets or duplicate delivery: %+v", items)
	}
	for _, u := range []string{s.author, s.peer} {
		if len(s.read(u, "").Items) != 0 {
			t.Fatal("unexpected self or private delivery")
		}
	}
	if s.id("SELECT count(*)::text FROM notifications") != "2" {
		t.Fatal("a denied recipient received a notification")
	}
	mark := api.InboxAction{Action: "read"}
	docPath := "/" + items[0].Id
	s.request(s.author, "PUT", docPath, "mark", mark, 404, nil)
	s.request(s.reader, "PUT", docPath, "mark", mark, 200, nil)
	s.assertCount(1)
	s.exec("UPDATE comments SET deleted_at=now() WHERE id=$1", s.comment)
	s.assertCount(0)
	if len(s.read(s.reader, "").Items) != 1 {
		t.Fatal("moderated comment still visible")
	}
	s.exec("DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", s.project, s.reader)
	if len(s.read(s.reader, "").Items) != 0 {
		t.Fatal("private page leaked")
	}
	s.request(s.reader, "PUT", docPath, "mark", mark, 404, nil)
	s.exec("INSERT INTO project_access VALUES($1,$2,$3)", s.workspace, s.project, s.reader)
	s.exec("UPDATE docs SET deleted_at=now() WHERE id=$1", s.doc)
	s.request(s.reader, "PUT", docPath, "mark", mark, 404, nil)
	s.deliver(notify.Event{IssueID: s.issue, Kind: "updated", Watch: true})
	s.assertCount(1)
	s.exec("UPDATE issues SET deleted_at=now() WHERE id=$1", s.issue)
	s.assertCount(0)
	s.exec("UPDATE memberships SET active=false WHERE user_id=$1", s.reader)
	s.request(s.reader, "GET", "", "", nil, 401, nil)
}

func TestPersonalReadBoundariesDismissAndReplay(t *testing.T) {
	s := setup(t)
	event := notify.Event{IssueID: s.issue, Kind: "updated", Watch: true}
	s.deliver(event, event, event)
	first := s.read(s.reader, "?limit=2")
	if first.NextBefore == nil || len(first.Items) != 2 || first.Unread != 3 {
		t.Fatal(first)
	}
	second := s.read(s.reader, "?limit=2&before="+*first.NextBefore)
	if second.NextBefore != nil || len(second.Items) != 1 || second.Items[0].Id == first.Items[1].Id {
		t.Fatal(second)
	}
	s.deliver(event)
	batch := api.InboxReadAll{Through: first.Through}
	var result api.BatchResult
	s.request(s.reader, "POST", "/read-all", "all", batch, 200, &result)
	if result.AffectedCount != 3 {
		t.Fatal("new delivery was marked read")
	}
	s.assertCount(1)
	path := "/" + first.Items[1].Id
	apply := func(key, action string, status int) {
		t.Helper()
		s.request(s.reader, "PUT", path, key, api.InboxAction{Action: action}, status, nil)
	}
	apply("unread", "unread", 200)
	apply("unread", "read", 409)
	apply("invalid", "toggle", 400)
	s.request(s.reader, "POST", "/read-all", "all", batch, 200, &result)
	s.assertCount(2)
	if len(s.read(s.reader, "?unread=true").Items) != 2 {
		t.Fatal("unread filter applied too late")
	}
	apply("dismiss", "dismiss", 200)
	s.assertCount(1)
	apply("restore", "restore", 200)
	apply("dismiss", "dismiss", 200)
	s.assertCount(2)
	if s.id("SELECT revision::text FROM projects WHERE id=$1", s.project) != "1" {
		t.Fatal("personal read advanced project revision")
	}
}

func TestReadAllExcludesLateCommitFromOtherProject(t *testing.T) {
	s := setup(t)
	ctx := t.Context()
	s.deliver(notify.Event{IssueID: s.issue, AssignedTo: s.reader})
	project := s.id("INSERT INTO projects(workspace_id,key,name,lead_id,visibility) VALUES ($1,'UX','Shared room',$2,'workspace') RETURNING id", s.workspace, s.author)
	col := s.id("INSERT INTO columns(project_id,position,name,category,color) VALUES ($1,0,'Ready','todo','#555555') RETURNING id", project)
	issue := s.id("INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank) VALUES($1,$2,1,'Other project',$3,$4,100) RETURNING id", s.workspace, project, col, s.author)
	deliver := func(tx pgx.Tx, project, issue string) {
		t.Helper()
		if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id=$1 FOR UPDATE", project); err != nil {
			t.Fatal(err)
		}
		if err := notify.Send(ctx, tx, access.Actor{WorkspaceID: s.workspace, UserID: s.author}, project, notify.Event{IssueID: issue, AssignedTo: s.reader}); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Rollback(ctx)
	deliver(pending, s.project, s.issue)
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		deliver(tx, project, issue)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := s.read(s.reader, "?limit=1")
	if len(snapshot.Through) != 2 || snapshot.Unread != 2 {
		t.Fatalf("snapshot boundaries missing: %+v", snapshot)
	}
	if err := pending.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	s.assertCount(3)
	var result api.BatchResult
	s.request(s.reader, "POST", "/read-all", "captured", api.InboxReadAll{Through: snapshot.Through}, 200, &result)
	if result.AffectedCount != 2 {
		t.Fatalf("marked %d rows from a two-notification snapshot", result.AffectedCount)
	}
	remaining := s.read(s.reader, "?unread=true")
	if remaining.Unread != 1 || len(remaining.Items) != 1 || remaining.Items[0].ProjectKey != "QA" {
		t.Fatal("late delivery lost")
	}
	for _, v := range []string{"0", "-1", "01", "9223372036854775808", "x"} {
		s.request(s.reader, "POST", "/read-all", "invalid-"+v, api.InboxReadAll{Through: []string{v}}, 400, nil)
	}
}
