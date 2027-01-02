package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"still/internal/auth"
	"still/internal/httpserver"
	"still/internal/testdb"
	"still/internal/tokens"
)

func TestMCPAgentSessionTokenRestrictsToolsAndIssueWrites(t *testing.T) {
	db := testdb.New(t)
	ctx := t.Context()

	ws := idOf(t, db, `INSERT INTO workspaces(name) VALUES ('AgentMCP') RETURNING id`)
	admin := idOf(t, db, `INSERT INTO users(name,email,password_hash) VALUES ('admin','admin@example.test','unused') RETURNING id`)
	agent := idOf(t, db, `INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9') RETURNING id`)
	if _, err := db.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin'),($1,$3,'member')`, ws, admin, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,max_minutes,max_cost_cents,created_by)
		VALUES ($1,$2,'claude-code','anthropic','m',60,500,$3)`, agent, ws, admin); err != nil {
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
	app, err := httpserver.NewApplication(web, "agent-mcp-test", db.Ping, db, "https://still.test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	adminPrincipal := auth.CredentialPrincipal(ws, admin, func(context.Context, auth.Querier) (bool, error) { return true, nil })
	setupCtx := auth.WithPrincipal(ctx, adminPrincipal)
	callAPI(t, app, setupCtx, http.MethodPost, "/api/v1/projects", "p-1", map[string]any{
		"key": "AG", "name": "Agent Project", "leadId": admin, "visibility": "workspace",
	}, http.StatusCreated)
	project := idOf(t, db, `SELECT id FROM projects WHERE workspace_id=$1 AND key='AG'`, ws)
	column := idOf(t, db, `SELECT id FROM columns WHERE project_id=$1 ORDER BY position LIMIT 1`, project)
	issue1 := decodeObject(t, callAPI(t, app, setupCtx, http.MethodPost, "/api/v1/projects/AG/issues", "i-1", map[string]any{
		"title": "Owned issue", "columnId": column,
	}, http.StatusCreated))
	issue2 := decodeObject(t, callAPI(t, app, setupCtx, http.MethodPost, "/api/v1/projects/AG/issues", "i-2", map[string]any{
		"title": "Other issue", "columnId": column,
	}, http.StatusCreated))
	issue1ID, _ := issue1["id"].(string)
	issue2ID, _ := issue2["id"].(string)

	agentSession := idOf(t, db, `INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state)
		VALUES ($1,$2,$3,$4,$5,'{}','working') RETURNING id`, ws, project, issue1ID, agent, admin)
	secret, err := tokens.MintAgentSession(ctx, db, agentSession, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "agent-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: &bearerTransport{secret: secret}},
		DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	listed, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	wantTools := []string{
		"get_context", "get_doc", "get_issue", "get_issue_activity", "get_issue_development",
		"get_project", "list_attachments", "list_docs", "query_issues", "read_attachment",
		"save_comment", "search", "update_issue",
	}
	if !slices.Equal(names, wantTools) {
		t.Fatalf("visible tools mismatch:\n got %v\nwant %v", names, wantTools)
	}

	// Read own issue works.
	gotRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_issue", Arguments: map[string]any{"issue": "AG-1"}})
	if err != nil || gotRes.IsError {
		t.Fatalf("get_issue AG-1 failed: res=%+v err=%v", gotRes, err)
	}
	gotObj := decodeObject(t, []byte(gotRes.Content[0].(*mcp.TextContent).Text))
	issueObj := gotObj["issue"].(map[string]any)
	bodyVersion := issueObj["bodyVersion"]

	// Update own issue by key works.
	updRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_issue", Arguments: map[string]any{
		"issue":               "AG-1",
		"description":         "## Agent handoff\n\nUpdated via MCP.",
		"expectedBodyVersion": bodyVersion,
	}})
	if err != nil || updRes.IsError {
		t.Fatalf("update_issue AG-1 failed: res=%+v err=%v", updRes, err)
	}

	// Update own issue by UUID also works.
	upd2Res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_issue", Arguments: map[string]any{
		"issue":               issue1ID,
		"description":         "## Agent handoff\n\nUpdated again by ID.",
		"expectedBodyVersion": 2,
	}})
	if err != nil || upd2Res.IsError {
		t.Fatalf("update_issue by ID failed: res=%+v err=%v", upd2Res, err)
	}

	// Comment on own issue works.
	cmtRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "save_comment", Arguments: map[string]any{
		"target": "issue", "issue": "AG-1", "text": "Progress note.",
	}})
	if err != nil || cmtRes.IsError {
		t.Fatalf("save_comment AG-1 failed: res=%+v err=%v", cmtRes, err)
	}

	// Moving columns through update_issue is forbidden for agent session tokens.
	for _, args := range []map[string]any{
		{"issue": "AG-1", "columnId": column},
		{"issue": "AG-1", "column": column},
		{"issue": "AG-1", "changes": []map[string]any{{"field": "columnId", "expected": column, "value": column}}},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_issue", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "cannot move issues between columns") {
			t.Fatalf("update_issue %v should reject column changes, got %+v", args, res.Content)
		}
	}

	// Updating another issue (by key or ID) is forbidden.
	for _, target := range []string{"AG-2", issue2ID} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_issue", Arguments: map[string]any{
			"issue": target, "description": "hijack", "expectedBodyVersion": 1,
		}})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "forbidden") {
			t.Fatalf("update_issue %s should be forbidden, got %+v", target, res.Content)
		}
	}

	// Commenting on another issue or on a page is forbidden.
	for _, args := range []map[string]any{
		{"target": "issue", "issue": "AG-2", "text": "nope"},
		{"target": "issue", "issue": issue2ID, "text": "nope"},
		{"target": "page", "docId": issue1ID, "text": "nope"},
		{"target": "edit", "commentId": issue1ID, "expectedVersion": 1, "text": "nope"},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "save_comment", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "forbidden") {
			t.Fatalf("save_comment %v should be forbidden, got %+v", args, res.Content)
		}
	}

	// Revoking the session token immediately blocks /mcp with 401.
	if err := tokens.RevokeAgentSession(ctx, db, agentSession); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked agent token status=%d, want 401", resp.StatusCode)
	}
}
