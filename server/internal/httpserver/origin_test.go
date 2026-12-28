package httpserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"still/internal/auth"
	"still/internal/testdb"
)

func TestOriginConfiguration(t *testing.T) {
	for _, raw := range []string{"", "*", "null", "ftp://localhost", "http://still.test",
		"http://localhost.test", "http://127.0.0.1.test", "http://192.168.1.1", "https://",
		"https://still.test/", "https://still.test?", "https://still.test#", "https://still.test:65536",
		"https://still.test:443", "http://127.0.0.1:80", "http://[::1]:80",
		"http://[0:0:0:0:0:0:0:1]:8787", "https://[::ffff:127.0.0.1]",
		"https://127.1", "https://0177.0.0.1", "https://0x7f000001",
		"https://secret@still.test", "https://still.test/path", "https://*", "https://still..test",
	} {
		if _, err := parseOrigin(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error("invalid origin accepted or credentials exposed")
		}
	}
	for _, raw := range []string{"https://still.test", "https://still.test:1234", "http://localhost",
		"http://127.0.0.1:8787", "http://[::1]:8787", "https://[2001:db8::1]"} {
		if _, err := parseOrigin(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestOriginBeforeDispatch(t *testing.T) {
	h := testHandler(t, nil)
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/auth/logout", "/api/v1/projects",
		"/api/v1/projects/AA/issues", "/api/v1/issues/id/move"} {
		for _, method := range []string{"POST", "PATCH", "PUT", "DELETE"} {
			for _, origins := range [][]string{nil, {"null"}, {"https://still.test.evil"}, {"http://still.test"},
				{"https://still.test/"}, {"https://still.test", "https://still.test"}} {
				r := httptest.NewRequest(method, path, nil)
				r.Header["Origin"] = origins
				r.Header.Set("X-Forwarded-Host", "still.test")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				checkError(t, w, 403, "invalid_origin")
			}
		}
	}
	for _, path := range []string{"/api/v1/auth/logout", "/api/v1/projects",
		"/api/v1/projects/AA/issues", "/api/v1/issues/id/move"} {
		checkError(t, request(h, "POST", path, ""), 401, "unauthorized")
	}
}

func TestLoopbackSession(t *testing.T) {
	pool := testdb.New(t)
	if err := auth.Bootstrap(t.Context(), pool, "Example", "Admin", "admin@test.invalid", "loopback-test-only"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte(shellHTML), 0600); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	const origin = "http://127.0.0.1:8787"
	h, err := New(web, "test", nil, pool, origin)
	if err != nil {
		t.Fatal(err)
	}
	post := func(host, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+"/api/v1/auth/"+path, strings.NewReader(`{"email":"admin@test.invalid","password":"loopback-test-only"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Host = host
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	checkError(t, post("still.test", "login", nil), http.StatusForbidden, "invalid_origin")
	w := post("127.0.0.1:8787", "login", nil)
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Domain != "" || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("invalid local development cookie")
	}
	w = post("127.0.0.1:8787", "logout", cookies[0])
	cookies = w.Result().Cookies()
	if w.Code != 204 || len(cookies) != 1 || cookies[0].Secure || cookies[0].MaxAge != -1 {
		t.Fatal("invalid logout cookie")
	}
}

func TestMCPOriginRules(t *testing.T) {
	h := testHandler(t, nil)
	for _, origins := range [][]string{nil, {"https://still.test"}} {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{}`))
		r.Header["Origin"] = origins
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("origins %v: got %d %s", origins, w.Code, w.Body.String())
		}
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		for _, origins := range [][]string{{"null"}, {"https://still.test.evil"}, {"http://still.test"},
			{"https://still.test/"}, {"https://still.test", "https://still.test"}} {
			r := httptest.NewRequest(method, "/mcp", nil)
			r.Header["Origin"] = origins
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			checkError(t, w, 403, "invalid_origin")
		}
	}
	// /mcp never authenticates from a browser cookie, and other paths keep
	// requiring a matching Origin on writes.
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{}`))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "ignored"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("cookie changed /mcp: %d %s", w.Code, w.Body.String())
	}
	other := httptest.NewRequest("POST", "/api/v1/projects", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, other)
	checkError(t, w, 403, "invalid_origin")
}

func TestGithubWebhookOriginExemptionIsExact(t *testing.T) {
	h := testHandler(t, nil)
	for _, origin := range []string{"", "https://still.test", "https://evil.example"} {
		r := httptest.NewRequest("POST", "/api/v1/github/webhook", strings.NewReader(`{}`))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		// Reaches the webhook handler, which rejects the missing signature.
		checkError(t, w, 401, "invalid_signature")
	}
	for _, path := range []string{
		"/api/v1/github/webhook/", "/api/v1/github/webhookx",
		"/api/v1/github/webhook/extra", "/api/v1/github/other",
	} {
		for _, origin := range []string{"", "https://evil.example"} {
			r := httptest.NewRequest("POST", path, strings.NewReader(`{}`))
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			checkError(t, w, 403, "invalid_origin")
		}
	}
}
