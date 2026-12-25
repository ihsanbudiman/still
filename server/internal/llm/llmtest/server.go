package llmtest

import (
	"net/http/httptest"
	"testing"
)

type Server struct {
	*Handler
	URL string
	srv *httptest.Server
}

func New(t testing.TB) *Server {
	t.Helper()
	h := NewHandler()
	h.fail = func(format string, args ...any) {
		t.Helper()
		t.Errorf(format, args...)
	}
	ts := httptest.NewServer(h)
	h.BaseURL = ts.URL
	t.Cleanup(ts.Close)
	return &Server{Handler: h, URL: ts.URL, srv: ts}
}
