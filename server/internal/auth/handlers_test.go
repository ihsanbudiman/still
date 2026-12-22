package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"still/internal/api"
	"still/internal/testdb"
)

const (
	testPassword = "synthetic-test-only"
	loginJSON    = `{"email":" Admin@Test.invalid ","password":"` + testPassword + `"}`
)

func call(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Role", "admin")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s: got %d, want %d with no-store", method, path, w.Code, want)
	}
	if strings.Contains(w.Body.String(), testPassword) || strings.Contains(w.Body.String(), "$argon2") {
		t.Fatal("response disclosed a credential")
	}
	return w
}

func TestSessionLifecycle(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	if err := Bootstrap(ctx, pool, "Example", "Administrator", "Admin@Test.invalid", testPassword); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	Register(mux, pool, true)
	call(t, mux, "GET", "me", "", nil, 401)
	call(t, mux, "POST", "auth/logout", "", nil, 401)
	call(t, mux, "GET", "members", "", &http.Cookie{Name: CookieName, Value: "fabricated"}, 401)
	call(t, mux, "POST", "auth/login", "{}", nil, 400)
	login := func() (*http.Cookie, api.Me) {
		t.Helper()
		w := call(t, mux, "POST", "auth/login", loginJSON, nil, 200)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("expected one session cookie")
		}
		c := cookies[0]
		if c.Name != CookieName || c.MaxAge <= 0 || c.Path != "/" || !c.HttpOnly || !c.Secure ||
			c.Value == "" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
			t.Fatal("incorrect session cookie attributes")
		}
		var me api.Me
		if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || me.User.Name != "Administrator" ||
			me.Workspace.Name != "Example" || me.User.Id == "" || me.Workspace.Id == "" {
			t.Fatal("invalid identity")
		}
		return c, me
	}
	c, original := login()
	if original.SessionTag == nil || *original.SessionTag == "" {
		t.Fatal("missing session marker")
	}
	call(t, mux, "GET", "me", "", &http.Cookie{Name: CookieName, Value: *original.SessionTag}, 401)
	if original.Role != "admin" || !slices.Contains(original.Permissions, "project.create") {
		t.Fatal("missing admin capabilities")
	}
	var stored []byte
	var valid bool
	if err := pool.QueryRow(ctx, `SELECT token_hash, expires_at > now() FROM sessions`).Scan(&stored, &valid); err != nil ||
		!bytes.Equal(stored, tokenHash(c.Value)) || !valid {
		t.Fatal("missing hashed, expiring session")
	}

	// Rebuild the server without recreating the database.
	mux = http.NewServeMux()
	Register(mux, pool, true)
	w := call(t, mux, "GET", "me", "", c, 200)
	var restored api.Me
	if err := json.Unmarshal(w.Body.Bytes(), &restored); err != nil || !reflect.DeepEqual(restored, original) {
		t.Fatal("identity not restored")
	}
	exec(`WITH u AS (INSERT INTO users(name,email,password_hash) VALUES
		('Outside','outside@test.invalid','unused'), ('Former','former@test.invalid','unused') RETURNING id,name),
		w AS (INSERT INTO workspaces(name) VALUES ('Outside') RETURNING id)
		INSERT INTO memberships(workspace_id,user_id,role,active)
		SELECT CASE WHEN u.name='Outside' THEN w.id ELSE $1 END, u.id, 'member', u.name='Outside' FROM u,w`, original.Workspace.Id)
	w = call(t, mux, "GET", "members", "", c, 200)
	var people []api.Person
	if err := json.Unmarshal(w.Body.Bytes(), &people); err != nil || !slices.Equal(people, []api.Person{original.User}) {
		t.Fatal("members must be active and workspace-scoped")
	}
	exec("UPDATE memberships SET role='viewer' WHERE user_id=$1", original.User.Id)
	call(t, mux, "GET", "members", "", c, 403)
	w = call(t, mux, "GET", "me", "", c, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &restored); err != nil || restored.Role != "viewer" ||
		!slices.Equal(restored.Permissions, []string{"comment.write", "project.read"}) {
		t.Fatal("session retained stale role")
	}
	second, current := login()
	if current.Role != "viewer" || c.Value == second.Value || current.SessionTag == nil || *current.SessionTag == *original.SessionTag {
		t.Fatal("login did not bind fresh session to current role")
	}
	w = call(t, mux, "POST", "auth/logout", "", c, 204)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge != -1 || cookies[0].Value != "" || !cookies[0].Secure {
		t.Fatal("session cookie not cleared")
	}
	call(t, mux, "GET", "me", "", c, 401)
	call(t, mux, "GET", "me", "", second, 200)
	exec("UPDATE sessions SET expires_at=now() - interval '1 second'")
	call(t, mux, "GET", "me", "", second, 401)
	exec("UPDATE sessions SET expires_at=now()+interval '1 day'")
	exec("UPDATE memberships SET active=false WHERE user_id=$1", original.User.Id)
	call(t, mux, "GET", "me", "", second, 401)
	call(t, mux, "POST", "auth/login", loginJSON, nil, 401)
}

func TestLoginDeniedAndThrottled(t *testing.T) {
	pool := testdb.New(t)
	if err := Bootstrap(t.Context(), pool, "Example", "Admin", "admin@test.invalid", testPassword); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, pool, false)
	wrong := strings.Replace(loginJSON, testPassword, "incorrect", 1)
	unknown := strings.Replace(loginJSON, "Admin@", "Unknown@", 1)
	a := call(t, mux, "POST", "auth/login", wrong, nil, 401)
	b := call(t, mux, "POST", "auth/login", unknown, nil, 401)
	if a.Body.String() != b.Body.String() || len(a.Result().Cookies()) != 0 || len(b.Result().Cookies()) != 0 {
		t.Fatal("credentials distinguishable or cookie issued on failure")
	}
	for range 9 {
		call(t, mux, "POST", "auth/login", wrong, nil, 401)
	}
	w := call(t, mux, "POST", "auth/login", strings.ToLower(loginJSON), nil, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing retry delay")
	}
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("session created after denied login")
	}
}

func TestLoginLimiter(t *testing.T) {
	var l loginLimiter
	now := time.Now()
	for i := range 60 {
		if !l.allow("127.0.0.1:1", string(rune('a'+i)), now) {
			t.Fatal("premature throttle")
		}
	}
	if l.allow("127.0.0.1:2", "new", now) || !l.allow("127.0.0.2:2", "new", now) ||
		!l.allow("127.0.0.1:2", "new", now.Add(time.Minute)) {
		t.Fatal("incorrect peer limit or window reset")
	}
}

func TestConcurrentBootstrap(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"one", "two"} {
		go func() {
			<-start
			results <- Bootstrap(ctx, pool, name, name, name+"@test.invalid", testPassword)
		}()
	}
	close(start)
	success, refused := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			success++
		case errors.Is(err, errInitialized):
			refused++
		default:
			t.Errorf("unexpected bootstrap error: %v", err)
		}
	}
	var onlyOne bool
	err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users)=1 AND
		(SELECT count(*) FROM workspaces)=1 AND
		(SELECT count(*) FROM memberships WHERE active AND role='admin')=1`).Scan(&onlyOne)
	if err != nil || !onlyOne || success != 1 || refused != 1 {
		t.Fatal("bootstrap did not serialize")
	}
}

func TestPassword(t *testing.T) {
	hash := HashPassword(testPassword)
	if !strings.HasPrefix(hash, "$argon2id$") || hash == HashPassword(testPassword) ||
		!verifyPassword(hash, testPassword) || verifyPassword(hash, "wrong") ||
		verifyPassword(strings.Replace(hash, "65536", "999999999", 1), testPassword) {
		t.Fatal("password verification or salt failed")
	}
}
