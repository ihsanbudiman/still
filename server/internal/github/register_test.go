package github

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/github/githubtest"
	"still/internal/testdb"
)

const routeTestOrigin = "https://still.test"

type routeTestSite struct {
	t       *testing.T
	db      *pgxpool.Pool
	fake    *githubtest.Fake
	service *Service
	mux     *http.ServeMux
	ws      string
	otherWS string
	admin   string
	admin2  string
	member  string
	viewer  string
	outside string
}

type routeTestProject struct {
	id      string
	key     string
	columns []string
	board   string
}

type routeTestResponse struct {
	status int
	body   string
	header http.Header
}

func routeTestSetup(t *testing.T) *routeTestSite {
	t.Helper()
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	db := testdb.New(t)
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	s := &routeTestSite{t: t, db: db, fake: fake}
	s.service = NewService(db, Options{BaseURL: fake.URL()})
	s.mux = http.NewServeMux()
	Register(s.mux, db, s.service, routeTestOrigin)
	s.ws = s.value(`INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.otherWS = s.value(`INSERT INTO workspaces(name) VALUES ('Other') RETURNING id`)
	for _, user := range []struct {
		name, role, ws string
	}{
		{"admin", "admin", s.ws}, {"admin2", "admin", s.ws},
		{"member", "member", s.ws}, {"viewer", "viewer", s.ws},
		{"outside", "admin", s.otherWS},
	} {
		id := s.value(`INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`,
			user.name, user.name+"@example.test")
		s.exec(`INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, user.ws, id, user.role)
		s.login(id, user.name)
		switch user.name {
		case "admin":
			s.admin = id
		case "admin2":
			s.admin2 = id
		case "member":
			s.member = id
		case "viewer":
			s.viewer = id
		case "outside":
			s.outside = id
		}
	}
	return s
}

func (s *routeTestSite) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *routeTestSite) value(sql string, args ...any) string {
	s.t.Helper()
	var out string
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *routeTestSite) check(sql string, args ...any) {
	s.t.Helper()
	var ok bool
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&ok); err != nil {
		s.t.Fatal(err)
	}
	if !ok {
		s.t.Fatalf("failed invariant: %s", sql)
	}
}

func (s *routeTestSite) login(userID, token string) {
	s.t.Helper()
	digest := sha256.Sum256([]byte(token))
	s.exec(`INSERT INTO sessions(workspace_id,user_id,auth_version,token_hash,expires_at)
		SELECT workspace_id,user_id,auth_version,$2,now()+interval '1 hour' FROM memberships WHERE user_id=$1`,
		userID, digest[:])
}

func (s *routeTestSite) send(actor, method, path, key string, body any) routeTestResponse {
	s.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Origin", routeTestOrigin)
	if actor != "" {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: actor})
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return routeTestResponse{status: w.Code, body: w.Body.String(), header: w.Header()}
}

func (s *routeTestSite) get(actor, path string) routeTestResponse {
	return s.send(actor, "GET", path, "", nil)
}

func routeTestExpect(t *testing.T, r routeTestResponse, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("want %d, got %d: %.500s", status, r.status, r.body)
	}
}

func routeTestDecode[T any](t *testing.T, r routeTestResponse, status int) T {
	t.Helper()
	routeTestExpect(t, r, status)
	var out T
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (s *routeTestSite) project(key, visibility, leadID string) routeTestProject {
	s.t.Helper()
	key = strings.ToUpper(key)
	id := s.value(`INSERT INTO projects(workspace_id,key,name,lead_id,visibility)
		VALUES($1,$2,$2,$3,$4) RETURNING id`, s.ws, key, leadID, visibility)
	for _, user := range []string{s.admin, leadID} {
		s.exec(`INSERT INTO project_access(workspace_id,project_id,user_id)
			VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, s.ws, id, user)
	}
	boardID := s.value(`INSERT INTO boards(project_id,name,kind,is_default)
		VALUES($1,'Board','flow',true) RETURNING id`, id)
	columns := []string{}
	for _, col := range []struct{ name, category, color string }{
		{"To do", "todo", "#697586"},
		{"In progress", "active", "#4079D4"},
		{"In review", "active", "#8953C1"},
		{"Done", "done", "#258368"},
	} {
		columnID := s.value(`INSERT INTO columns(project_id,name,category,color,position)
			VALUES($1,$2,$3,$4,(SELECT count(*) FROM columns WHERE project_id=$1)) RETURNING id`,
			id, col.name, col.category, col.color)
		columns = append(columns, columnID)
	}
	return routeTestProject{id: id, key: key, columns: columns, board: boardID}
}

func (s *routeTestSite) issue(project routeTestProject, number int64, title, typ, columnID, reporterID string) string {
	s.t.Helper()
	return s.value(`INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,reporter_id,rank)
		VALUES($1,$2,$3,$4,$5,$6,$7,$3) RETURNING id`,
		s.ws, project.id, number, title, typ, columnID, reporterID)
}

func (s *routeTestSite) addGithubRepo(externalID int64, fullName string) {
	s.t.Helper()
	s.fake.AddInstallation(1001, false)
	s.fake.AddRepository(1001, externalID, fullName, "main")
}

func (s *routeTestSite) connect(key string, expected int64, secret string) routeTestResponse {
	s.t.Helper()
	pem := string(s.fake.PrivateKeyPEM)
	in := api.SaveGithubConnectionInput{AppId: s.fake.AppID, PrivateKey: &pem, ExpectedVersion: expected}
	if secret != "" {
		in.WebhookSecret = &secret
	}
	return s.send("admin", "PUT", "/admin/github", key, in)
}

func (s *routeTestSite) connectionVersion() int64 {
	s.t.Helper()
	var version int64
	if err := s.db.QueryRow(s.t.Context(), `SELECT version FROM github_connections WHERE workspace_id=$1`, s.ws).Scan(&version); err != nil {
		s.t.Fatal(err)
	}
	return version
}
