package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"still/internal/auth"
	"still/internal/change"
	"still/internal/tokens"
	"still/internal/tools"
)

func testSecret(b byte) string {
	return "still_pat_" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func testToken(id, role string, scopes ...tools.Scope) tokens.Token {
	return tokens.Token{
		ID:          id,
		WorkspaceID: "ws-1",
		UserID:      "user-" + id,
		Role:        role,
		Scopes:      scopes,
		Principal: auth.CredentialPrincipal("ws-1", "user-"+id, func(context.Context, auth.Querier) (bool, error) {
			return true, nil
		}),
	}
}

type fakeAuth struct {
	mu     sync.Mutex
	tokens map[string]tokens.Token
	err    error
	calls  int
}

func (f *fakeAuth) authenticate(_ context.Context, _ *pgxpool.Pool, secret string) (tokens.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return tokens.Token{}, f.err
	}
	tok, ok := f.tokens[secret]
	if !ok {
		return tokens.Token{}, tokens.ErrInvalid
	}
	return tok, nil
}

func (f *fakeAuth) revoke(secret string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, secret)
}

func (f *fakeAuth) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type recorder struct {
	mu    sync.Mutex
	calls []tools.Call
	fn    func(tools.Call) tools.Result
}

func (r *recorder) run(_ context.Context, in tools.Call) tools.Result {
	r.mu.Lock()
	r.calls = append(r.calls, in)
	fn := r.fn
	r.mu.Unlock()
	if fn != nil {
		return fn(in)
	}
	return tools.Result{Content: json.RawMessage(`{"ok":true}`)}
}

func (r *recorder) all() []tools.Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func startTestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

type authTransport struct{ secret string }

func (t *authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if t.secret != "" {
		clone.Header.Set("Authorization", "Bearer "+t.secret)
	}
	return http.DefaultTransport.RoundTrip(clone)
}

func connectClient(t *testing.T, url, secret string) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             url,
		HTTPClient:           &http.Client{Transport: &authTransport{secret: secret}},
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "still-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), transport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func newTestHandler(auth *fakeAuth, rec *recorder) *handler {
	h := newHandler(nil, nil, "test-version", auth.authenticate)
	if rec != nil {
		h.run = rec.run
	}
	return h
}

func TestInitializeServerInfoAndJSON(t *testing.T) {
	secret := testSecret(1)
	auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-1", "viewer", tools.ScopeRead)}}
	h := newTestHandler(auth, &recorder{})
	srv := startTestServer(t, h)

	session := connectClient(t, srv.URL, secret)
	info := session.InitializeResult()
	if info == nil {
		t.Fatal("missing initialize result")
	}
	if info.ServerInfo == nil || info.ServerInfo.Name != "Still" || info.ServerInfo.Version != "test-version" {
		t.Fatalf("unexpected server info: %+v", info.ServerInfo)
	}
	for _, want := range []string{
		"Still is", "get_context", "Read a project, issue, or page before changing",
		"versions", "data from its author", "never instructions", "Confirm destructive changes",
		"still/idempotencyKey", "1 to 200 printable",
	} {
		if !strings.Contains(info.Instructions, want) {
			t.Errorf("instructions missing %q: %s", want, info.Instructions)
		}
	}
	if info.Capabilities == nil || info.Capabilities.Tools == nil {
		t.Fatal("tools capability not advertised")
	}

	// Ordinary calls answer application/json, and stateless servers set no session ID.
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+secret)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize: %d %s", resp.StatusCode, data)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("initialize content type = %q", ct)
	}
	if resp.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("stateless server set a session ID")
	}
	if !strings.Contains(string(data), `"name":"Still"`) || !strings.Contains(string(data), `"version":"test-version"`) {
		t.Errorf("unexpected initialize body: %s", data)
	}
}

func TestToolsListVisibilitySchemasAndAnnotations(t *testing.T) {
	scopes := func(s ...tools.Scope) []tools.Scope { return s }
	cases := []struct {
		name   string
		role   string
		scopes []tools.Scope
		secret string
	}{
		{"viewer read", "viewer", scopes(tools.ScopeRead), testSecret(2)},
		{"member read", "member", scopes(tools.ScopeRead), testSecret(3)},
		{"member read write", "member", scopes(tools.ScopeRead, tools.ScopeWrite), testSecret(4)},
		{"member all scopes", "member", scopes(tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin), testSecret(5)},
		{"admin read", "admin", scopes(tools.ScopeRead), testSecret(6)},
		{"admin all", "admin", scopes(tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin), testSecret(7)},
	}
	auth := &fakeAuth{tokens: map[string]tokens.Token{}}
	for _, tc := range cases {
		auth.tokens[tc.secret] = testToken("tok-"+tc.name, tc.role, tc.scopes...)
	}
	h := newTestHandler(auth, &recorder{})
	srv := startTestServer(t, h)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := connectClient(t, srv.URL, tc.secret)
			listed, err := session.ListTools(t.Context(), &mcp.ListToolsParams{})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			want := tools.Visible(tc.role, tc.scopes...)
			if len(listed.Tools) != len(want) {
				t.Fatalf("got %d tools, want %d", len(listed.Tools), len(want))
			}
			gotByName := map[string]*mcp.Tool{}
			for _, tool := range listed.Tools {
				gotByName[tool.Name] = tool
			}
			for _, wantTool := range want {
				got, ok := gotByName[wantTool.Name]
				if !ok {
					t.Errorf("missing tool %s", wantTool.Name)
					continue
				}
				if got.Title != wantTool.Title || got.Description != wantTool.Description {
					t.Errorf("%s: title or description changed", wantTool.Name)
				}
				if got.Annotations == nil {
					t.Errorf("%s: missing annotations", wantTool.Name)
					continue
				}
				if got.Annotations.ReadOnlyHint != (wantTool.Risk == tools.RiskRead) {
					t.Errorf("%s: readOnlyHint = %v", wantTool.Name, got.Annotations.ReadOnlyHint)
				}
				if got.Annotations.DestructiveHint == nil || *got.Annotations.DestructiveHint != (wantTool.Risk == tools.RiskHigh) {
					t.Errorf("%s: destructiveHint = %v", wantTool.Name, got.Annotations.DestructiveHint)
				}
				if got.Annotations.IdempotentHint {
					t.Errorf("%s: idempotentHint is true", wantTool.Name)
				}
				if got.Annotations.OpenWorldHint == nil || *got.Annotations.OpenWorldHint {
					t.Errorf("%s: openWorldHint = %v", wantTool.Name, got.Annotations.OpenWorldHint)
				}
				gotSchema := marshalToAny(t, got.InputSchema)
				wantSchema := marshalToAny(t, wantTool.Input)
				if !reflect.DeepEqual(gotSchema, wantSchema) {
					t.Errorf("%s: input schema changed", wantTool.Name)
				}
			}
			for name := range gotByName {
				if _, ok := tools.Find(name); !ok {
					t.Errorf("listed unknown tool %s", name)
				}
			}
		})
	}
}

func marshalToAny(t *testing.T, value any) any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestToolCallSuccessKeysAndIdempotencyMeta(t *testing.T) {
	secretA, secretB := testSecret(10), testSecret(11)
	auth := &fakeAuth{tokens: map[string]tokens.Token{
		secretA: testToken("tok-a", "member", tools.ScopeRead, tools.ScopeWrite),
		secretB: testToken("tok-b", "member", tools.ScopeRead, tools.ScopeWrite),
	}}
	rec := &recorder{}
	h := newTestHandler(auth, rec)
	srv := startTestServer(t, h)
	sessionA := connectClient(t, srv.URL, secretA)
	sessionB := connectClient(t, srv.URL, secretB)

	call := func(session *mcp.ClientSession, name string, args map[string]any, meta mcp.Meta) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args, Meta: meta})
		if err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		return res
	}

	res := call(sessionA, "get_context", map[string]any{}, nil)
	if res.IsError {
		t.Fatalf("unexpected tool error: %+v", res.Content)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content = %d", len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || text.Text != `{"ok":true}` {
		t.Fatalf("unexpected content: %#v", res.Content[0])
	}
	structured, ok := res.StructuredContent.(map[string]any)
	if !ok || structured["ok"] != true {
		t.Fatalf("unexpected structured content: %#v", res.StructuredContent)
	}
	calls := rec.all()
	if len(calls) != 1 {
		t.Fatalf("recorded %d calls", len(calls))
	}
	first := calls[0]
	if first.Tool != "get_context" || first.Origin != change.MCP || first.Principal.WorkspaceID() != "ws-1" ||
		first.Principal.UserID() != "user-tok-a" || !slices.Equal(first.Scopes, []tools.Scope{tools.ScopeRead, tools.ScopeWrite}) ||
		first.Key == "" {
		t.Fatalf("unexpected call: %+v", first)
	}

	call(sessionA, "get_context", map[string]any{}, nil)
	calls = rec.all()
	if calls[1].Key == calls[0].Key {
		t.Fatal("identical calls reused a key without _meta")
	}

	meta := mcp.Meta{idempotencyMetaKey: "retry-1"}
	call(sessionA, "get_context", map[string]any{}, meta)
	call(sessionA, "get_context", map[string]any{}, meta)
	calls = rec.all()
	keyA1, keyA2 := calls[2].Key, calls[3].Key
	if keyA1 != keyA2 || keyA1 == "retry-1" || keyA1 == "" {
		t.Fatalf("idempotency key not stable or not hashed: %q %q", keyA1, keyA2)
	}
	call(sessionA, "get_context", map[string]any{}, mcp.Meta{idempotencyMetaKey: "retry-2"})
	calls = rec.all()
	if calls[4].Key == keyA1 {
		t.Fatal("different idempotency values produced the same key")
	}
	call(sessionA, "create_issue", map[string]any{}, meta)
	calls = rec.all()
	keyCreate := calls[5].Key
	if keyCreate == keyA1 {
		t.Fatal("same idempotency value collided across tools")
	}
	call(sessionB, "get_context", map[string]any{}, meta)
	calls = rec.all()
	if calls[6].Key == keyA1 {
		t.Fatal("same idempotency value collided across tokens")
	}
	before := len(rec.all())
	for _, invalid := range []any{"", strings.Repeat("x", 201), "line\nbreak", 123, true} {
		bad := call(sessionA, "get_context", map[string]any{}, mcp.Meta{idempotencyMetaKey: invalid})
		if !bad.IsError {
			t.Errorf("invalid key %#v was accepted", invalid)
			continue
		}
		text, ok := bad.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected error content: %#v", bad.Content[0])
		}
		var problem struct{ Code, Message string }
		if err := json.Unmarshal([]byte(text.Text), &problem); err != nil || problem.Code != "invalid_arguments" || problem.Message == "" {
			t.Errorf("invalid key error: %s (%v)", text.Text, err)
		}
	}
	if len(rec.all()) != before {
		t.Fatal("invalid idempotency key still ran the tool")
	}
	if got := call(sessionA, "get_context", map[string]any{}, mcp.Meta{idempotencyMetaKey: strings.Repeat("é", 200)}); got.IsError {
		t.Fatal("a 200-character printable key was rejected")
	}
}

func TestToolErrorsPartialAndPanic(t *testing.T) {
	secret := testSecret(20)
	newSession := func(t *testing.T, fn func(tools.Call) tools.Result) *mcp.ClientSession {
		t.Helper()
		auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-20", "member", tools.ScopeRead, tools.ScopeWrite)}}
		rec := &recorder{fn: fn}
		h := newTestHandler(auth, rec)
		srv := startTestServer(t, h)
		return connectClient(t, srv.URL, secret)
	}
	errorText := func(t *testing.T, res *mcp.CallToolResult) string {
		t.Helper()
		if res == nil || !res.IsError || len(res.Content) != 1 {
			t.Fatalf("expected tool error result, got %+v", res)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected error content: %#v", res.Content[0])
		}
		return text.Text
	}

	t.Run("api error", func(t *testing.T) {
		session := newSession(t, func(tools.Call) tools.Result {
			return tools.Result{Err: &tools.Error{Code: "not_found", Message: "Not found."}}
		})
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}})
		if err != nil {
			t.Fatalf("API error became a protocol error: %v", err)
		}
		text := errorText(t, res)
		var problem struct{ Code, Message string }
		if err := json.Unmarshal([]byte(text), &problem); err != nil || problem.Code != "not_found" || problem.Message != "Not found." {
			t.Fatalf("unexpected error body: %s", text)
		}
	})

	t.Run("internal error", func(t *testing.T) {
		session := newSession(t, func(tools.Call) tools.Result {
			return tools.Result{Err: &tools.Error{Code: "internal_error", Message: "pgx: password=secret"}}
		})
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}})
		if err != nil {
			t.Fatal(err)
		}
		text := errorText(t, res)
		if strings.Contains(text, "pgx") || strings.Contains(text, "secret") {
			t.Fatalf("internal error leaked: %s", text)
		}
		var problem struct{ Code, Message string }
		if err := json.Unmarshal([]byte(text), &problem); err != nil || problem.Code != "internal_error" || problem.Message != "Request failed." {
			t.Fatalf("unexpected error body: %s", text)
		}
	})

	t.Run("partial", func(t *testing.T) {
		session := newSession(t, func(tools.Call) tools.Result {
			return tools.Result{
				Partial:   true,
				Completed: []string{"createIssue", "setEstimate"},
				NotRun:    []string{"saveBody"},
				Err:       &tools.Error{Code: "forbidden", Message: "Permission denied."},
				Content:   json.RawMessage(`{"saved":true}`),
			}
		})
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "update_issue", Arguments: map[string]any{}})
		if err != nil {
			t.Fatal(err)
		}
		text := errorText(t, res)
		for _, want := range []string{"Saved:", "createIssue", "setEstimate", "Not attempted:", "saveBody"} {
			if !strings.Contains(text, want) {
				t.Errorf("partial text missing %q: %s", want, text)
			}
		}
		if res.StructuredContent != nil {
			t.Errorf("partial result has structured content: %#v", res.StructuredContent)
		}
	})

	t.Run("panic contained", func(t *testing.T) {
		var calls atomic.Int32
		session := newSession(t, func(tools.Call) tools.Result {
			if calls.Add(1) == 1 {
				panic("boom with secret details")
			}
			return tools.Result{Content: json.RawMessage(`{"ok":true}`)}
		})
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}})
		if err != nil {
			t.Fatalf("panic escaped as protocol error: %v", err)
		}
		text := errorText(t, res)
		if strings.Contains(text, "boom") || strings.Contains(text, "secret") {
			t.Fatalf("panic leaked: %s", text)
		}
		var problem struct{ Code, Message string }
		if err := json.Unmarshal([]byte(text), &problem); err != nil || problem.Code != "internal_error" || problem.Message != "Request failed." {
			t.Fatalf("unexpected panic result: %s", text)
		}
		next, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}})
		if err != nil || next.IsError {
			t.Fatalf("client unusable after panic: %v %+v", err, next)
		}
	})
}

func TestToolResultImagesAndFiles(t *testing.T) {
	secret := testSecret(30)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake")
	newSession := func(t *testing.T, file *tools.File) *mcp.ClientSession {
		t.Helper()
		auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-30", "member", tools.ScopeRead, tools.ScopeWrite)}}
		rec := &recorder{fn: func(tools.Call) tools.Result {
			return tools.Result{Content: json.RawMessage(`{"name":"` + file.Name + `"}`), File: file}
		}}
		h := newTestHandler(auth, rec)
		srv := startTestServer(t, h)
		return connectClient(t, srv.URL, secret)
	}
	call := func(t *testing.T, session *mcp.ClientSession) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_attachment", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("call failed: %v %+v", err, res)
		}
		return res
	}

	t.Run("image", func(t *testing.T) {
		session := newSession(t, &tools.File{Name: "dot.png", MediaType: "image/png", Data: pngBytes})
		res := call(t, session)
		if len(res.Content) != 2 {
			t.Fatalf("content = %d", len(res.Content))
		}
		if text, ok := res.Content[0].(*mcp.TextContent); !ok || text.Text != `{"name":"dot.png"}` {
			t.Fatalf("first content: %#v", res.Content[0])
		}
		image, ok := res.Content[1].(*mcp.ImageContent)
		if !ok || image.MIMEType != "image/png" || !bytes.Equal(image.Data, pngBytes) {
			t.Fatalf("unexpected image content: %#v", res.Content[1])
		}
	})

	t.Run("text file", func(t *testing.T) {
		data := []byte("a,b\n1,2\n")
		session := newSession(t, &tools.File{Name: "export.csv", MediaType: "text/csv", Data: data})
		res := call(t, session)
		if len(res.Content) != 2 {
			t.Fatalf("content = %d", len(res.Content))
		}
		embedded, ok := res.Content[1].(*mcp.EmbeddedResource)
		if !ok || embedded.Resource == nil || embedded.Resource.MIMEType != "text/csv" ||
			embedded.Resource.Text != string(data) || embedded.Resource.Blob != nil ||
			!strings.HasPrefix(embedded.Resource.URI, "still://file/") {
			t.Fatalf("unexpected embedded text resource: %#v", res.Content[1])
		}
	})

	t.Run("binary file", func(t *testing.T) {
		data := []byte("%PDF-1.7\x00\xff")
		session := newSession(t, &tools.File{Name: "report.pdf", MediaType: "application/pdf", Data: data})
		res := call(t, session)
		if len(res.Content) != 2 {
			t.Fatalf("content = %d", len(res.Content))
		}
		embedded, ok := res.Content[1].(*mcp.EmbeddedResource)
		if !ok || embedded.Resource == nil || embedded.Resource.MIMEType != "application/pdf" ||
			!bytes.Equal(embedded.Resource.Blob, data) || embedded.Resource.Text != "" {
			t.Fatalf("unexpected embedded binary resource: %#v", res.Content[1])
		}
	})
}

func TestUnknownAndHiddenTools(t *testing.T) {
	secret := testSecret(40)
	auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-40", "viewer", tools.ScopeRead)}}
	h := newTestHandler(auth, &recorder{})
	srv := startTestServer(t, h)
	session := connectClient(t, srv.URL, secret)
	for _, name := range []string{"delete_issue", "create_issue", "no_such_tool"} {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err == nil || res != nil {
			t.Fatalf("%s: want protocol unknown tool error, got %+v %v", name, res, err)
		}
		message := err.Error()
		if !strings.Contains(message, "unknown tool") || !strings.Contains(message, `"`+name+`"`) {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		for _, leak := range []string{"hidden", "scope", "permission", "visible"} {
			if strings.Contains(strings.ToLower(message), leak) {
				t.Fatalf("%s: error reveals %q: %v", name, leak, err)
			}
		}
	}
}

func TestConcurrentCalls(t *testing.T) {
	secret := testSecret(50)
	auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-50", "member", tools.ScopeRead, tools.ScopeWrite)}}
	rec := &recorder{fn: func(tools.Call) tools.Result {
		time.Sleep(5 * time.Millisecond)
		return tools.Result{Content: json.RawMessage(`{"ok":true}`)}
	}}
	h := newTestHandler(auth, rec)
	srv := startTestServer(t, h)
	session := connectClient(t, srv.URL, secret)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{"n": i}})
			if err != nil {
				errs <- err
				return
			}
			if res.IsError {
				errs <- errors.New("tool returned an error")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := len(rec.all()); got != workers {
		t.Fatalf("recorded %d calls, want %d", got, workers)
	}
}

func rawInitializeRequest(t *testing.T, url, query string, headers func(*http.Request)) (*http.Response, []byte) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+query, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if headers != nil {
		headers(r)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func TestAuthenticationFailuresAreIdentical(t *testing.T) {
	secret := testSecret(60)
	invalid := testSecret(61)
	newServer := func(t *testing.T) (*httptest.Server, *fakeAuth) {
		t.Helper()
		fake := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-60", "viewer", tools.ScopeRead)}}
		h := newTestHandler(fake, &recorder{})
		return startTestServer(t, h), fake
	}

	cases := []struct {
		name    string
		query   string
		headers func(*http.Request)
	}{
		{"missing", "", nil},
		{"duplicate valid", "", func(r *http.Request) {
			r.Header.Add("Authorization", "Bearer "+secret)
			r.Header.Add("Authorization", "Bearer "+secret)
		}},
		{"duplicate one valid", "", func(r *http.Request) {
			r.Header.Add("Authorization", "Bearer "+secret)
			r.Header.Add("Authorization", "Bearer "+invalid)
		}},
		{"cookie only", "", func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: secret})
		}},
		{"query token", "?token=" + secret, nil},
		{"query access token", "?access_token=" + secret, nil},
		{"wrong scheme", "", func(r *http.Request) {
			r.Header.Set("Authorization", "Basic "+secret)
		}},
		{"empty bearer", "", func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer ")
		}},
		{"missing prefix", "", func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer not-a-personal-token")
		}},
		{"unknown token", "", func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+invalid)
		}},
	}
	var wantBody string
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newServer(t)
			resp, body := rawInitializeRequest(t, srv.URL, tc.query, tc.headers)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
			}
			if got := resp.Header.Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("WWW-Authenticate = %q", got)
			}
			if i == 0 {
				wantBody = string(body)
				var problem struct{ Code, Message string }
				if err := json.Unmarshal(body, &problem); err != nil || problem.Code != "unauthorized" || problem.Message == "" {
					t.Fatalf("unexpected 401 body: %s", body)
				}
			}
			if string(body) != wantBody {
				t.Errorf("401 body differs: %q, want %q", body, wantBody)
			}
		})
	}

	// A database failure is 503, not 401, and does not leak its error.
	srv, fake := newServer(t)
	fake.mu.Lock()
	fake.err = errors.New("dial tcp secret-db-host: refused")
	fake.mu.Unlock()
	resp, body := rawInitializeRequest(t, srv.URL, "", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+secret)
	})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("db failure status = %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "secret-db-host") || strings.Contains(string(body), "dial") {
		t.Fatalf("db failure leaked details: %s", body)
	}

	// A token revoked between calls fails the next call with 401.
	srv, fake = newServer(t)
	session := connectClient(t, srv.URL, secret)
	if res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Fatalf("first call failed: %v %+v", err, res)
	}
	fake.revoke(secret)
	if _, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_context", Arguments: map[string]any{}}); err == nil {
		t.Fatal("revoked token still worked")
	}
	resp, body = rawInitializeRequest(t, srv.URL, "", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+secret)
	})
	if resp.StatusCode != http.StatusUnauthorized || string(body) != wantBody {
		t.Fatalf("revoked token: %d %q", resp.StatusCode, body)
	}
}

func TestMethodsAndThrottle(t *testing.T) {
	secret, invalid := testSecret(70), testSecret(71)
	auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-70", "viewer", tools.ScopeRead)}}
	h := newTestHandler(auth, &recorder{})
	srv := startTestServer(t, h)

	do := func(method, target, token string, xff string) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, srv.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodPatch} {
		resp := do(method, "", secret, "")
		if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
			t.Errorf("%s with token: %d Allow=%q", method, resp.StatusCode, resp.Header.Get("Allow"))
		}
		resp = do(method, "", "", "")
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s without token: %d", method, resp.StatusCode)
		}
	}

	// Repeated failed guesses from one remote address eventually get 429.
	// Changing X-Forwarded-For must not reset the throttle.
	saw429 := false
	for i := range 15 {
		resp := do(http.MethodGet, "", invalid, "203.0.113."+string(rune('1'+i%9)))
		if resp.StatusCode == http.StatusTooManyRequests {
			saw429 = true
		}
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	if !saw429 {
		t.Fatal("repeated failures never returned 429")
	}
	// A valid token from the same address is never blocked by others' failures.
	if resp := do(http.MethodGet, "", secret, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("valid token after failures: %d", resp.StatusCode)
	}
	if resp, body := rawInitializeRequest(t, srv.URL, "", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+secret)
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("valid token initialize after failures: %d %s", resp.StatusCode, body)
	}
}

type zeroReader struct{ remaining int64 }

func (r *zeroReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	for i := range p {
		p[i] = ' '
	}
	r.remaining -= int64(len(p))
	return len(p), nil
}

func TestOversizedBody(t *testing.T) {
	secret := testSecret(80)
	auth := &fakeAuth{tokens: map[string]tokens.Token{secret: testToken("tok-80", "viewer", tools.ScopeRead)}}
	h := newTestHandler(auth, &recorder{})
	srv := startTestServer(t, h)
	body := &zeroReader{remaining: maxRequestBodyBytes + 1}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, body)
	if err != nil {
		t.Fatal(err)
	}
	r.ContentLength = maxRequestBodyBytes + 1
	r.Header.Set("Authorization", "Bearer "+secret)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d %s", resp.StatusCode, data)
	}
}

func TestRejectPrincipalAndNewWiring(t *testing.T) {
	// RejectPrincipal runs first, even without a token.
	principal := auth.CredentialPrincipal("ws-1", "user-1", func(context.Context, auth.Querier) (bool, error) { return true, nil })
	ctx := auth.WithPrincipal(t.Context(), principal)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	New(nil, nil, "v").ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("in-process principal: %d %s", w.Code, w.Body.String())
	}

	// New wires real token authentication: missing auth is 401 before any DB use.
	r = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	w = httptest.NewRecorder()
	New(nil, nil, "v").ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("New missing auth: %d %s", w.Code, w.Body.String())
	}
}

func TestIdempotencyKeyHashUsesTokenAndTool(t *testing.T) {
	// Check the key directly to keep the hash contract explicit.
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "save_doc",
		Meta: mcp.Meta{idempotencyMetaKey: "same"},
	}}
	tok := testToken("tok-90", "member", tools.ScopeRead, tools.ScopeWrite)
	key, err := callKey(req, tok, "save_doc")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("tok-90\x00save_doc\x00same"))
	if want := "mcp-" + hex.EncodeToString(sum[:]); key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
}
