package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

const theme = "document.documentElement.dataset.theme = 'light'"
const bootstrap = "\n\timport('/_app/start.js')\n"
const shellHTML = "<!doctype html><script>" + theme + "</script><script type=module>" + bootstrap + "</script>"

func testHandler(t *testing.T, ready func(context.Context) error) http.Handler {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"200.html": shellHTML, "_app/start.js": "export {}", "_app/geist.woff2": "font",
		"api/private": "not a public asset", ".hidden": "not a public asset",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { web.Close() })
	handler, err := New(web, "test-build", ready, nil, "https://still.test")
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func request(h http.Handler, method, path, accept string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Accept", accept)
	r.Header.Set("Origin", "https://still.test")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, r)
	return response
}

func TestHealthAndVersion(t *testing.T) {
	calls := 0
	var unavailable error
	handler := testHandler(t, func(ctx context.Context) error {
		calls++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 2*time.Second {
			t.Error("missing bounded readiness deadline")
		}
		return unavailable
	})
	for _, path := range []string{"/healthz", "/readyz"} {
		resp := request(handler, "GET", path, "")
		if resp.Code != 200 || resp.Body.String() != "{\"status\":\"ok\"}\n" || resp.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: got %d %s", path, resp.Code, resp.Body.String())
		}
	}
	unavailable = errors.New("private PostgreSQL details")
	checkError(t, request(handler, "GET", "/readyz", ""), 503, "not_ready")
	if resp := request(handler, "GET", "/healthz", ""); resp.Code != 200 {
		t.Error("liveness depends on database")
	}
	resp := request(handler, "GET", "/api/v1/version", "")
	var got api.Version
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if resp.Code != 200 || got != (api.Version{Name: "Still", Version: "test-build", ApiVersion: "v1"}) {
		t.Errorf("version: got %d %+v", resp.Code, got)
	}
	if calls != 2 {
		t.Errorf("want only readiness probes to query the database, got %d queries", calls)
	}
}

func TestSPAFallbackAndAssets(t *testing.T) {
	h := testHandler(t, nil)
	for _, path := range []string{"/", "/200.html", "/p/TEST", "/p/TEST/board/3?assignee=me", "/login/"} {
		resp := request(h, "GET", path, "text/html,application/xhtml+xml")
		if resp.Code != 200 || resp.Body.String() != shellHTML || !strings.HasPrefix(resp.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s: got %d %s", path, resp.Code, resp.Body.String())
		}
	}
	for _, asset := range []struct{ path, body, mime string }{
		{"/_app/start.js", "export {}", "javascript"},
		{"/_app/geist.woff2", "font", "font/woff2"},
	} {
		resp := request(h, "GET", asset.path, "*/*")
		if resp.Code != 200 || resp.Body.String() != asset.body || !strings.Contains(resp.Header().Get("Content-Type"), asset.mime) {
			t.Errorf("%s: got %d %s %q", asset.path, resp.Code, resp.Header().Get("Content-Type"), resp.Body.String())
		}
	}
	for _, path := range []string{
		"/api", "/api/", "/api/private", "/api/v1/unknown", "/api%2Fprivate",
		"/_app", "/_app/", "/_app/missing", "/assets/missing", "/fonts/bad.woff2", "/missing.js", "/missing.css/", "/image.png",
		"/.hidden", "/%2ehidden", "/%2e%2e/private", "/escape", "//api", "/p/../api", "/p%5ctest",
	} {
		t.Run(path, func(t *testing.T) {
			checkError(t, request(h, "GET", path, "text/html"), 404, "not_found")
		})
	}
	checkError(t, request(h, "GET", "/p/TEST", "application/json"), 404, "not_found")
	r := httptest.NewRequest("GET", "/p/TEST", nil)
	r.Header.Set("Sec-Fetch-Mode", "cors")
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, r)
	checkError(t, resp, 404, "not_found")
}

func TestMethodNotAllowed(t *testing.T) {
	h := testHandler(t, nil)
	for _, path := range []string{"/readyz", "/healthz", "/api/v1/version", "/p/TEST"} {
		resp := request(h, "POST", path, "")
		checkError(t, resp, 405, "method_not_allowed")
		if resp.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: missing allowed methods", path)
		}
	}
}

func TestShellPolicy(t *testing.T) {
	resp := request(testHandler(t, nil), "GET", "/", "")
	if resp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}
	policy := resp.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'none'", "frame-ancestors 'none'", "base-uri 'none'", "font-src 'self'"} {
		if !strings.Contains(policy, directive) {
			t.Errorf("missing %s in %s", directive, policy)
		}
	}
	scripts := "script-src 'self'"
	for _, script := range []string{theme, bootstrap} {
		hash := sha256.Sum256([]byte(script))
		scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"
	}
	if !strings.Contains(policy+";", scripts+";") {
		t.Errorf("only same-origin modules and bootstrap hashes should be allowed: %s", policy)
	}
}

func checkError(t *testing.T, resp *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body api.APIError
	if resp.Code != status || resp.Header().Get("Content-Type") != "application/json" ||
		json.Unmarshal(resp.Body.Bytes(), &body) != nil || body.Code != code ||
		body.Message == "" || strings.Contains(resp.Body.String(), "private") {
		t.Errorf("want %d %s, got %d %s", status, code, resp.Code, resp.Body.String())
	}
}
