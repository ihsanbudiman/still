package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"still/internal/api"
)

func New(web *os.Root, version string, ready func(context.Context) error) (http.Handler, error) {
	shell, err := web.ReadFile("200.html")
	if err != nil {
		return nil, err
	}
	policy := contentSecurityPolicy(shell)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", get(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, api.Health{Status: "ok"})
	}))
	mux.HandleFunc("/readyz", get(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "not_ready", "Service is not ready.")
			return
		}
		writeJSON(w, http.StatusOK, api.Health{Status: "ok"})
	}))
	mux.HandleFunc("/api/v1/version", get(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, api.Version{Name: "Still", Version: version, ApiVersion: "v1"})
	}))
	mux.HandleFunc("/api", notFound)
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/", get(static(web, shell)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		// Reject ambiguous paths before ServeMux redirects or matches escaped segments.
		if strings.Contains(r.URL.Path, "/.") || strings.Contains(r.URL.Path, "//") ||
			strings.Contains(r.URL.Path, "\\") || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
			notFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func get(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
			return
		}
		handler(w, r)
	}
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "Not found.")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, api.APIError{Code: code, Message: message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
