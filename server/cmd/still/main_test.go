package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthcheck(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable, http.StatusFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/readyz" {
					t.Errorf("unexpected probe: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Location", "/healthz")
				w.WriteHeader(status)
			}))
			defer server.Close()
			t.Setenv("HTTP_ADDR", server.Listener.Addr().String())
			err := run(t.Context(), []string{"healthcheck"})
			if (err == nil) != (status == http.StatusOK) {
				t.Fatalf("status %d: got error %v", status, err)
			}
		})
	}
}

func TestCommandValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, args := range [][]string{nil, {"migrate", "down"}, {"serve", "extra"}, {"bootstrap", "secret"}, {"unknown"}} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%q: want usage error, got %v", args, err)
		}
	}
	for _, args := range [][]string{{"migrate"}, {"migrate", "up"}, {"serve"}, {"bootstrap"}, {"bootstrap", "--stdin"}} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("%q: want missing database error, got %v", args, err)
		}
	}
	t.Setenv("DATABASE_URL", "postgres://test:private@localhost:not-a-port/test")
	if err := run(t.Context(), []string{"serve"}); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("invalid DSN should be rejected without returning credentials")
	}
}
