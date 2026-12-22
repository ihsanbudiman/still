package metrics

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSnapshotIsBoundedAndUsesTheLatestWindow(t *testing.T) {
	m := New()
	m.observe(reads, time.Hour, 500)
	for i := 1; i <= window; i++ {
		m.observe(reads, time.Duration(i)*time.Millisecond, 200)
	}
	s := m.Snapshot().Requests[0]
	if s.Count != window+1 || s.MaxMs != window || s.P95Ms != 487 || s.ServerErrors != 1 {
		t.Fatalf("wrong timing window: %+v", s)
	}
}

func TestConcurrentRequestsKeepOnlyAggregateTimings(t *testing.T) {
	m := New()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/sprints/{id}/burndown", func(w http.ResponseWriter, r *http.Request) {
		WorkspaceLock(r.Context(), time.Now(), nil)
		ProjectLock(r.Context(), time.Now(), errors.New("private failure"))
		if !errors.Is(http.NewResponseController(w).SetWriteDeadline(time.Now()), http.ErrNotSupported) {
			t.Error("unexpected stream capability")
		}
		http.Error(w, "private body", http.StatusForbidden)
	})
	h := m.Wrap(mux)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/sprints/private/burndown?unit=private", nil))
			if rec.Code != 403 || rec.Body.String() != "private body\n" {
				t.Error("recorder changed response")
			}
			_ = m.Snapshot()
		})
	}
	wg.Wait()
	got := m.Snapshot()
	if got.Requests[reports].ClientErrors != 20 || got.Locks[0].Count != 20 || got.Locks[1].ServerErrors != 20 {
		t.Fatalf("unexpected counters: %+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "private") {
		t.Fatal("snapshot must exclude resource and payload fields")
	}
}

func TestPanicDoesNotDisappearFromMetrics(t *testing.T) {
	m := New()
	h := m.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("failure") }))
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("recorder swallowed panic")
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/projects", nil))
	}()
	if m.Snapshot().Requests[writes].ServerErrors != 1 {
		t.Fatal("missing server error")
	}
}
