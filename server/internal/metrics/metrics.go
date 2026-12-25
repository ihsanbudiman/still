// Package metrics tracks bounded, process-local performance and error counts.
// Never store request paths, account names, request bodies or query parameters.
package metrics

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"still/internal/api"
)

const window = 512

// Internal outcome only. The monitor never substitutes a response status.
const cancelledBeforeHeaders = -1

type group int

const (
	reads group = iota
	writes
	reports
	transfers
	attachments
	identity
	probes
	mcp
	workspace
	project
	groups
)

var names = [groups]string{"API reads", "API writes", "Burndown", "CSV", "Attachments", "Sign-in and account", "Health probes", "MCP", "Workspace", "Project"}

type series struct {
	count, clientErrors, serverErrors, cancelled int64
	recent                                       [window]time.Duration
}

type Monitor struct {
	mu      sync.Mutex
	started time.Time
	data    [groups]series
}

func New() *Monitor { return &Monitor{started: time.Now().UTC()} }

func (m *Monitor) observe(g group, elapsed time.Duration, status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.data[g]
	s.recent[s.count%window] = elapsed
	s.count++
	if status == cancelledBeforeHeaders {
		s.cancelled++
	} else if status >= 500 {
		s.serverErrors++
	} else if status >= 400 {
		s.clientErrors++
	}
}

func (m *Monitor) Snapshot() api.OperationsSnapshot {
	m.mu.Lock()
	all := m.data
	sampled := time.Now().UTC()
	m.mu.Unlock()
	out := api.OperationsSnapshot{StartedAt: m.started, SampledAt: sampled, WindowSize: window}
	for i := range all {
		s := &all[i]
		t := api.TimingSummary{
			Name: names[i], Count: s.count, Cancelled: s.cancelled,
			ClientErrors: s.clientErrors, ServerErrors: s.serverErrors,
		}
		if n := min(window, int(s.count)); n > 0 {
			// Nearest-rank percentile over a copy, outside the request lock.
			slices.Sort(s.recent[:n])
			t.P95Ms = float64(s.recent[(95*n-1)/100]) / float64(time.Millisecond)
			t.MaxMs = float64(s.recent[n-1]) / float64(time.Millisecond)
		}
		if group(i) < workspace {
			out.Requests = append(out.Requests, t)
		} else {
			out.Locks = append(out.Locks, t)
		}
	}
	return out
}

type contextKey struct{}

func WorkspaceLock(ctx context.Context, start time.Time, err error) { lock(ctx, workspace, start, err) }
func ProjectLock(ctx context.Context, start time.Time, err error)   { lock(ctx, project, start, err) }
func lock(ctx context.Context, g group, start time.Time, err error) {
	if m, ok := ctx.Value(contextKey{}).(*Monitor); ok {
		status := http.StatusOK
		if err != nil {
			status = http.StatusInternalServerError
		}
		m.observe(g, time.Since(start), status)
	}
}

type recorder struct {
	http.ResponseWriter
	ctx    context.Context
	status int
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *recorder) record(code int) {
	if w.status != 0 || code < 200 {
		return
	}
	// Navigation can cancel a read before the database returns. A disconnect
	// after the first response header must not overwrite a completed outcome.
	if w.ctx.Err() == context.Canceled {
		w.status = cancelledBeforeHeaders
	} else {
		w.status = code
	}
}

func (w *recorder) WriteHeader(code int) {
	w.record(code)
	w.ResponseWriter.WriteHeader(code)
}
func (w *recorder) Write(b []byte) (int, error) {
	w.record(http.StatusOK)
	return w.ResponseWriter.Write(b)
}

func classify(r *http.Request) group {
	switch {
	case r.URL.Path == "/readyz" || r.URL.Path == "/healthz":
		return probes
	case r.URL.Path == "/mcp":
		return mcp
	case strings.Contains(r.Pattern, "/auth/") || strings.Contains(r.Pattern, "/me/"):
		return identity
	case strings.HasSuffix(r.Pattern, "/burndown"):
		return reports
	case strings.Contains(r.Pattern, "/csv/"):
		return transfers
	case strings.Contains(r.Pattern, "/attachments"):
		return attachments
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		return reads
	default:
		return writes
	}
}

func (m *Monitor) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/readyz" && r.URL.Path != "/healthz" && r.URL.Path != "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		capture := &recorder{ResponseWriter: w, ctx: r.Context()}
		r = r.WithContext(context.WithValue(r.Context(), contextKey{}, m))
		finished := false
		defer func() {
			capture.record(http.StatusOK)
			code := capture.status
			if !finished {
				code = http.StatusInternalServerError
			}
			m.observe(classify(r), time.Since(start), code)
		}()
		next.ServeHTTP(capture, r)
		finished = true
	})
}
