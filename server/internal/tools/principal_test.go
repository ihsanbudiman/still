package tools_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"still/internal/auth"
	"still/internal/change"
	"still/internal/tools"
)

// workspaceProject is open to everyone in Home and holds issue APP-1.
func (b *bench) workspaceProject() (columnID, issueID string) {
	b.t.Helper()
	made := b.call("admin", "create_project", b.nextKey(), args{"key": "APP", "name": "App", "leadId": b.user("admin"), "visibility": "workspace"})
	if made.Err != nil {
		b.t.Fatal(made.Err)
	}
	columnID = b.value(`SELECT id FROM columns ORDER BY position LIMIT 1`)
	issue := b.call("member", "create_issue", b.nextKey(), args{"project": "APP", "title": "First", "columnId": columnID})
	if issue.Err != nil {
		b.t.Fatal(issue.Err)
	}
	return columnID, b.parse(issue.Content).at("id").str()
}

func (b *bench) as(p auth.Principal, origin change.Origin, tool string, in args) tools.Result {
	b.t.Helper()
	data, err := json.Marshal(in)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.exec.Run(b.t.Context(), tools.Call{Tool: tool, Arguments: data, Principal: p, Scopes: everyScope, Origin: origin, Key: b.nextKey()})
}

// A token revoked, or a person blocked, while a request waits for a lock must
// not be able to finish the change.
func TestAccessIsCheckedAgainInsideTheTransaction(t *testing.T) {
	b := newBench(t)
	column, _ := b.workspaceProject()
	home := b.value(`SELECT id FROM workspaces WHERE name='Home'`)
	member := b.user("member")
	create := args{"project": "APP", "title": "Too late", "columnId": column}
	for name, test := range map[string]struct{ revoke, code string }{
		"credential":  {``, "unauthorized"},
		"deactivated": {`UPDATE memberships SET active=false,auth_version=auth_version+1 WHERE user_id=$1`, "not_found"},
		"demoted":     {`UPDATE memberships SET role='viewer',auth_version=auth_version+1 WHERE user_id=$1`, "forbidden"},
		"two-step":    {`UPDATE workspaces SET require_totp=true WHERE id=(SELECT workspace_id FROM memberships WHERE user_id=$1)`, "unauthorized"},
	} {
		calls := 0
		p := auth.CredentialPrincipal(home, member, func(context.Context, auth.Querier) (bool, error) {
			calls++
			if calls == 1 && test.revoke != "" {
				b.sql(test.revoke, member)
			}
			return calls == 1 || test.revoke != "", nil
		})
		result := b.as(p, change.MCP, "create_issue", create)
		if result.Err == nil || result.Err.Code != test.code || calls == 0 {
			t.Errorf("%s: %+v after %d checks", name, result.Err, calls)
		}
		b.sql(`UPDATE memberships SET active=true,role='member' WHERE user_id=$1`, member)
		b.sql(`UPDATE workspaces SET require_totp=false`)
	}
	if n := b.value(`SELECT count(*)::text FROM issues`); n != "1" {
		t.Errorf("%s issues exist, want 1", n)
	}
	// An empty principal and one for another workspace are nobody here.
	outside := auth.CredentialPrincipal(home, b.user("outside"), func(context.Context, auth.Querier) (bool, error) { return true, nil })
	for _, p := range []auth.Principal{{}, outside} {
		if result := b.as(p, change.MCP, "get_context", args{}); result.Err == nil || result.Err.Code != "unauthorized" {
			t.Errorf("unexpected result: %+v", result.Err)
		}
	}
}

func TestSessionPrincipalEndsWithItsSession(t *testing.T) {
	b := newBench(t)
	b.workspaceProject()
	var p auth.Principal
	var ok bool
	capture := auth.Require(b.db, func(_ http.ResponseWriter, r *http.Request) { p, ok = auth.PrincipalFrom(r.Context()) })
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "member"})
	capture(httptest.NewRecorder(), r)
	if !ok || p.UserID() != b.user("member") {
		t.Fatal("no principal behind the session")
	}
	me := b.as(p, change.Assistant, "get_context", args{})
	if me.Err != nil || b.parse(me.Content).at("me", "user", "name").str() != "member" {
		t.Fatalf("unexpected identity: %+v %s", me.Err, me.Content)
	}
	b.sql(`DELETE FROM sessions WHERE user_id=$1`, b.user("member"))
	if result := b.as(p, change.Assistant, "get_context", args{}); result.Err == nil || result.Err.Code != "unauthorized" {
		t.Errorf("the session is gone but the principal works: %+v", result.Err)
	}
}

func TestPrincipalsCannotBeForgedOrReachTheAccount(t *testing.T) {
	b := newBench(t)
	for name, header := range map[string]string{
		"Authorization": "Bearer admin", "X-Principal": b.user("admin"), "X-Forwarded-User": "admin@example.test", "X-Source": "assistant",
	} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/me", nil)
		r.Header.Set(name, header)
		w := httptest.NewRecorder()
		b.app.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Errorf("%s was accepted: %d", name, w.Code)
		}
	}
	// Even Go code cannot use a principal for the account's own security.
	for _, route := range []string{"POST /api/v1/auth/logout", "GET /api/v1/me/security", "POST /api/v1/me/security/setup", "POST /api/v1/me/security/disable", "POST /api/v1/me/password"} {
		method, path, _ := strings.Cut(route, " ")
		ctx := auth.WithPrincipal(t.Context(), b.principal("admin"))
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		b.app.API.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("%s answered %d", route, w.Code)
		}
	}
}

func TestChangesRecordTheirSource(t *testing.T) {
	b := newBench(t)
	_, issue := b.workspaceProject()
	member := b.principal("member")
	rename := func(origin change.Origin, from, to string) {
		t.Helper()
		result := b.as(member, origin, "update_issue", args{"issue": "APP-1", "changes": []args{{"field": "title", "expected": from, "value": to}}})
		if result.Err != nil {
			t.Fatal(result.Err)
		}
	}
	rename(change.MCP, "First", "Second")
	rename(change.Assistant, "Second", "Third")
	b.send("member", "PATCH", "/api/v1/issues/"+issue, `{"changes":[{"field":"title","expected":"Third","value":"Fourth"}]}`, 200)
	bulk := b.as(member, change.Assistant, "bulk_update_issues", args{"project": "APP", "action": "edit",
		"items": []args{{"id": issue, "changes": []args{{"field": "title", "expected": "Fourth", "value": "Fifth"}}}}})
	if bulk.Err != nil {
		t.Fatal(bulk.Err)
	}
	if got := b.value(`SELECT string_agg(source,' ' ORDER BY created_at) FROM issue_history WHERE before_state->>'title' <> after_state->>'title'`); got != "mcp assistant api assistant.bulk" {
		t.Errorf("history says %q", got)
	}
}

// The first save stays, the report says so, and a retry with the same key
// finishes the rest without repeating it.
func TestPartialUpdateCanBeRetried(t *testing.T) {
	b := newBench(t)
	_, issue := b.workspaceProject()
	in := args{"issue": issue, "changes": []args{{"field": "title", "expected": "First", "value": "Second"}},
		"estimateMinutes": 60, "expectedEstimateMinutes": 30}
	result := b.call("member", "update_issue", "same-key", in)
	if !result.Partial || result.Err == nil || !slices.Equal(result.Completed, []string{"editIssue"}) {
		t.Fatalf("unexpected result: %+v %+v", result, result.Err)
	}
	if title := b.value(`SELECT title FROM issues WHERE id=$1`, issue); title != "Second" {
		t.Fatalf("the report and the title differ: %s", title)
	}
	b.sql(`INSERT INTO issue_estimates(project_id,issue_id,minutes) SELECT project_id,id,30 FROM issues WHERE id=$1`, issue)
	result = b.call("member", "update_issue", "same-key", in)
	if result.Err != nil || !slices.Equal(result.Completed, []string{"editIssue", "setEstimate"}) {
		t.Fatalf("unexpected retry: %+v %+v", result, result.Err)
	}
	if n := b.value(`SELECT count(*)::text FROM issue_history WHERE issue_id=$1 AND before_state->>'title' <> after_state->>'title'`, issue); n != "1" {
		t.Errorf("the title changed %s times", n)
	}
	// The same key with other content is refused, not silently ignored.
	in["changes"] = []args{{"field": "title", "expected": "Second", "value": "Third"}}
	if result = b.call("member", "update_issue", "same-key", in); result.Err == nil || result.Partial {
		t.Errorf("a reused key was accepted: %+v", result)
	}
}
