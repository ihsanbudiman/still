package mcpserver_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"still/internal/auth"
	"still/internal/httpserver"
	"still/internal/testdb"
)

type bearerTransport struct{ secret string }

func (t *bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+t.secret)
	return http.DefaultTransport.RoundTrip(clone)
}

func callAPI(t *testing.T, app *httpserver.Application, ctx context.Context, method, path, key string, body any, want int) []byte {
	t.Helper()
	var reader *strings.Reader
	if body == nil {
		reader = strings.NewReader("")
	} else {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = strings.NewReader(string(data))
	}
	r := httptest.NewRequestWithContext(ctx, method, path, reader)
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	app.API.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}

func decodeObject(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return out
}

func idOf(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return id
}

// The MCP endpoint through the real application, database and token auth:
// plan a sprint, edit a doc, and record the history source as mcp.
func TestMCPPlansSprintAndEditsDocWithWriteToken(t *testing.T) {
	db := testdb.New(t)
	ctx := t.Context()

	workspace := idOf(t, db, `INSERT INTO workspaces(name) VALUES ('MCP') RETURNING id`)
	admin := idOf(t, db, `INSERT INTO users(name,email,password_hash) VALUES ('admin','admin@example.test','unused') RETURNING id`)
	member := idOf(t, db, `INSERT INTO users(name,email,password_hash) VALUES ('member','member@example.test','unused') RETURNING id`)
	if _, err := db.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin'),($1,$3,'member')`, workspace, admin, member); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "200.html"), []byte("<!doctype html><script>1</script>"), 0600); err != nil {
		t.Fatal(err)
	}
	web, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { web.Close() })
	app, err := httpserver.NewApplication(web, "mcp-integration", db.Ping, db, "https://still.test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Set up a workspace-visible project and one issue as the admin.
	adminPrincipal := auth.CredentialPrincipal(workspace, admin, func(context.Context, auth.Querier) (bool, error) { return true, nil })
	setupCtx := auth.WithPrincipal(ctx, adminPrincipal)
	callAPI(t, app, setupCtx, http.MethodPost, "/api/v1/projects", "mcp-project", map[string]any{
		"key": "MC", "name": "MCP project", "leadId": admin, "visibility": "workspace",
	}, http.StatusCreated)
	project := idOf(t, db, `SELECT id FROM projects WHERE workspace_id=$1 AND key='MC'`, workspace)
	column := idOf(t, db, `SELECT id FROM columns WHERE project_id=$1 ORDER BY position LIMIT 1`, project)
	issueBody := callAPI(t, app, setupCtx, http.MethodPost, "/api/v1/projects/MC/issues", "mcp-issue", map[string]any{
		"title": "Plan me", "columnId": column,
	}, http.StatusCreated)
	issue := decodeObject(t, issueBody)
	issueID, _ := issue["id"].(string)
	if issueID == "" {
		t.Fatalf("issue missing id: %s", issueBody)
	}

	// Create a token row in the documented format.
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	secret := "still_pat_" + base64.RawURLEncoding.EncodeToString(raw[:])
	digest := sha256.Sum256([]byte(secret))
	if _, err := db.Exec(ctx, `INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,scopes,expires_at)
		VALUES ($1,$2,'integration test',$3,$4,ARRAY['read','write']::text[],now()+interval '1 hour')`,
		workspace, member, secret[:16], digest[:]); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "integration-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: &bearerTransport{secret: secret}},
		DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("%s failed: %+v", name, res.Content)
		}
		if len(res.Content) == 0 {
			t.Fatalf("%s returned no content", name)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s returned %#v", name, res.Content[0])
		}
		return decodeObject(t, []byte(text.Text))
	}

	contextResult := call("get_context", map[string]any{})
	if me, _ := contextResult["me"].(map[string]any); me == nil {
		t.Fatalf("get_context returned %v", contextResult)
	}

	sprint := call("save_sprint", map[string]any{
		"project": "MC", "name": "Sprint 1", "goal": "Plan the work",
		"startDate": nil, "endDate": nil, "timezone": "UTC", "nonWorkingDays": []int{6, 7},
	})
	sprintID, _ := sprint["id"].(string)
	if sprintID == "" {
		t.Fatalf("save_sprint returned %v", sprint)
	}

	readIssue := call("get_issue", map[string]any{"issue": "MC-1"})
	issueValue, _ := readIssue["issue"].(map[string]any)
	if issueValue == nil {
		t.Fatalf("get_issue returned %v", readIssue)
	}
	call("move_issue", map[string]any{
		"issue": "MC-1", "to": "sprint", "sprintId": sprintID,
		"expectedSprintId": nil, "expectedPositionVersion": issueValue["positionVersion"],
	})

	page := call("save_doc", map[string]any{
		"action": "create", "project": "MC", "title": "MCP Notes", "text": "# Notes\n\nFirst version.",
	})
	docID, _ := page["id"].(string)
	if docID == "" {
		t.Fatalf("save_doc create returned %v", page)
	}
	call("save_doc", map[string]any{
		"action": "save", "docId": docID, "title": "MCP Notes",
		"text": "# Notes\n\nEdited through MCP.", "expectedVersion": page["version"],
	})

	var source string
	if err := db.QueryRow(ctx, `SELECT source FROM issue_history WHERE issue_id=$1 AND action='plan' ORDER BY created_at DESC LIMIT 1`, issueID).Scan(&source); err != nil {
		t.Fatalf("history lookup: %v", err)
	}
	if source != "mcp" {
		t.Fatalf("history source = %q, want mcp", source)
	}
	var state string
	if err := db.QueryRow(ctx, `SELECT state FROM sprints WHERE id=$1`, sprintID).Scan(&state); err != nil || state != "planned" {
		t.Fatalf("sprint state = %q (%v), want planned", state, err)
	}
	var docVersion int
	var docText string
	if err := db.QueryRow(ctx, `SELECT d.version,v.plain_text FROM docs d
		JOIN doc_versions v ON v.project_id=d.project_id AND v.doc_id=d.id AND v.version=d.version
		WHERE d.id=$1`, docID).Scan(&docVersion, &docText); err != nil {
		t.Fatalf("doc lookup: %v", err)
	}
	if docVersion != 2 || !strings.Contains(docText, "Edited through MCP.") {
		t.Fatalf("doc version=%d text=%q", docVersion, docText)
	}
}
