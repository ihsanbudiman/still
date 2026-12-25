package httpserver

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"still/internal/auth"
	"still/internal/metrics"
	"still/internal/testdb"
)

// Streaming handlers need ResponseController to reach the real connection
// through every wrapper, including metrics and the browser guard.
func TestStreamingWorksThroughWrappers(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO workspaces(name) VALUES ('Stream');
		INSERT INTO users(name,email,password_hash) VALUES ('stream','stream@example.test','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'member' FROM workspaces w, users u;
		INSERT INTO sessions(token_hash,workspace_id,user_id,expires_at)
		SELECT sha256(convert_to('stream','UTF8')),workspace_id,user_id,now()+interval '1 hour' FROM memberships;`); err != nil {
		t.Fatal(err)
	}
	configured, err := parseOrigin(matrixOrigin)
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	handlerDone := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/stream", auth.RequireBrowser(pool, func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			errs <- err
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "event: done\ndata: {}\n\n"); err != nil {
			errs <- err
			return
		}
		if err := rc.Flush(); err != nil {
			errs <- err
			return
		}
		<-r.Context().Done()
	}))
	h := metrics.New().Wrap(browserGuard(mux, matrixOrigin, configured, true, ""))
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "stream"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "event: done\n" {
		t.Fatalf("flush did not arrive through wrappers: %q %v", line, err)
	}
	// Cancelling the client cancels the handler; it must not keep the test open.
	cancel()
	resp.Body.Close()
	select {
	case <-handlerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not end after the client closed")
	}
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
}

func TestStreamingFlushWithoutDeadlineSupportOnRecorder(t *testing.T) {
	// httptest.ResponseRecorder has no SetWriteDeadline, but the real server
	// does. This guards the wrappers' Unwrap methods used by ResponseController.
	rec := httptest.NewRecorder()
	rc := http.NewResponseController(rec)
	if err := rc.SetWriteDeadline(time.Now()); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected recorder to report unsupported deadline, got %v", err)
	}
}
