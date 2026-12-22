package admin_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/admin"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/projects"
	"still/internal/testdb"
)

const origin = "https://example.test"

type site struct {
	db                        *pgxpool.Pool
	mux                       *http.ServeMux
	ws, owner, member, viewer string
}

func setup(t *testing.T) *site {
	t.Helper()
	s := &site{db: testdb.New(t), mux: http.NewServeMux()}
	admin.Register(s.mux, s.db, origin)
	projects.Register(s.mux, s.db)
	s.ws = s.value(t, `INSERT INTO workspaces(name) VALUES ('Example') RETURNING id`)
	s.owner = s.person(t, "owner", "admin")
	s.member = s.person(t, "member", "member")
	s.viewer = s.person(t, "viewer", "viewer")
	return s
}

func (s *site) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *site) value(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var result string
	if err := s.db.QueryRow(t.Context(), sql, args...).Scan(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func (s *site) check(t *testing.T, sql string, args ...any) {
	t.Helper()
	var ok bool
	if err := s.db.QueryRow(t.Context(), sql, args...).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("failed invariant: %s", sql)
	}
}

func (s *site) person(t *testing.T, name, role string) string {
	t.Helper()
	id := s.value(t, `INSERT INTO users(name,email,password_hash) VALUES ($1,$2,'unused') RETURNING id`, name, name+"@example.test")
	s.exec(t, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,$3)`, s.ws, id, role)
	s.login(t, id, id)
	return id
}

func (s *site) login(t *testing.T, id, token string) {
	t.Helper()
	digest := sha256.Sum256([]byte(token))
	s.exec(t, `INSERT INTO sessions(workspace_id,user_id,auth_version,token_hash,expires_at)
		SELECT workspace_id,user_id,auth_version,$2,now()+interval '1 hour' FROM memberships WHERE user_id=$1`, id, digest[:])
}

type response struct {
	status int
	body   string
}

func (s *site) send(actor, method, path, key string, body any) response {
	data, err := json.Marshal(body)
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

func (s *site) get(actor, path string) response { return s.send(actor, "GET", path, "", nil) }

func expect(t *testing.T, r response, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("want %d, got %d: %.300s", status, r.status, r.body)
	}
}

func decode[T any](t *testing.T, r response, status int) T {
	t.Helper()
	expect(t, r, status)
	var v T
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (s *site) project(t *testing.T, key string, visibility api.Visibility) api.Project {
	t.Helper()
	return decode[api.Project](t, s.send(s.owner, "POST", "/projects", key, api.CreateProjectInput{Key: key, Name: key, LeadId: s.viewer, Visibility: visibility}), 201)
}

func (s *site) edit(actor, user, key, role string, active bool, version int64) response {
	return s.send(actor, "PATCH", "/admin/people/"+user, key, api.UpdateMemberInput{Role: role, Active: active, ExpectedVersion: version})
}

func TestWorkspaceBeforeFirstProjectAndAuthorization(t *testing.T) {
	s := setup(t)
	for _, path := range []string{"/admin/workspace", "/admin/people", "/admin/roles", "/admin/projects", "/admin/audit"} {
		expect(t, s.get("", path), 401)
		for _, user := range []string{s.viewer, s.member} {
			expect(t, s.get(user, path), 403)
		}
	}
	roles := decode[api.RoleMatrix](t, s.get(s.owner, "/admin/roles"), 200)
	if len(roles.Roles) != 3 {
		t.Fatal("missing roles")
	}
	for _, r := range roles.Roles {
		if slices.Contains(r.Permissions, "workspace.admin") != (r.Role == "admin") || slices.Contains(r.Permissions, "csv.export") != (r.Role != "viewer") {
			t.Fatalf("wrong permissions: %+v", r)
		}
	}
	s.exec(t, `DELETE FROM role_permissions WHERE role='member' AND permission='csv.export'`)
	if changed := decode[api.RoleMatrix](t, s.get(s.owner, "/admin/roles"), 200); slices.Contains(changed.Roles[1].Permissions, "csv.export") {
		t.Fatal("matrix ignored stored permissions")
	}
	in := api.UpdateWorkspaceInput{Name: "Changed", Timezone: "UTC", WeekStart: "sunday", ExpectedVersion: 1}
	update := func(actor, key string) response { return s.send(actor, "PATCH", "/admin/workspace", key, in) }
	expect(t, update(s.member, "change"), 403)
	in.Timezone = "Local"
	expect(t, update(s.owner, "change"), 400)
	in.Timezone = "UTC"
	updated := decode[api.WorkspaceSettings](t, update(s.owner, "change"), 200)
	if updated.Origin != origin || !updated.PasswordEnabled || updated.Version != 2 || updated.Name != in.Name || updated.WeekStart != "sunday" {
		t.Fatal("wrong settings")
	}
	if again := decode[api.WorkspaceSettings](t, update(s.owner, "change"), 200); again != updated {
		t.Fatal("receipt mismatch")
	}
	expect(t, update(s.owner, "stale"), 409)
	in.Name = "Different"
	expect(t, update(s.owner, "change"), 409)
	s.check(t, `SELECT count(*)=1 AND bool_and(project_id IS NULL) FROM audit_log WHERE category='workspace'`)
	s.check(t, `SELECT count(*)=1 AND bool_and(project_id IS NULL) FROM idempotency_keys`)
	other := s.person(t, "other", "admin")
	expect(t, s.edit(other, s.owner, "demote", "member", true, 1), 200)
	expect(t, update(s.owner, "change"), 401)
	s.login(t, s.owner, "fresh")
	in.Name = "Changed"
	expect(t, update("fresh", "change"), 403)
}

func TestPolicyRequiresEnrollmentRecoveryAndDeploymentKey(t *testing.T) {
	s := setup(t)
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	in := api.SignInPolicyInput{ExpectedVersion: 1, RequireTotp: true}
	put := func() response { return s.send(s.owner, "PUT", "/admin/sign-in", "policy", in) }
	expect(t, put(), 400)
	in.PasswordEnabled = true
	expect(t, put(), 409)
	s.exec(t, `INSERT INTO totp_factors(workspace_id,user_id,secret_ciphertext,last_step) VALUES ($1,$2,decode(repeat('00',32),'hex'),1)`, s.ws, s.owner)
	s.exec(t, `UPDATE sessions SET second_factor=true WHERE user_id=$1`, s.owner)
	s.exec(t, `INSERT INTO login_challenges(token_hash,workspace_id,user_id,auth_version,expires_at) SELECT token_hash,workspace_id,user_id,auth_version,expires_at FROM sessions`)
	expect(t, put(), 409)
	s.exec(t, `INSERT INTO recovery_codes(workspace_id,user_id,code_hash) VALUES ($1,$2,decode(repeat('01',32),'hex'))`, s.ws, s.owner)
	t.Setenv("STILL_TOTP_KEY", "")
	expect(t, put(), 409)
	s.check(t, `SELECT count(*)=3 FROM sessions`)
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	in.JoinDomain = "*.bad"
	expect(t, put(), 400)
	in.JoinDomain = "Example.Test"
	out := decode[api.WorkspaceSettings](t, put(), 200)
	if !out.RequireTotp || out.Version != 2 || out.JoinDomain != "example.test" {
		t.Fatal("policy not applied")
	}
	expect(t, s.get(s.owner, "/admin/workspace"), 200)
	expect(t, s.get(s.viewer, "/admin/workspace"), 401)
	s.check(t, `SELECT count(*)=1 AND bool_and(second_factor) AND NOT EXISTS(SELECT FROM login_challenges) FROM sessions`)
}
