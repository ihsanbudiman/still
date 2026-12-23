package metrics

import (
	"context"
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

func TestCancelledRequestsAndServerFailuresAreDistinct(t *testing.T) {
	m := New()
	run := func(timing string) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if timing == "deadline" {
			var stop context.CancelFunc
			ctx, stop = context.WithDeadline(ctx, time.Unix(1, 0))
			defer stop()
		}
		rec := httptest.NewRecorder()
		h := m.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if timing == "before" || timing == "empty" || timing == "implicit" {
				cancel()
			}
			switch timing {
			case "empty":
				return
			case "implicit":
				_, _ = w.Write([]byte("ok"))
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			if timing == "after" {
				cancel()
			}
		}))
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/projects", nil))
		if timing != "empty" && timing != "implicit" && rec.Code != http.StatusServiceUnavailable {
			t.Fatal("monitor changed response status")
		}
	}
	for _, timing := range []string{"before", "implicit", "empty", "after", "deadline", "normal"} {
		run(timing)
	}
	got := m.Snapshot().Requests[reads]
	if got.Count != 6 || got.Cancelled != 3 || got.ServerErrors != 3 || got.ClientErrors != 0 {
		t.Fatalf("wrong classification: %+v", got)
	}
}
