package httpserver

import (
	"os"
	"strings"
	"testing"
)

type permissionScope string

const (
	publicRoute    permissionScope = "public"
	self           permissionScope = "authenticated"
	workspaceAdmin permissionScope = "workspace admin"
	projectReader  permissionScope = "visible, all roles"
	projectEditor  permissionScope = "visible, admin or member"
	projectAdmin   permissionScope = "visible, admin only"
)

type permissionRoute struct {
	method, path string
	scope        permissionScope
	success      int
}

// Keep expectations independent of role_permissions and the API specification.
// Comment, worklog and file mutations here target the caller's own content.
var permissionRoutes = map[string]permissionRoute{
	"getVersion":               {"GET", "/api/v1/version", publicRoute, 200},
	"getHealth":                {"GET", "/healthz", publicRoute, 200},
	"getReadiness":             {"GET", "/readyz", publicRoute, 200},
	"login":                    {"POST", "/api/v1/auth/login", publicRoute, 200},
	"logout":                   {"POST", "/api/v1/auth/logout", self, 204},
	"getMe":                    {"GET", "/api/v1/me", self, 200},
	"listMembers":              {"GET", "/api/v1/members", workspaceAdmin, 200},
	"listProjects":             {"GET", "/api/v1/projects", self, 200},
	"createProject":            {"POST", "/api/v1/projects", workspaceAdmin, 201},
	"getProject":               {"GET", "/api/v1/projects/{key}", projectReader, 200},
	"getBoard":                 {"GET", "/api/v1/boards/{id}/cards", projectReader, 200},
	"listIssues":               {"GET", "/api/v1/projects/{key}/issues", projectReader, 200},
	"createIssue":              {"POST", "/api/v1/projects/{key}/issues", projectEditor, 201},
	"getIssue":                 {"GET", "/api/v1/projects/{key}/issues/{number}", projectReader, 200},
	"moveIssue":                {"POST", "/api/v1/issues/{id}/move", projectEditor, 200},
	"getIssueOptions":          {"GET", "/api/v1/projects/{key}/issue-options", projectReader, 200},
	"getIssueDevelopment":      {"GET", "/api/v1/issues/{id}/development", projectReader, 200},
	"createIssueBranch":        {"POST", "/api/v1/issues/{id}/branches", projectEditor, 201},
	"getIssueView":             {"GET", "/api/v1/projects/{key}/issue-view", projectReader, 200},
	"searchIssues":             {"GET", "/api/v1/search", projectReader, 200},
	"editIssue":                {"PATCH", "/api/v1/issues/{id}", projectEditor, 200},
	"deleteIssue":              {"DELETE", "/api/v1/issues/{id}", projectEditor, 200},
	"saveBody":                 {"PUT", "/api/v1/issues/{id}/body", projectEditor, 200},
	"duplicateIssue":           {"POST", "/api/v1/issues/{id}/duplicate", projectEditor, 201},
	"restoreBatch":             {"POST", "/api/v1/delete-batches/{id}/restore", projectEditor, 200},
	"bulkIssues":               {"POST", "/api/v1/projects/{key}/issues/bulk", projectEditor, 200},
	"createLabel":              {"POST", "/api/v1/projects/{key}/labels", projectEditor, 201},
	"deleteLabel":              {"DELETE", "/api/v1/projects/{key}/labels/{id}", projectEditor, 200},
	"createRelease":            {"POST", "/api/v1/projects/{key}/releases", projectEditor, 201},
	"getComments":              {"GET", "/api/v1/issues/{id}/comments", projectReader, 200},
	"createComment":            {"POST", "/api/v1/issues/{id}/comments", projectReader, 201},
	"getHistory":               {"GET", "/api/v1/issues/{id}/history", projectReader, 200},
	"editComment":              {"PATCH", "/api/v1/comments/{id}", projectReader, 200},
	"deleteComment":            {"DELETE", "/api/v1/comments/{id}", projectReader, 200},
	"createBoard":              {"POST", "/api/v1/projects/{key}/boards", projectAdmin, 201},
	"updateBoard":              {"PUT", "/api/v1/projects/{key}/boards/{id}", projectAdmin, 200},
	"deleteBoard":              {"DELETE", "/api/v1/projects/{key}/boards/{id}", projectAdmin, 200},
	"createColumn":             {"POST", "/api/v1/projects/{key}/columns", projectAdmin, 201},
	"updateColumn":             {"PUT", "/api/v1/projects/{key}/columns/{id}", projectAdmin, 200},
	"orderColumns":             {"PUT", "/api/v1/projects/{key}/columns/order", projectAdmin, 200},
	"getColumnImpact":          {"GET", "/api/v1/projects/{key}/columns/{id}/impact", projectAdmin, 200},
	"deleteColumn":             {"POST", "/api/v1/projects/{key}/columns/{id}/delete", projectAdmin, 200},
	"createSprint":             {"POST", "/api/v1/projects/{key}/sprints", projectEditor, 201},
	"updateSprint":             {"PUT", "/api/v1/projects/{key}/sprints/{id}", projectEditor, 200},
	"deleteSprint":             {"DELETE", "/api/v1/projects/{key}/sprints/{id}", projectEditor, 200},
	"startSprint":              {"POST", "/api/v1/sprints/{id}/start", projectEditor, 200},
	"completeSprint":           {"POST", "/api/v1/sprints/{id}/complete", projectEditor, 200},
	"planIssue":                {"POST", "/api/v1/issues/{id}/plan", projectEditor, 200},
	"getBurndown":              {"GET", "/api/v1/sprints/{id}/burndown", projectReader, 200},
	"getTimeline":              {"GET", "/api/v1/projects/{key}/timeline", projectReader, 200},
	"getDocs":                  {"GET", "/api/v1/projects/{key}/docs", projectReader, 200},
	"createDoc":                {"POST", "/api/v1/projects/{key}/docs", projectEditor, 201},
	"getDoc":                   {"GET", "/api/v1/docs/{id}", projectReader, 200},
	"saveDoc":                  {"PUT", "/api/v1/docs/{id}", projectEditor, 200},
	"deleteDoc":                {"DELETE", "/api/v1/docs/{id}", projectEditor, 200},
	"moveDoc":                  {"PATCH", "/api/v1/docs/{id}/parent", projectEditor, 200},
	"duplicateDoc":             {"POST", "/api/v1/docs/{id}/duplicate", projectEditor, 201},
	"getDocVersions":           {"GET", "/api/v1/docs/{id}/versions", projectReader, 200},
	"getDocVersion":            {"GET", "/api/v1/docs/{id}/version", projectReader, 200},
	"restoreDoc":               {"POST", "/api/v1/docs/{id}/restore", projectEditor, 200},
	"getDocComments":           {"GET", "/api/v1/docs/{id}/comments", projectReader, 200},
	"createDocComment":         {"POST", "/api/v1/docs/{id}/comments", projectReader, 201},
	"createInlineComment":      {"POST", "/api/v1/docs/{id}/inline-comments", projectReader, 201},
	"getReplies":               {"GET", "/api/v1/comments/{id}/replies", projectReader, 200},
	"setResolution":            {"PUT", "/api/v1/comments/{id}/resolution", projectReader, 200},
	"setReaction":              {"PUT", "/api/v1/comments/{id}/reactions", projectReader, 200},
	"getWatchers":              {"GET", "/api/v1/issues/{id}/watchers", projectReader, 200},
	"setWatching":              {"PUT", "/api/v1/issues/{id}/watchers", projectReader, 200},
	"getWorklogs":              {"GET", "/api/v1/issues/{id}/worklogs", projectReader, 200},
	"createWorklog":            {"POST", "/api/v1/issues/{id}/worklogs", projectEditor, 201},
	"setEstimate":              {"PUT", "/api/v1/issues/{id}/estimate", projectEditor, 200},
	"editWorklog":              {"PATCH", "/api/v1/worklogs/{id}", projectEditor, 200},
	"deleteWorklog":            {"DELETE", "/api/v1/worklogs/{id}", projectEditor, 200},
	"getLinks":                 {"GET", "/api/v1/issues/{id}/links", projectReader, 200},
	"linkIssue":                {"POST", "/api/v1/issues/{id}/links", projectEditor, 201},
	"editLink":                 {"PATCH", "/api/v1/issue-links/{id}", projectEditor, 200},
	"unlinkIssue":              {"DELETE", "/api/v1/issue-links/{id}", projectEditor, 200},
	"linkDoc":                  {"PUT", "/api/v1/issues/{id}/docs", projectEditor, 200},
	"getIssueAttachments":      {"GET", "/api/v1/issues/{id}/attachments", projectReader, 200},
	"uploadIssueAttachment":    {"POST", "/api/v1/issues/{id}/attachments", projectEditor, 201},
	"getDocAttachments":        {"GET", "/api/v1/docs/{id}/attachments", projectReader, 200},
	"uploadDocAttachment":      {"POST", "/api/v1/docs/{id}/attachments", projectEditor, 201},
	"removeAttachment":         {"DELETE", "/api/v1/attachments/{id}", projectEditor, 200},
	"getInbox":                 {"GET", "/api/v1/inbox", self, 200},
	"getInboxCount":            {"GET", "/api/v1/inbox/unread-count", self, 200},
	"updateInbox":              {"PUT", "/api/v1/inbox/{id}", self, 200},
	"readAll":                  {"POST", "/api/v1/inbox/read-all", self, 200},
	"downloadAttachment":       {"GET", "/api/v1/attachments/{id}/content", projectReader, 200},
	"getDocSummary":            {"GET", "/api/v1/docs/{id}/summary", projectReader, 200},
	"getWorkspaceSettings":     {"GET", "/api/v1/admin/workspace", workspaceAdmin, 200},
	"updateWorkspaceSettings":  {"PATCH", "/api/v1/admin/workspace", workspaceAdmin, 200},
	"setSignInPolicy":          {"PUT", "/api/v1/admin/sign-in", workspaceAdmin, 200},
	"getPeople":                {"GET", "/api/v1/admin/people", workspaceAdmin, 200},
	"updateMember":             {"PATCH", "/api/v1/admin/people/{id}", workspaceAdmin, 200},
	"issueHandoff":             {"POST", "/api/v1/admin/handoffs", workspaceAdmin, 201},
	"revokeHandoff":            {"DELETE", "/api/v1/admin/handoffs/{id}", workspaceAdmin, 200},
	"dismissAccessRequest":     {"DELETE", "/api/v1/admin/requests/{id}", workspaceAdmin, 200},
	"getRoleMatrix":            {"GET", "/api/v1/admin/roles", workspaceAdmin, 200},
	"getAdminProjects":         {"GET", "/api/v1/admin/projects", workspaceAdmin, 200},
	"getProjectSettings":       {"GET", "/api/v1/projects/{key}/settings", projectAdmin, 200},
	"getProjectGithub":         {"GET", "/api/v1/projects/{key}/github", projectAdmin, 200},
	"saveGithubRules":          {"PUT", "/api/v1/projects/{key}/github/rules", projectAdmin, 200},
	"updateProjectSettings":    {"PATCH", "/api/v1/projects/{key}/settings", projectAdmin, 200},
	"setProjectGrant":          {"PUT", "/api/v1/projects/{key}/access", projectAdmin, 200},
	"getAuditLog":              {"GET", "/api/v1/admin/audit", workspaceAdmin, 200},
	"completeChallenge":        {"POST", "/api/v1/auth/challenge", publicRoute, 200},
	"requestAccountAccess":     {"POST", "/api/v1/auth/requests", publicRoute, 204},
	"acceptInvitation":         {"POST", "/api/v1/auth/invitations/accept", publicRoute, 204},
	"resetPassword":            {"POST", "/api/v1/auth/password/reset", publicRoute, 204},
	"getAccountSecurity":       {"GET", "/api/v1/me/security", self, 200},
	"beginTotpSetup":           {"POST", "/api/v1/me/security/setup", self, 200},
	"confirmTotp":              {"POST", "/api/v1/me/security/confirm", self, 200},
	"refreshRecoveryCodes":     {"POST", "/api/v1/me/security/recovery-codes", self, 200},
	"disableTotp":              {"POST", "/api/v1/me/security/disable", self, 204},
	"changePassword":           {"POST", "/api/v1/me/password", self, 204},
	"previewCsv":               {"POST", "/api/v1/projects/{key}/csv/preview", projectAdmin, 200},
	"applyCsv":                 {"POST", "/api/v1/projects/{key}/csv/apply", projectAdmin, 200},
	"previewCsvExport":         {"POST", "/api/v1/projects/{key}/csv/export-preview", projectEditor, 200},
	"exportCsv":                {"POST", "/api/v1/projects/{key}/csv/export", projectEditor, 200},
	"getOperations":            {"GET", "/api/v1/admin/operations", workspaceAdmin, 200},
	"getAssistant":             {"GET", "/api/v1/assistant", self, 200},
	"listConversations":        {"GET", "/api/v1/assistant/conversations", self, 200},
	"getConversation":          {"GET", "/api/v1/assistant/conversations/{id}", self, 200},
	"deleteConversation":       {"DELETE", "/api/v1/assistant/conversations/{id}", self, 200},
	"sendAssistantMessage":     {"POST", "/api/v1/assistant/messages", self, 200},
	"continueConversation":     {"POST", "/api/v1/assistant/conversations/{id}/continue", self, 200},
	"decideAssistantAction":    {"POST", "/api/v1/assistant/actions/{id}/decision", self, 200},
	"getAiSettings":            {"GET", "/api/v1/admin/ai", workspaceAdmin, 200},
	"updateAiSettings":         {"PATCH", "/api/v1/admin/ai", workspaceAdmin, 200},
	"checkAiModel":             {"POST", "/api/v1/admin/ai/check", workspaceAdmin, 200},
	"getAiUsage":               {"GET", "/api/v1/admin/ai/usage", workspaceAdmin, 200},
	"getGithubConnection":      {"GET", "/api/v1/admin/github", workspaceAdmin, 200},
	"saveGithubConnection":     {"PUT", "/api/v1/admin/github", workspaceAdmin, 200},
	"disconnectGithub":         {"DELETE", "/api/v1/admin/github", workspaceAdmin, 200},
	"syncGithubConnection":     {"POST", "/api/v1/admin/github/sync", workspaceAdmin, 200},
	"linkGithubRepository":     {"PUT", "/api/v1/admin/github/repositories/{id}", workspaceAdmin, 200},
	"listAgents":               {"GET", "/api/v1/admin/agents", workspaceAdmin, 200},
	"createAgent":              {"POST", "/api/v1/admin/agents", workspaceAdmin, 201},
	"updateAgent":              {"PUT", "/api/v1/admin/agents/{id}", workspaceAdmin, 200},
	"deleteAgent":              {"DELETE", "/api/v1/admin/agents/{id}", workspaceAdmin, 200},
	"pauseAgent":               {"PUT", "/api/v1/admin/agents/{id}/paused", workspaceAdmin, 200},
	"testAgent":                {"POST", "/api/v1/admin/agents/{id}/test", workspaceAdmin, 200},
	"createAgentProvider":      {"POST", "/api/v1/admin/agent-providers", workspaceAdmin, 201},
	"updateAgentProvider":      {"PUT", "/api/v1/admin/agent-providers/{id}", workspaceAdmin, 200},
	"deleteAgentProvider":      {"DELETE", "/api/v1/admin/agent-providers/{id}", workspaceAdmin, 200},
	"getAgentConnection":       {"GET", "/api/v1/admin/agent-connection", workspaceAdmin, 200},
	"saveAgentConnection":      {"PUT", "/api/v1/admin/agent-connection", workspaceAdmin, 200},
	"deleteAgentConnection":    {"DELETE", "/api/v1/admin/agent-connection", workspaceAdmin, 200},
	"testAgentConnection":      {"POST", "/api/v1/admin/agent-connection/test", workspaceAdmin, 200},
	"getIssueDelegation":       {"GET", "/api/v1/issues/{id}/delegation", projectReader, 200},
	"delegateIssue":            {"POST", "/api/v1/issues/{id}/delegation", projectEditor, 201},
	"getProjectAgents":         {"GET", "/api/v1/projects/{key}/agents", projectReader, 200},
	"updateProjectAgents":      {"PUT", "/api/v1/projects/{key}/agents", projectEditor, 200},
	"getProjectAgentActivity":  {"GET", "/api/v1/projects/{key}/agents/activity", projectReader, 200},
	"listProjectAgentSessions": {"GET", "/api/v1/projects/{key}/agents/sessions", projectReader, 200},
	"previewProjectAutoPickup": {"GET", "/api/v1/projects/{key}/agents/preview", projectReader, 200},
	"setProjectAgentsPaused":   {"PUT", "/api/v1/projects/{key}/agents/paused", projectEditor, 200},
	"tickProjectAutoPickup":    {"POST", "/api/v1/projects/{key}/agents/tick", projectEditor, 200},
	"setIssueAgentHold":        {"PUT", "/api/v1/issues/{id}/agent-hold", projectEditor, 200},
	"listAdminAgentSessions":   {"GET", "/api/v1/admin/agent-sessions", workspaceAdmin, 200},
	"setAdminAgentsPaused":     {"PUT", "/api/v1/admin/agents-paused", workspaceAdmin, 200},
	"getAgentSession":          {"GET", "/api/v1/agent-sessions/{id}", projectReader, 200},
	"replyToAgent":             {"POST", "/api/v1/agent-sessions/{id}/reply", projectEditor, 200},
	"stopAgentSession":         {"POST", "/api/v1/agent-sessions/{id}/stop", projectEditor, 200},
	"advanceAgentSession":      {"POST", "/api/v1/agent-sessions/{id}/advance", projectEditor, 200},
	"receiveGithubWebhook":     {"POST", "/api/v1/github/webhook", publicRoute, 202},
	"listMyTokens":             {"GET", "/api/v1/account/tokens", self, 200},
	"createToken":              {"POST", "/api/v1/account/tokens", self, 201},
	"revokeMyToken":            {"DELETE", "/api/v1/account/tokens/{id}", self, 200},
	"listAllTokens":            {"GET", "/api/v1/admin/tokens", workspaceAdmin, 200},
	"revokeAnyToken":           {"DELETE", "/api/v1/admin/tokens/{id}", workspaceAdmin, 200},
}

// Deliberately only parse the paths / method / operationId outline used by
// this repository. Fail rather than silently ignore an unfamiliar path item.
func TestPermissionInventory(t *testing.T) {
	spec, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(spec), "\npaths:\n")
	paths, _, end := strings.Cut(tail, "\ncomponents:")
	if !ok || !end {
		t.Fatal("expected OpenAPI paths followed by components")
	}
	seen := map[string]bool{}
	routes := map[string]bool{}
	var path, method string
	for _, line := range strings.Split(paths, "\n") {
		field := strings.TrimSpace(line)
		if field == "" || strings.HasPrefix(field, "#") {
			continue
		}
		switch {
		case strings.HasPrefix(line, "      operationId:"):
			id := strings.TrimSpace(strings.TrimPrefix(field, "operationId:"))
			route, found := permissionRoutes[id]
			if !found || route.method != method || route.path != path || seen[id] {
				t.Errorf("unmatched or duplicate operation: %s %s (%s)", method, path, id)
			}
			seen[id] = true
			method = ""
		case strings.HasPrefix(line, "      "):
			continue
		case method != "":
			t.Fatalf("missing operationId for %s %s", method, path)
		case strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":"):
			path = strings.TrimSuffix(field, ":")
		case strings.HasPrefix(line, "    ") && strings.HasSuffix(line, ":"):
			method = strings.ToUpper(strings.TrimSuffix(field, ":"))
			key := method + " " + path
			if routes[key] {
				t.Fatalf("duplicate route %s", key)
			}
			routes[key] = true
		default:
			t.Fatalf("unexpected OpenAPI paths entry: %q", line)
		}
	}
	if method != "" {
		t.Errorf("missing operationId for %s %s", method, path)
	}
	for id := range permissionRoutes {
		if !seen[id] {
			t.Errorf("%s missing from OpenAPI", id)
		}
	}
}
