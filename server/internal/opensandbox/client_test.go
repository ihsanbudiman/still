package opensandbox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func client(t *testing.T, serve http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	c, err := New(Options{BaseURL: server.URL + "/", APIKey: "synthetic-key"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestExecReadsTheEventStream(t *testing.T) {
	long := strings.Repeat("x", 700<<10)
	for name, c := range map[string]struct {
		body string
		want ExecResult
		code string
	}{
		"output": {`{"type":"init","text":"id"}` + "\n\n" + `{"type":"ping","text":"pong"}` + "\n\n" + `{"type":"stdout","text":"a\n"}` + "\n\n" +
			`{"type":"stderr","text":"noise"}` + "\n\n" + `{"type":"stdout","text":"b"}` + "\n\n" + `{"type":"execution_complete","exit_code":0}` + "\n\n",
			ExecResult{Stdout: "a\nb"}, ""},
		"event stream form": {`data: {"type":"stdout","text":"a"}` + "\n\ndata:" + `{"type":"execution_complete"}`, ExecResult{Stdout: "a"}, ""},
		"exit code":         {`{"type":"error","error":{"ename":"CommandExecError","exit_code":3}}`, ExecResult{ExitCode: 3}, ""},
		"no exit code":      {`{"type":"error","error":{"ename":"CommandExecError"}}`, ExecResult{ExitCode: -1}, ""},
		"timeout":           {`{"type":"error","error":{"ename":"CommandTimeout","exit_code":-1}}`, ExecResult{ExitCode: -1, TimedOut: true}, ""},
		"too much": {`{"type":"stdout","text":"` + long + `"}` + "\n" + `{"type":"stdout","text":"` + long + `"}` + "\n" + `{"type":"execution_complete","exit_code":0}`,
			ExecResult{Stdout: strings.Repeat("x", maxOutput), Truncated: true}, ""},
		// Nobody knows how the command ended, so that is no success.
		"cut off": {`{"type":"stdout","text":"a"}` + "\n", ExecResult{}, "bad_response"},
		"empty":   {"", ExecResult{}, "bad_response"},
		"noise":   {"<html>\n", ExecResult{}, "bad_response"},
	} {
		got, err := client(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/sandboxes/a/proxy/44772/command" || r.Header.Get(keyHeader) != "synthetic-key" {
				t.Errorf("wrong request: %s", r.URL)
			}
			_, _ = w.Write([]byte(c.body))
		}).Exec(t.Context(), "a", ExecRequest{Argv: []string{"true"}, Timeout: time.Second})
		var e *Error
		if errors.As(err, &e); got != c.want || (err == nil) != (c.code == "") || err != nil && e.Code != c.code {
			t.Errorf("%s: %v %.80v", name, err, got)
		}
	}
}

// A 404 of something else at the address must not count as a deleted machine.
func TestOnlyTheServerSaysThatASandboxIsGone(t *testing.T) {
	for body, gone := range map[string]bool{
		`{"code":"DOCKER::SANDBOX_NOT_FOUND","message":"x"}`:     true,
		`{"code":"KUBERNETES::SANDBOX_NOT_FOUND","message":"x"}`: true,
		`{"detail":"Not Found"}`:                                 false,
		"<html>404</html>":                                       false,
	} {
		c := client(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404); _, _ = w.Write([]byte(body)) })
		if err := c.Delete(t.Context(), "a"); (err == nil) != gone {
			t.Errorf("%s: %v", body, err)
		}
		if _, err := c.Get(t.Context(), "a"); IsGone(err) != gone {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestKeyStaysAtTheServer(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("followed a redirect with %q", r.Header.Get(keyHeader))
	}))
	defer other.Close()
	err := client(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}).Ping(t.Context())
	var e *Error
	if !errors.As(err, &e) || e.Status != http.StatusTemporaryRedirect {
		t.Fatal(err)
	}
	if text := err.Error(); strings.Contains(text, "synthetic-key") || strings.Contains(text, other.URL) {
		t.Fatal(text)
	}
}

func TestPingNeedsAnOpenSandboxServer(t *testing.T) {
	for body, ok := range map[string]bool{`{"items":[],"pagination":{"hasNextPage":false}}`: true, `{"ok":true}`: false, "hello": false} {
		err := client(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }).Ping(t.Context())
		if (err == nil) != ok {
			t.Errorf("%s: %v", body, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err := client(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }).Ping(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
