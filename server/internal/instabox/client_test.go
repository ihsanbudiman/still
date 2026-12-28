package instabox

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreateExecFilesAndDelete(t *testing.T) {
	var calls atomic.Int32
	var created map[string]any
	var deletedHeader string
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ibk_test" {
			t.Fatalf("missing api key on %s %s", r.Method, r.URL.Path)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machines":
			if r.Header.Get("Idempotency-Key") == "" {
				t.Fatal("create lacks idempotency key")
			}
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &created); err != nil {
				t.Fatal(err)
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "op_create", "machineId": "m_1", "state": "queued", "type": "create"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/operations/op_create":
			if r.URL.Query().Get("wait") != "25s" {
				t.Fatalf("wait = %q", r.URL.Query().Get("wait"))
			}
			if polls.Add(1) == 1 {
				writeJSON(w, http.StatusOK, map[string]any{"id": "op_create", "machineId": "m_1", "state": "running", "type": "create"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": "op_create", "machineId": "m_1", "state": "succeeded", "type": "create", "machine": map[string]any{
				"id": "m_1", "name": "still-test", "state": "running", "metadata": map[string]string{"session": "s1"}, "spec": map[string]int{"vcpus": 4, "memMiB": 8192},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machines/m_1/exec":
			var in ExecRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Fatal(err)
			}
			if in.Cmd != "echo hi" || in.Cwd != "/data/home/repo" || in.TimeoutSeconds != 30 {
				t.Fatalf("exec request = %+v", in)
			}
			writeJSON(w, http.StatusOK, map[string]any{"stdout": "hi\n", "stderr": "", "exitCode": 0, "timedOut": false, "truncated": false})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/machines/m_1/files":
			if r.URL.Query().Get("path") != "/data/home/repo/a.txt" || r.URL.Query().Get("parents") != "true" {
				t.Fatalf("upload query = %s", r.URL.RawQuery)
			}
			b, _ := io.ReadAll(r.Body)
			if string(b) != "hello" {
				t.Fatalf("upload body = %q", b)
			}
			writeJSON(w, http.StatusOK, map[string]any{"path": "/data/home/repo/a.txt", "size": 5})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/machines/m_1/files/content":
			if r.URL.Query().Get("path") != "/data/home/repo/a.txt" {
				t.Fatalf("download query = %s", r.URL.RawQuery)
			}
			w.Write([]byte("hello"))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/machines/m_1":
			deletedHeader = r.Header.Get("X-Confirm-Delete")
			if r.Header.Get("Idempotency-Key") == "" {
				t.Fatal("delete lacks idempotency key")
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "op_del", "machineId": "m_1", "state": "queued", "type": "delete"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/operations/op_del":
			writeJSON(w, http.StatusOK, map[string]any{"id": "op_del", "machineId": "m_1", "state": "succeeded", "type": "delete"})
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL, APIKey: "ibk_test", HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.CreateMachine(t.Context(), CreateMachineRequest{
		Name: "still-test", TemplateID: "agent-browser", VCPUs: 4, MemMiB: 8192,
		Metadata: map[string]string{"session": "s1"}, DeleteAfterSeconds: 86400,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "m_1" || m.State != "running" || created["templateId"] != "agent-browser" || created["deleteAfterSeconds"].(float64) != 86400 {
		t.Fatalf("machine=%+v created=%+v", m, created)
	}
	if created["metadata"].(map[string]any)["session"] != "s1" {
		t.Fatalf("metadata=%+v", created["metadata"])
	}
	r, err := c.Exec(t.Context(), "m_1", ExecRequest{Cmd: "echo hi", Cwd: "/data/home/repo", TimeoutSeconds: 30})
	if err != nil || r.ExitCode != 0 || r.Stdout != "hi\n" {
		t.Fatalf("exec result=%+v err=%v", r, err)
	}
	if err := c.UploadFile(t.Context(), "m_1", "/data/home/repo/a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	data, err := c.DownloadFile(t.Context(), "m_1", "/data/home/repo/a.txt")
	if err != nil || string(data) != "hello" {
		t.Fatalf("download=%q err=%v", data, err)
	}
	if err := c.Delete(t.Context(), "m_1"); err != nil {
		t.Fatal(err)
	}
	if deletedHeader != "m_1" {
		t.Fatalf("X-Confirm-Delete = %q", deletedHeader)
	}
	if calls.Load() != 0 {
		t.Fatal("unused")
	}
}

func TestListPaginationAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/machines":
			if r.URL.Query().Get("metadata") != "session:s1" {
				t.Fatalf("metadata = %v", r.URL.Query()["metadata"])
			}
			if r.URL.Query().Get("cursor") == "" {
				writeJSON(w, http.StatusOK, map[string]any{"machines": []map[string]any{{"id": "m_1", "state": "running"}}, "nextCursor": "p2"})
			} else {
				writeJSON(w, http.StatusOK, map[string]any{"machines": []map[string]any{{"id": "m_2", "state": "suspended"}}, "nextCursor": nil})
			}
		case "/v1/machines/m_missing":
			w.Header().Set("Retry-After", "3")
			writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "not_found", "message": "no such machine", "retryable": false, "requestId": "req_1", "operationId": nil}})
		case "/v1/machines/m_fail/exec":
			writeJSON(w, http.StatusOK, map[string]any{"stdout": "", "stderr": "boom", "exitCode": 2, "timedOut": false, "truncated": false})
		default:
			t.Fatalf("unexpected %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	list, err := c.ListMachines(t.Context(), map[string]string{"session": "s1"})
	if err != nil || len(list) != 2 || list[1].ID != "m_2" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	_, err = c.GetMachine(t.Context(), "m_missing")
	if !IsCode(err, "not_found") {
		t.Fatalf("err=%v", err)
	}
	var apiErr *Error
	if !asError(err, &apiErr) || apiErr.Status != 404 || apiErr.RequestID != "req_1" || apiErr.RetryAfter != 3*time.Second {
		t.Fatalf("apiErr=%+v", apiErr)
	}
	// A non-zero command exit is a result, not a request error.
	res, err := c.Exec(t.Context(), "m_fail", ExecRequest{Cmd: "false"})
	if err != nil || res.ExitCode != 2 || res.Stderr != "boom" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestOperationFailureAndDeleteMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machines/m_1/suspend":
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "op_1", "machineId": "m_1", "state": "queued", "type": "suspend"})
		case r.URL.Path == "/v1/operations/op_1":
			writeJSON(w, http.StatusOK, map[string]any{"id": "op_1", "machineId": "m_1", "state": "failed", "type": "suspend", "error": map[string]any{"code": "no_capacity", "message": "full", "retryable": true, "retryAfterSeconds": 60, "operationId": "op_1", "requestId": "r"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/machines/m_gone":
			writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "not_found", "message": "gone", "retryable": false, "requestId": "r", "operationId": nil}})
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	c, _ := New(Options{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	err := c.Pause(t.Context(), "m_1")
	if !IsCode(err, "no_capacity") || !Retryable(err) {
		t.Fatalf("pause err=%v", err)
	}
	var apiErr *Error
	if !asError(err, &apiErr) || apiErr.RetryAfter != time.Minute || apiErr.OperationID != "op_1" {
		t.Fatalf("apiErr=%+v", apiErr)
	}
	if err := c.Delete(t.Context(), "m_gone"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
}

// Refused decides whether Still may forget about a machine, so it must only be
// set when none can exist.
func TestCreateIsRefusedOnlyWithoutAMachine(t *testing.T) {
	failed := func(code string) map[string]any { return map[string]any{"error": map[string]any{"code": code}} }
	for name, c := range map[string]struct {
		create, poll int
		code, state  string
		refused      bool
	}{
		"invalid":          {400, 0, "bad_request", "", true},
		"key":              {401, 0, "invalid_key", "", true},
		"billing":          {402, 0, "credit_exhausted", "", true},
		"scope":            {403, 0, "missing_scope", "", true},
		"conflict":         {409, 0, "feature_disabled", "", true},
		"quota":            {429, 0, "quota_exceeded", "", true},
		"no host":          {503, 0, "no_capacity", "", true},
		"timeout":          {408, 0, "timeout", "", false},
		"same key":         {409, 0, "idempotency_conflict", "", false},
		"error":            {500, 0, "internal", "", false},
		"unavailable":      {503, 0, "host_unavailable", "", false},
		"gateway":          {504, 0, "", "", false},
		"failed, no host":  {202, 200, "no_capacity", "failed", true},
		"failed later":     {202, 200, "start_failed", "failed", false},
		"poll limited":     {202, 429, "rate_limited", "", false},
		"poll unknown":     {202, 404, "not_found", "", false},
		"poll key":         {202, 401, "revoked_key", "", false},
		"poll no capacity": {202, 503, "no_capacity", "", false},
		"poll nonsense":    {202, 200, "no_capacity", "odd", false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := failed(c.code)
				if r.Method == http.MethodPost {
					if c.create == 202 {
						body = map[string]any{"id": "op_1", "machineId": "m_1", "state": "queued"}
					}
					writeJSON(w, c.create, body)
					return
				}
				body["id"], body["state"] = "op_1", c.state
				writeJSON(w, c.poll, body)
			}))
			defer srv.Close()
			client, _ := New(Options{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
			_, err := client.CreateMachine(t.Context(), CreateMachineRequest{})
			var e *Error
			if !asError(err, &e) || e.Refused != c.refused {
				t.Fatalf("%+v %v", e, err)
			}
		})
	}
	// The connection breaks after InstaBox may have read the request.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer srv.Close()
	client, _ := New(Options{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	_, err := client.CreateMachine(t.Context(), CreateMachineRequest{})
	var e *Error
	if !asError(err, &e) || e.Refused {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestNewValidationAndNoKeyLeak(t *testing.T) {
	if _, err := New(Options{}); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("err=%v", err)
	}
	if _, err := New(Options{APIKey: "k", BaseURL: "ftp://bad"}); err == nil {
		t.Fatal("accepted bad URL")
	}
	c, _ := New(Options{APIKey: "ibk_secret", BaseURL: "https://api.instabox.sh"})
	if strings.Contains(c.String(), "ibk_secret") {
		t.Fatalf("String leaks key: %s", c.String())
	}
}

func TestContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := New(Options{APIKey: "k", BaseURL: "http://127.0.0.1:1"})
	if _, err := c.GetMachine(ctx, "m_1"); err == nil {
		t.Fatal("expected cancellation")
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}
