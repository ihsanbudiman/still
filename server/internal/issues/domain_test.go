package issues_test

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
	"still/internal/issues"
	"still/internal/projects"
	"still/internal/testdb"
)

type account struct{ id, workspace string }

type site struct {
	db    *pgxpool.Pool
	mux   *http.ServeMux
	admin account
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{db: testdb.New(t), mux: http.NewServeMux()}
	projects.Register(s.mux, s.db)
	issues.Register(s.mux, s.db)
	s.admin = s.person(t, "", "admin")
	return s
}

func (s *site) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *site) person(t *testing.T, workspace, role string) account {
	t.Helper()
	if workspace == "" {
		if err := s.db.QueryRow(t.Context(), "INSERT INTO workspaces(name) VALUES ('Test') RETURNING id").Scan(&workspace); err != nil {
			t.Fatal(err)
		}
	}
	var id string
	err := s.db.QueryRow(t.Context(), `INSERT INTO users(name,email,password_hash)
		VALUES ($1, gen_random_uuid()::text || '@example.test', 'unused') RETURNING id`, role).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	s.exec(t, "INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)", workspace, id, role)
	digest := sha256.Sum256([]byte(id))
	s.exec(t, `INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		VALUES ($1,$2,$3,now()+interval '1 hour')`, digest[:], workspace, id)
	return account{id, workspace}
}

type response struct {
	status int
	body   string
}

func (s *site) request(a account, path, key string, input any) response {
	method := http.MethodGet
	if input != nil {
		method = http.MethodPost
	}
	return s.send(a, method, path, key, input)
}

func (s *site) send(a account, method, path, key string, input any) response {
	var data []byte
	if input != nil {
		var err error
		data, err = json.Marshal(input)
		if err != nil {
			panic(err)
		}
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(data))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: a.id})
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return response{w.Code, w.Body.String()}
}

func expect(t *testing.T, got response, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("got %d, want %d: %.400s", got.status, want, got.body)
	}
	if want >= 400 {
		var p api.APIError
		if err := json.Unmarshal([]byte(got.body), &p); err != nil || p.Code == "" || p.Message == "" {
			t.Fatalf("invalid error response: %.400s", got.body)
		}
	}
}

func decode[T any](t *testing.T, got response, want int) T {
	t.Helper()
	expect(t, got, want)
	var value T
	if err := json.Unmarshal([]byte(got.body), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func boardPath(p api.Project) string { return "/boards/" + p.DefaultBoardId + "/cards" }
func movePath(i api.Issue) string    { return "/issues/" + i.Id + "/move" }

func (s *site) project(t *testing.T, key string, lead account, visibility api.Visibility) api.Board {
	t.Helper()
	p := decode[api.Project](t, s.request(s.admin, "/projects", key, api.CreateProjectInput{
		Key: key, Name: "Test", LeadId: lead.id, Visibility: visibility,
	}), 201)
	return decode[api.Board](t, s.request(s.admin, boardPath(p), "", nil), 200)
}

func (s *site) card(t *testing.T, b api.Board, title string, column int) api.Issue {
	t.Helper()
	return decode[api.Issue](t, s.request(s.admin, "/projects/"+b.Project.Key+"/issues", fmt.Sprintf("%x", sha256.Sum256([]byte(title))),
		api.CreateIssueInput{Title: title, ColumnId: b.Columns[column].Id}), 201)
}

func (s *site) counts(t *testing.T, project string, created, moves int) {
	t.Helper()
	var next, revision, rows, ranks, history, retries int
	err := s.db.QueryRow(t.Context(), `SELECT p.next_issue_no, p.revision,
		(SELECT count(*) FROM issues WHERE project_id = p.id),
		(SELECT count(DISTINCT rank) FROM issues WHERE project_id = p.id),
		(SELECT count(*) FROM issue_history WHERE project_id = p.id),
		(SELECT count(*) FROM idempotency_keys WHERE project_id = p.id)
		FROM projects p WHERE id = $1`, project).Scan(&next, &revision, &rows, &ranks, &history, &retries)
	if err != nil {
		t.Fatal(err)
	}
	if next != created+1 || revision != created+moves+1 || rows != created || ranks != rows ||
		history != created+moves || retries != revision {
		t.Fatalf("next=%d revision=%d rows=%d ranks=%d history=%d retries=%d", next, revision, rows, ranks, history, retries)
	}
}

func TestBoardRoundTripAndReplays(t *testing.T) {
	s := setup(t)
	a := s.admin
	if r := s.request(a, "/projects", "", nil); r.status != 200 || strings.TrimSpace(r.body) != "[]" {
		t.Fatalf("expected empty projects: %+v", r)
	}
	in := api.CreateProjectInput{Key: "wP", Name: "  Test  ", LeadId: a.id, Visibility: api.Workspace}
	first := s.request(a, "/projects", "project", in)
	p := decode[api.Project](t, first, 201)
	if p.Key != "WP" || p.Name != "Test" || p.Lead.Id != a.id || p.Revision != 1 {
		t.Fatal(p)
	}
	if replay := s.request(a, "/projects", "project", in); first != replay {
		t.Fatal("project replay differs")
	}
	expect(t, s.request(a, "/projects", "different", in), 409)
	b := decode[api.Board](t, s.request(a, boardPath(p), "", nil), 200)
	if b.Project != p || b.Kind != api.Flow || len(b.Columns) != 4 || b.Cards == nil || len(b.Cards) != 0 || len(b.People) != 1 {
		t.Fatal(b)
	}
	for j, name := range []string{"To do", "In progress", "In review", "Done"} {
		if b.Columns[j].Name != name || b.Columns[j].Position != j {
			t.Fatal(b.Columns)
		}
	}
	create := api.CreateIssueInput{Title: " First  ", ColumnId: b.Columns[0].Id, AssigneeId: &a.id}
	const path = "/projects/WP/issues"
	// Discard the response after commit; the exact retry must recover it.
	s.request(a, path, "one", create)
	recovered := s.request(a, path, "one", create)
	one := decode[api.Issue](t, recovered, 201)
	if one.Key != "WP-1" || one.Title != "First" || one.PositionVersion != 1 || one.Type != api.Task ||
		one.Priority != api.Medium || one.DoneAt != nil || one.Assignee == nil || one.Assignee.Id != a.id {
		t.Fatal(one)
	}
	two := s.card(t, b, "second", 1)
	move := api.MoveIssueInput{ColumnId: two.ColumnId, ExpectedPositionVersion: 1,
		BeforeId: &two.Id, BeforePositionVersion: &two.PositionVersion}
	moved := s.request(a, movePath(one), "move", move)
	result := decode[api.Issue](t, moved, 200)
	if result.PositionVersion != 2 || result.ColumnId != two.ColumnId {
		t.Fatal(result)
	}
	if replay := s.request(a, movePath(one), "move", move); replay != moved {
		t.Fatal("move replay differs")
	}
	if replay := s.request(a, path, "one", create); replay != recovered {
		t.Fatal("issue replay must return original state")
	}
	create.Title = "Other"
	expect(t, s.request(a, path, "one", create), 409)
	expect(t, s.request(a, movePath(one), "one", move), 409)
	expect(t, s.request(a, movePath(two), "move", move), 409)
	b = decode[api.Board](t, s.request(a, boardPath(p), "", nil), 200)
	items := decode[[]api.Issue](t, s.request(a, path, "", nil), 200)
	item := decode[api.Issue](t, s.request(a, path+"/1", "", nil), 200)
	summary := func(i api.Issue) api.Issue {
		if i.Body == nil || i.Children == nil || len(*i.Children) != 0 || i.DescendantCount == nil || *i.DescendantCount != 0 {
			t.Fatal("expected detail on single-issue response")
		}
		i.Body, i.Children, i.DescendantCount = nil, nil, nil
		return i
	}
	if !reflect.DeepEqual(items, []api.Issue{summary(result), summary(two)}) || !reflect.DeepEqual(item, result) ||
		!reflect.DeepEqual(items, b.Cards) || b.Project.Revision != 4 {
		t.Fatal("board, list and detail diverged")
	}
	expect(t, s.request(a, path+"/3", "", nil), 404)
	s.counts(t, p.Id, 2, 1)

	var records int
	err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM issue_history
		WHERE actor_id=$1 AND source='api' AND issue_id=$2 AND issue_key='WP-1' AND title='First'
		AND ((action='create' AND before_state IS NULL AND after_state->>'column_id'=$3)
			OR (action='move' AND before_state->>'column_id'=$3 AND after_state->>'column_id'=$4))`,
		a.id, one.Id, one.ColumnId, two.ColumnId).Scan(&records)
	if err != nil || records != 2 {
		t.Fatalf("missing history: count=%d err=%v", records, err)
	}
}

func TestRollbackOnRetryStorageFailure(t *testing.T) {
	s := setup(t)
	b := s.project(t, "RB", s.admin, api.Workspace)
	// Fail after issue, history and revision have already been written.
	s.exec(t, "ALTER TABLE idempotency_keys ADD CONSTRAINT fail_save CHECK (key <> 'fail' OR status IS NULL)")
	in := api.CreateIssueInput{Title: "Rollback", ColumnId: b.Columns[0].Id}
	expect(t, s.request(s.admin, "/projects/RB/issues", "fail", in), 500)
	s.counts(t, b.Project.Id, 0, 0)
	var claimed bool
	if err := s.db.QueryRow(t.Context(), "SELECT EXISTS(SELECT FROM idempotency_keys WHERE key='fail')").Scan(&claimed); err != nil || claimed {
		t.Fatalf("claim survived: %t %v", claimed, err)
	}
	s.exec(t, "ALTER TABLE idempotency_keys DROP CONSTRAINT fail_save")
	expect(t, s.request(s.admin, "/projects/RB/issues", "fail", in), 201)
	s.counts(t, b.Project.Id, 1, 0)
}

func TestValidation(t *testing.T) {
	s := setup(t)
	a := s.admin
	project := api.CreateProjectInput{Key: "AA", Name: "Test", LeadId: a.id, Visibility: api.Workspace}
	for _, key := range []string{"", strings.Repeat("a", 129)} {
		expect(t, s.request(a, "/projects", key, project), 400)
	}
	for _, key := range []string{"", "x", "1A", "A_B", strings.Repeat("A", 11)} {
		project.Key = key
		expect(t, s.request(a, "/projects", "invalid", project), 400)
	}
	b := s.project(t, "VA", a, api.Workspace)
	const path = "/projects/VA/issues"
	for j, fields := range []map[string]any{
		{"title": "   "}, {"title": strings.Repeat("a", 256)}, {"title": "bad\x00"},
		{"type": "invalid"}, {"type": "subtask"}, {"priority": "banana"}, {"description": strings.Repeat("d", 20001)},
		{"assigneeId": "not-an-id"}, {"unknown": 42},
	} {
		if _, ok := fields["title"]; !ok {
			fields["title"] = "Title"
		}
		fields["columnId"] = b.Columns[0].Id
		expect(t, s.request(a, path, fmt.Sprint(j), fields), 400)
	}
	issue := s.card(t, b, strings.Repeat("界", 255), 3)
	if issue.DoneAt == nil {
		t.Fatal("missing completion date")
	}
	reopen := api.MoveIssueInput{ColumnId: b.Columns[0].Id, ExpectedPositionVersion: 1}
	if v := decode[api.Issue](t, s.request(a, movePath(issue), "reopen", reopen), 200); v.DoneAt != nil {
		t.Fatal("reopened card retained completion date")
	}
	s.counts(t, b.Project.Id, 1, 1)
}
