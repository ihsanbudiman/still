package tools_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpserver"
	"still/internal/testdb"
	"still/internal/tools"
)

const origin = "https://still.test"

// Only the object store is substituted, as in the HTTP permission matrix.
type memoryStore map[string][]byte

func (s memoryStore) Put(_ context.Context, key string, data []byte) error {
	s[key] = bytes.Clone(data)
	return nil
}

func (s memoryStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	if data, ok := s[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return nil, os.ErrNotExist
}

func (s memoryStore) Delete(_ context.Context, key string) error {
	delete(s, key)
	return nil
}

type args = map[string]any

type bench struct {
	t      *testing.T
	db     *pgxpool.Pool
	app    *httpserver.Application
	exec   *tools.Executor
	ran    map[string]bool // Operations that succeeded.
	called map[string]bool // Tools that succeeded.
	keys   int
}

var everyScope = []tools.Scope{tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin}

func newBench(t *testing.T) *bench {
	t.Helper()
	db := testdb.New(t)
	b := &bench{t: t, db: db, ran: map[string]bool{}, called: map[string]bool{}}
	// hidden is an admin without access to the project, gone is deactivated.
	b.sql(`INSERT INTO workspaces(name) VALUES ('Home'),('Elsewhere');
		INSERT INTO users(name,email,password_hash)
		SELECT n,n||'@example.test','unused' FROM unnest(ARRAY['admin','member','viewer','peer','hidden','gone','outside']) n;
		INSERT INTO memberships(workspace_id,user_id,role,active)
		SELECT w.id,u.id,CASE WHEN u.name IN ('admin','hidden','gone','outside') THEN 'admin' WHEN u.name='member' THEN 'member' ELSE 'viewer' END,u.name<>'gone'
		FROM users u JOIN workspaces w ON (u.name='outside')=(w.name='Elsewhere');
		INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		SELECT sha256(convert_to(u.name,'UTF8')),m.workspace_id,u.id,now()+interval '1 hour'
		FROM memberships m JOIN users u ON u.id=m.user_id;`)
	dir := t.TempDir()
	page := `<!doctype html><html><head></head><body><script>1</script></body></html>`
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { web.Close() })
	b.app, err = httpserver.NewApplication(web, "tools", db.Ping, db, origin, nil, memoryStore{})
	if err != nil {
		t.Fatal(err)
	}
	routes := http.NewServeMux()
	for _, id := range tools.OperationIDs() {
		method, path := tools.Operation(id)
		routes.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			b.app.API.ServeHTTP(w, r)
			b.ran[id] = true
		})
	}
	b.exec = tools.New(routes)
	return b
}

func (b *bench) sql(query string, values ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(b.t.Context(), query, values...); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) value(query string, values ...any) string {
	b.t.Helper()
	var out string
	if err := b.db.QueryRow(b.t.Context(), query, values...).Scan(&out); err != nil {
		b.t.Fatalf("%s: %v", query, err)
	}
	return out
}

func (b *bench) user(name string) string {
	b.t.Helper()
	return b.value(`SELECT id FROM users WHERE name=$1`, name)
}

func (b *bench) principal(name string) auth.Principal {
	b.t.Helper()
	workspace := b.value(`SELECT workspace_id FROM memberships m JOIN users u ON u.id=m.user_id WHERE u.name=$1`, name)
	return auth.CredentialPrincipal(workspace, b.user(name), func(context.Context, auth.Querier) (bool, error) { return true, nil })
}

func (b *bench) call(actor, tool, key string, in args) tools.Result {
	b.t.Helper()
	data, err := json.Marshal(in)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.exec.Run(b.t.Context(), tools.Call{
		Tool: tool, Arguments: data, Principal: b.principal(actor), Scopes: everyScope, Origin: change.MCP, Key: key,
	})
}

func (b *bench) nextKey() string { b.keys++; return fmt.Sprintf("bench-%d", b.keys) }

func (b *bench) refused(actor, tool, code string, in args) {
	b.t.Helper()
	result := b.call(actor, tool, b.nextKey(), in)
	if result.Err == nil || result.Err.Code != code || len(result.Completed) != 0 || result.Content != nil {
		b.t.Fatalf("%s as %s: want %s, got %+v %s", tool, actor, code, result.Err, result.Content)
	}
}

// These answer an admin without project access normally, or are not about one.
var workspaceWide = []string{"get_context", "create_project", "search", "get_inbox", "update_inbox"}

// do first proves that people who may not use the tool are refused, with the
// same live IDs and versions, and then runs it as the admin. A change is sent
// twice with one key and must happen once.
func (b *bench) do(tool string, in args) value {
	b.t.Helper()
	entry, ok := tools.Find(tool)
	if !ok {
		b.t.Fatalf("unknown tool %s", tool)
	}
	b.refused("gone", tool, "unauthorized", in)
	if entry.Role != "viewer" {
		b.refused("viewer", tool, "forbidden", in)
	}
	if entry.Role == "admin" {
		b.refused("member", tool, "forbidden", in)
	}
	if entry.Area != tools.Administration && !slices.Contains(workspaceWide, tool) {
		b.refused("hidden", tool, "not_found", in)
		b.refused("outside", tool, "not_found", in)
	}
	key := b.nextKey()
	result := b.call("admin", tool, key, in)
	if result.Err != nil {
		b.t.Fatalf("%s: %+v", tool, result.Err)
	}
	if entry.Writes() == (len(result.Completed) == 0) {
		b.t.Fatalf("%s completed %v", tool, result.Completed)
	}
	if entry.Writes() {
		again := b.call("admin", tool, key, in)
		if again.Err != nil || !bytes.Equal(again.Content, result.Content) {
			b.t.Fatalf("%s: a retry answered %+v %s instead of %s", tool, again.Err, again.Content, result.Content)
		}
	}
	b.called[tool] = true
	return b.parse(result.Content)
}

// value walks a decoded result, failing the test on a wrong turn.
type value struct {
	t *testing.T
	v any
}

func (b *bench) parse(data []byte) value {
	b.t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var out any
	if err := d.Decode(&out); err != nil {
		b.t.Fatalf("%v in %s", err, data)
	}
	return value{b.t, out}
}

func (v value) at(path ...any) value {
	v.t.Helper()
	for _, step := range path {
		var next any
		var ok bool
		switch step := step.(type) {
		case string:
			object, _ := v.v.(map[string]any)
			next, ok = object[step]
		case int:
			list, _ := v.v.([]any)
			if ok = step < len(list); ok {
				next = list[step]
			}
		}
		if !ok {
			v.t.Fatalf("nothing at %v in %v", path, v.v)
		}
		v.v = next
	}
	return v
}

func (v value) str() string {
	v.t.Helper()
	s, ok := v.v.(string)
	if !ok {
		v.t.Fatalf("%v is not text", v.v)
	}
	return s
}

func (v value) list() []any { list, _ := v.v.([]any); return list }

const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// The whole registry against the real API and PostgreSQL.
func TestEveryToolRuns(t *testing.T) {
	b := newBench(t)
	project := "PX"
	// Everything except the project itself needs it to exist.
	b.administration()
	revision := func() any { return b.do("get_project", args{"project": project, "summaryOnly": true}).at("revision").v }
	p := b.do("create_project", args{"key": project, "name": "Private", "leadId": b.user("viewer"), "visibility": "private"})
	b.sql(`INSERT INTO project_access(workspace_id,project_id,user_id) SELECT workspace_id,id,$1 FROM projects WHERE key='PX'`, b.user("member"))
	b.do("set_project_access", args{"project": project, "userId": b.user("peer"), "granted": true, "expectedRevision": p.at("revision").v})
	settings := b.do("get_project_settings", args{"project": project})
	b.do("update_project_settings", args{"project": project, "name": "Changed", "color": "#123456", "leadId": b.user("viewer"),
		"visibility": "private", "expectedRevision": settings.at("project", "revision").v})
	if len(b.do("get_context", args{}).at("projects").list()) != 1 {
		t.Fatal("the project is missing from the context")
	}

	// Boards and columns.
	setup := b.do("get_project", args{"project": project})
	columns := setup.at("columns")
	workflow := func() any { return b.do("get_project", args{"project": project}).at("workflowVersion").v }
	all := args{"kind": "all"}
	board := b.do("save_board", args{"project": project, "name": "Iteration", "kind": "sprint", "scope": all})
	board = b.do("save_board", args{"project": project, "boardId": board.at("id").v, "name": "Flow", "kind": "flow", "scope": all, "expectedVersion": board.at("version").v})
	b.do("delete_board", args{"project": project, "boardId": board.at("id").v, "expectedVersion": board.at("version").v})
	column := b.do("save_column", args{"project": project, "action": "create", "name": "Review", "category": "active", "wipLimit": nil, "expectedWorkflowVersion": workflow()})
	b.do("save_column", args{"project": project, "action": "update", "columnId": column.at("id").v, "name": "Reviewing", "category": "active", "wipLimit": 5, "expectedWorkflowVersion": workflow()})
	order := []any{column.at("id").v}
	for i := range columns.list() {
		order = append(order, columns.at(i, "id").v)
	}
	b.do("save_column", args{"project": project, "action": "reorder", "columnIds": order, "expectedWorkflowVersion": workflow()})
	impact := b.do("get_column_impact", args{"project": project, "columnId": column.at("id").v})
	b.do("delete_column", args{"project": project, "columnId": column.at("id").v,
		"expectedWorkflowVersion": impact.at("workflowVersion").v, "expectedProjectRevision": impact.at("projectRevision").v})

	// Issues.
	label := b.do("manage_labels_releases", args{"project": project, "kind": "label", "name": "Urgent"})
	b.do("manage_labels_releases", args{"project": project, "kind": "release", "name": "1.0"})
	b.do("delete_label", args{"project": project, "labelId": label.at("id").v})
	source := "Ask {{mention:" + b.user("viewer") + "}} about:\n\n- one\n- **two**"
	issue := b.do("create_issue", args{"project": project, "title": "Needle", "columnId": columns.at(0, "id").v, "description": source, "estimateMinutes": 90})
	read := func() value {
		return b.do("get_issue", args{"issue": "PX-1", "include": []string{"links", "watchers"}})
	}
	if got := read().at("issue", "body").str(); got != source {
		t.Fatalf("the description came back as %q", got)
	}
	if len(b.do("search", args{"q": "Needle", "project": project}).list()) != 1 {
		t.Fatal("search missed the issue")
	}
	b.do("query_issues", args{"project": project, "q": "needle", "sort": "title", "flagged": false})
	b.do("query_issues", args{"project": project, "all": true})
	b.do("update_issue", args{"issue": "PX-1", "changes": []args{{"field": "title", "expected": "Needle", "value": "Revised"}},
		"description": "Changed", "expectedBodyVersion": issue.at("bodyVersion").v, "estimateMinutes": 120, "expectedEstimateMinutes": 90})
	b.do("get_board", args{"boardId": setup.at("boards", 0, "id").v})
	b.do("move_issue", args{"issue": "PX-1", "to": "column", "columnId": columns.at(1, "id").v, "expectedPositionVersion": read().at("issue", "positionVersion").v})
	b.do("create_issue", args{"duplicateOf": "PX-1"})
	b.do("link_issues", args{"action": "link_issue", "issue": "PX-1", "target": "PX-2", "kind": "relates"})
	link := read().at("links", "issues", 0)
	b.do("link_issues", args{"action": "change_kind", "issue": "PX-1", "linkId": link.at("id").v, "expected": "relates", "kind": "blocks"})
	b.do("unlink_issues", args{"linkId": link.at("id").v})
	second := b.do("get_issue", args{"issue": "PX-2"}).at("issue", "id").v
	batch := b.do("delete_issue", args{"issueId": second})
	b.do("restore_issues", args{"batchId": batch.at("batchId").v})
	b.do("bulk_update_issues", args{"project": project, "action": "edit", "items": []args{{"id": second, "changes": []args{{"field": "flagged", "expected": false, "value": true}}}}})

	// Sprints.
	sprint := args{"name": "Sprint 1", "goal": "", "startDate": "2020-01-01", "endDate": "2020-01-14", "timezone": "UTC", "nonWorkingDays": []int{6, 7}}
	with := func(extra args) args {
		out := args{}
		for _, part := range []args{sprint, extra} {
			for name, v := range part {
				out[name] = v
			}
		}
		return out
	}
	plan := b.do("save_sprint", with(args{"project": project}))
	plan = b.do("save_sprint", with(args{"project": project, "goal": "Ship", "sprintId": plan.at("id").v, "expectedVersion": plan.at("version").v}))
	b.do("move_issue", args{"issue": "PX-1", "to": "sprint", "sprintId": plan.at("id").v, "expectedSprintId": nil, "expectedPositionVersion": read().at("issue", "positionVersion").v})
	plan = b.do("start_sprint", with(args{"goal": "Ship", "sprintId": plan.at("id").v, "expectedVersion": plan.at("version").v, "expectedProjectRevision": revision()}))
	b.do("get_burndown", args{"sprintId": plan.at("id").v})
	b.do("get_timeline", args{"project": project})
	b.do("complete_sprint", args{"sprintId": plan.at("id").v, "carryToSprintId": nil, "expectedVersion": plan.at("version").v, "expectedProjectRevision": revision()})
	plan = b.do("save_sprint", with(args{"project": project, "name": "Sprint 2"}))
	b.do("delete_sprint", args{"project": project, "sprintId": plan.at("id").v, "expectedVersion": plan.at("version").v, "expectedProjectRevision": revision()})

	b.collaboration()
	b.documents()
	b.files()

	b.do("get_issue_activity", args{"kind": "history", "issue": "PX-1"})
	b.do("get_issue_development", args{"issue": "PX-1"})
	for _, id := range tools.OperationIDs() {
		if !b.ran[id] {
			t.Errorf("%s was never reached through a tool", id)
		}
	}
	for _, tool := range tools.All() {
		if !b.called[tool.Name] {
			t.Errorf("%s never ran", tool.Name)
		}
	}
	// Every change above says where it came from.
	for _, query := range []string{
		`SELECT coalesce(string_agg(DISTINCT source,','),'') FROM issue_history WHERE source NOT LIKE 'mcp%'`,
		`SELECT coalesce(string_agg(DISTINCT source,','),'') FROM sprint_events WHERE source NOT LIKE 'mcp%'`,
	} {
		if others := b.value(query); others != "" {
			t.Errorf("changes recorded as %s", others)
		}
	}
}

func (b *bench) administration() {
	peer := b.user("peer")
	workspace := b.do("get_admin", args{"view": "workspace"})
	b.do("update_workspace", args{"name": "Renamed", "timezone": "Asia/Jakarta", "weekStart": "sunday", "expectedVersion": workspace.at("version").v})
	version := func() any {
		return b.do("get_admin", args{"view": "people", "q": "peer@"}).at("items", 0, "version").v
	}
	b.do("change_member_role", args{"userId": peer, "role": "member", "expectedVersion": version()})
	b.do("set_member_active", args{"userId": peer, "active": false, "expectedVersion": version()})
	if state := b.value(`SELECT role||' '||active FROM memberships WHERE user_id=$1`, peer); state != "member false" {
		b.t.Fatalf("the role or state was overwritten: %s", state)
	}
	b.do("set_member_active", args{"userId": peer, "active": true, "expectedVersion": version()})
	// Links and requests come from people, so they are created directly.
	b.send("admin", "POST", "/api/v1/admin/handoffs", `{"kind":"invite","email":"new@example.test","role":"viewer","tokenDigest":"`+strings.Repeat("ab", 32)+`"}`, 201)
	b.send("", "POST", "/api/v1/auth/requests", `{"email":"peer@example.test","kind":"reset"}`, 204)
	for kind, state := range map[string]string{"link": "invited", "request": "requests"} {
		entry := b.do("get_admin", args{"view": "people", "state": state}).at("items", 0, "id").v
		b.do("revoke_access", args{"kind": kind, "id": entry})
	}
	for _, view := range []string{"members", "roles", "projects", "activity", "operations"} {
		b.do("get_admin", args{"view": view})
	}
}

func (b *bench) collaboration() {
	b.do("set_watching", args{"issue": "PX-1", "watching": true})
	comment := b.do("save_comment", args{"target": "issue", "issue": "PX-1", "text": "First"})
	b.do("save_comment", args{"target": "issue", "issue": "PX-1", "text": "Reply", "replyTo": comment.at("id").v})
	b.do("get_issue_activity", args{"kind": "comments", "issue": "PX-1", "direction": "asc"})
	b.do("get_issue_activity", args{"kind": "replies", "commentId": comment.at("id").v})
	b.do("respond_to_comment", args{"action": "react", "commentId": comment.at("id").v, "emoji": "👍", "active": true})
	comment = b.do("save_comment", args{"target": "edit", "commentId": comment.at("id").v, "expectedVersion": comment.at("version").v, "text": "Edited"})
	b.do("delete_comment", args{"commentId": comment.at("id").v, "expectedVersion": comment.at("version").v})
	work := b.do("save_worklog", args{"issue": "PX-1", "minutes": 30, "workedOn": "2024-02-29"})
	work = b.do("save_worklog", args{"worklogId": work.at("id").v, "expectedVersion": work.at("version").v, "minutes": 45, "workedOn": "2024-02-29", "note": "Longer"})
	b.do("get_issue_activity", args{"kind": "worklogs", "issue": "PX-1"})
	b.do("delete_worklog", args{"worklogId": work.at("id").v, "expectedVersion": work.at("version").v})

	b.sql(`INSERT INTO notifications(workspace_id,project_id,recipient_id,actor_id,issue_id,kind)
		SELECT i.workspace_id,i.project_id,$1,$2,i.id,'updated' FROM issues i,generate_series(1,3) WHERE i.number=1`, b.user("admin"), b.user("member"))
	inbox := b.do("get_inbox", args{"unread": true, "limit": 10})
	first, next := inbox.at("items", 0, "id").v, inbox.at("items", 1, "id").v
	b.do("update_inbox", args{"action": "read", "ids": []any{first, next}})
	b.do("update_inbox", args{"action": "read_all", "through": inbox.at("through").v})
	if unread := b.do("get_inbox", args{"countOnly": true}).at("unread").v; fmt.Sprint(unread) != "0" {
		b.t.Fatalf("%v notifications are still unread", unread)
	}
}

func (b *bench) documents() {
	page := b.do("save_doc", args{"action": "create", "project": "PX", "title": "Notes", "text": "# Plan\n\nAlpha and beta, then alpha."})
	id := page.at("id").v
	b.do("list_docs", args{"project": "PX", "q": "beta"})
	b.do("get_doc", args{"docId": id, "view": "summary"})
	b.do("link_issues", args{"action": "link_doc", "issue": "PX-1", "docId": id})
	b.do("unlink_issues", args{"issue": "PX-1", "docId": id})
	b.do("save_comment", args{"target": "page", "docId": id, "text": "About the page"})
	thread := b.do("save_comment", args{"target": "passage", "docId": id, "sourceVersion": page.at("version").v, "quote": "beta", "text": "Which one?"})
	if quote := b.do("get_doc", args{"docId": id, "view": "comments", "kind": "inline"}).at("items", 0, "anchor", "quote").str(); quote != "beta" {
		b.t.Fatalf("the comment sits on %q", quote)
	}
	b.do("respond_to_comment", args{"action": "resolve", "commentId": thread.at("id").v, "expected": false, "resolved": true})

	// What a model reads can be sent back unchanged except for its edit.
	current := b.do("get_doc", args{"docId": id})
	text := current.at("body").str() + "\n\n{{issue:" + b.value(`SELECT id FROM issues WHERE number=1`) + "}}"
	page = b.do("save_doc", args{"action": "save", "docId": id, "title": "Notes", "text": text, "expectedVersion": current.at("page", "version").v})
	if got := b.do("get_doc", args{"docId": id}).at("body").str(); got != text {
		b.t.Fatalf("the page came back as %q, not %q", got, text)
	}
	b.do("get_doc", args{"docId": id, "view": "versions"})
	b.do("get_doc", args{"docId": id, "view": "version", "version": 1})
	page = b.do("save_doc", args{"action": "restore", "docId": id, "sourceVersion": 1, "expectedVersion": page.at("version").v})
	twin := b.do("save_doc", args{"action": "duplicate", "docId": id, "expectedVersion": page.at("version").v})
	b.do("save_doc", args{"action": "move", "docId": twin.at("id").v, "parentId": id, "expectedParentId": nil})
	b.do("delete_doc", args{"docId": twin.at("id").v, "expectedVersion": twin.at("version").v})

	file := b.do("upload_attachment", args{"docId": id, "name": "dot.png", "base64": png})
	b.do("list_attachments", args{"docId": id})
	b.do("save_doc", args{"action": "save", "docId": id, "title": "Notes", "text": "{{image:" + file.at("id").str() + "}}", "expectedVersion": page.at("version").v})
	image := b.call("viewer", "read_attachment", "", args{"attachmentId": file.at("id").v})
	want, _ := base64.StdEncoding.DecodeString(png)
	if image.Err != nil || image.File == nil || image.File.MediaType != "image/png" || image.File.Name != "dot.png" || !bytes.Equal(image.File.Data, want) {
		b.t.Fatalf("unexpected image: %+v %s", image.Err, image.Content)
	}
	b.refused("admin", "delete_attachment", "attachment_in_use", args{"attachmentId": file.at("id").v})
}

func (b *bench) files() {
	file := b.do("upload_attachment", args{"issue": "PX-1", "name": "naïve log.txt", "text": "ééabc"})
	b.do("list_attachments", args{"issue": "PX-1"})
	part := b.do("read_attachment", args{"attachmentId": file.at("id").v, "limit": 3})
	if part.at("text").str() != "ééa" || fmt.Sprint(part.at("nextOffset").v) != "3" || part.at("name").str() != "naïve log.txt" {
		b.t.Fatalf("unexpected part: %v", part.v)
	}
	b.do("delete_attachment", args{"attachmentId": file.at("id").v})

	csv := args{"project": "PX", "csv": "Issue Key,Summary\nPX-42,Imported"}
	preview := b.do("preview_csv_import", csv)
	apply := args{"previewId": preview.at("previewId").v, "expectedRevision": preview.at("revision").v}
	for name, v := range csv {
		apply[name] = v
	}
	b.do("apply_csv_import", apply)
	export := b.do("export_csv", args{"project": "PX", "scope": "filtered", "filters": args{"q": "Imported"}})
	if text := export.at("csv").str(); !strings.Contains(text, "PX-42") || strings.Contains(text, "PX-1,") {
		b.t.Fatalf("unexpected export: %s", text)
	}
	b.do("export_csv", args{"project": "PX", "scope": "all", "previewOnly": true})
}

func (b *bench) send(actor, method, path, body string, want int) {
	b.t.Helper()
	r := httptest.NewRequestWithContext(b.t.Context(), method, path, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", b.nextKey())
	if actor != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
	}
	w := httptest.NewRecorder()
	b.app.ServeHTTP(w, r)
	if w.Code != want {
		b.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
}
