package assistant

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"still/internal/api"
	"still/internal/llm"
	"still/internal/llm/llmtest"
	"still/internal/tools"
)

func TestDecisionRoleLoweredDeactivatedAndConflict(t *testing.T) {
	s := newChatSite(t, "anthropic")
	column := s.seedProject("APP")
	issue := s.seedIssue("APP", column, "Original", "Body")
	issueKey := issue["key"].(string)
	args := `{"issue":"` + issueKey + `","changes":[{"field":"title","expected":"Original","value":"Changed"}]}`
	ctxProject := map[string]any{"kind": "project", "id": "APP"}

	// Role lowered between proposal and approval: no change, action fails.
	s.pushToolTurn(llm.ToolCall{ID: "call-role", Name: "update_issue", Arguments: json.RawMessage(args)})
	w := s.send("member", map[string]any{"text": "Rename", "context": ctxProject})
	requireStatus(t, w, 200)
	events := parseSSE(t, w.Body.String())
	actionID := eventsBy(events, "action")[0].Data["id"].(string)
	convID := events[0].Data["id"].(string)
	s.execSQL(`UPDATE memberships SET role='viewer' WHERE user_id=$1`, s.member)
	loweredW := s.decide("member", actionID, "approve")
	requireStatus(t, loweredW, 200)
	lowered := decodeJSON[api.AssistantAction](t, loweredW)
	if lowered.Status != api.AssistantActionStatusFailed || lowered.Result == nil || !strings.Contains(lowered.Result.Message, "permission") {
		t.Fatalf("unexpected lowered-role outcome: %+v", lowered)
	}
	if s.issueTitle(issueKey) != "Original" {
		t.Fatal("lowered role still changed the issue")
	}
	s.execSQL(`UPDATE memberships SET role='member' WHERE user_id=$1`, s.member)

	// Deactivated user cannot decide.
	s.pushToolTurn(llm.ToolCall{ID: "call-active", Name: "update_issue", Arguments: json.RawMessage(strings.Replace(args, "Changed", "Changed2", 1))})
	w = s.send("member", map[string]any{"conversationId": convID, "text": "Rename again", "context": ctxProject})
	requireStatus(t, w, 200)
	action2 := eventsBy(parseSSE(t, w.Body.String()), "action")[0].Data["id"].(string)
	s.execSQL(`UPDATE memberships SET active=false WHERE user_id=$1`, s.member)
	requireStatus(t, s.decide("member", action2, "approve"), 401)
	if s.issueTitle(issueKey) != "Original" {
		t.Fatal("deactivated user changed the issue")
	}
	s.execSQL(`UPDATE memberships SET active=true WHERE user_id=$1`, s.member)
	requireStatus(t, s.decide("member", action2, "reject"), 200)

	// Edited meanwhile: a version conflict becomes a failed action with advice.
	s.pushToolTurn(llm.ToolCall{ID: "call-conflict", Name: "update_issue", Arguments: json.RawMessage(strings.Replace(args, "Changed", "Changed3", 1))})
	w = s.send("member", map[string]any{"conversationId": convID, "text": "Rename third", "context": ctxProject})
	requireStatus(t, w, 200)
	action3 := eventsBy(parseSSE(t, w.Body.String()), "action")[0].Data["id"].(string)
	s.runTool("admin", "update_issue", map[string]any{
		"issue":   issueKey,
		"changes": []any{map[string]any{"field": "title", "expected": "Original", "value": "Other"}},
	}, "")
	conflictW := s.decide("member", action3, "approve")
	requireStatus(t, conflictW, 200)
	conflict := decodeJSON[api.AssistantAction](t, conflictW)
	if conflict.Status != api.AssistantActionStatusFailed || conflict.Result == nil ||
		!strings.Contains(conflict.Result.Message, "Read the latest state again and propose a new change.") {
		t.Fatalf("unexpected conflict outcome: %+v", conflict)
	}
	if s.issueTitle(issueKey) != "Other" {
		t.Fatal("conflicting edit overwrote the issue")
	}
}

func TestPreviewReadsCurrentDataAndResolvesNames(t *testing.T) {
	s := newChatSite(t, "anthropic")
	column1 := s.seedProject("APP")
	project := s.runTool("admin", "get_project", map[string]any{"project": "APP"}, "").(map[string]any)
	columns := project["columns"].([]any)
	column1 = columns[0].(map[string]any)["id"].(string)
	column2 := columns[1].(map[string]any)["id"].(string)
	issue := s.seedIssue("APP", column1, "Original", "Body")
	issueKey := issue["key"].(string)
	label := s.runTool("admin", "manage_labels_releases", map[string]any{"project": "APP", "kind": "label", "name": "Urgent"}, "").(map[string]any)
	labelID := label["id"].(string)
	sprint := s.runTool("admin", "save_sprint", map[string]any{
		"project": "APP", "name": "Sprint One", "goal": "", "startDate": nil, "endDate": nil,
		"timezone": "UTC", "nonWorkingDays": []any{},
	}, "").(map[string]any)
	sprintID := sprint["id"].(string)
	doc := s.seedDoc("APP", "Design", "Old body")
	docID := doc["id"].(string)

	update, _ := tools.Find("update_issue")
	args, _ := json.Marshal(map[string]any{
		"issue": issueKey,
		"changes": []any{
			map[string]any{"field": "title", "expected": "Original", "value": "New title"},
			map[string]any{"field": "assigneeId", "expected": nil, "value": s.admin},
			map[string]any{"field": "columnId", "expected": column1, "value": column2},
			map[string]any{"field": "sprintId", "expected": nil, "value": sprintID},
		},
		"addLabelIds":         []any{labelID},
		"description":         "New description",
		"expectedBodyVersion": 1,
	})
	preview, err := chatBuildPreview(context.Background(), s.exec, s.principal("member"), chatScopesFor("member"), update, args)
	if err != nil {
		t.Fatal(err)
	}
	card := cardText(preview)
	for _, want := range []string{"Original", "New title", "admin", "Urgent", "Sprint One", "New description"} {
		if !strings.Contains(card, want) {
			t.Errorf("update preview lacks %q:\n%s", want, card)
		}
	}

	if !strings.Contains(card, labelID) || !strings.Contains(card, s.admin) {
		t.Errorf("raw IDs should stay visible alongside names:\n%s", card)
	}
	column2Name := columns[1].(map[string]any)["name"].(string)
	if !strings.Contains(card, column2Name) {
		t.Errorf("column name %q not resolved:\n%s", column2Name, card)
	}
	var issueID string
	if err := s.db.QueryRow(context.Background(), `SELECT id FROM issues WHERE title='Original'`).Scan(&issueID); err != nil {
		t.Fatal(err)
	}
	byID, err := chatBuildPreview(context.Background(), s.exec, s.principal("member"), chatScopesFor("member"), update,
		json.RawMessage(`{"issue":"`+issueID+`","changes":[{"field":"title","expected":"Original","value":"By ID"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if ch := byID.Changes[0]; len(byID.Changes) != 2 || ch.Label != "Title" || ch.Before == nil || *ch.Before != "Original" {
		t.Errorf("preview by issue ID lost the current value: %+v", byID.Changes)
	}
	foundTitle := false
	for _, ch := range preview.Changes {
		if ch.Label == "Title" {
			foundTitle = true
			if ch.Before == nil || *ch.Before != "Original" || ch.After == nil || *ch.After != "New title" {
				t.Errorf("title change lacks before/after: %+v", ch)
			}
		}
	}
	if !foundTitle {
		t.Errorf("title change row missing:\n%s", card)
	}

	saveDoc, _ := tools.Find("save_doc")
	docArgs, _ := json.Marshal(map[string]any{
		"action": "save", "docId": docID, "title": "New Design", "text": "New body", "expectedVersion": 1,
	})
	preview, err = chatBuildPreview(context.Background(), s.exec, s.principal("member"), chatScopesFor("member"), saveDoc, docArgs)
	if err != nil {
		t.Fatal(err)
	}
	card = cardText(preview)
	for _, want := range []string{"Design", "Old body", "New Design", "New body"} {
		if !strings.Contains(card, want) {
			t.Errorf("doc preview lacks %q:\n%s", want, card)
		}
	}
	docTitleBefore, docTextBefore := false, false
	for _, ch := range preview.Changes {
		if ch.Label == "Title" && ch.Before != nil && *ch.Before == "Design" && ch.After != nil && *ch.After == "New Design" {
			docTitleBefore = true
		}
		if ch.Label == "Text" && ch.Before != nil && *ch.Before == "Old body" && ch.After != nil && *ch.After == "New body" {
			docTextBefore = true
		}
	}
	if !docTitleBefore || !docTextBefore {
		t.Errorf("doc preview lacks before/after rows: %+v", preview.Changes)
	}
	create, _ := tools.Find("create_issue")
	createArgs, _ := json.Marshal(map[string]any{"project": "APP", "title": "T", "columnId": column1})
	preview, err = chatBuildPreview(context.Background(), s.exec, s.principal("member"), chatScopesFor("member"), create, createArgs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cardText(preview), "Project APP") {
		t.Errorf("project name not resolved:\n%s", cardText(preview))
	}
}

func TestContinueAfterProviderError(t *testing.T) {
	s := newChatSite(t, "anthropic")
	s.fake.Push(llmtest.Turn{Status: 500})
	w := s.send("member", map[string]any{"text": "Hello"})
	requireStatus(t, w, 200)
	events := parseSSE(t, w.Body.String())
	if len(events) < 2 || events[0].Name != "conversation" || events[len(events)-1].Name != "error" {
		t.Fatalf("unexpected events: %v", eventNames(events))
	}
	errEvent := events[len(events)-1]
	if errEvent.Data["code"] != llm.CodeUnavailable || errEvent.Data["retryable"] != true {
		t.Fatalf("unexpected error event: %+v", errEvent.Data)
	}
	convID := events[0].Data["id"].(string)
	if len(s.conversation("member", convID).Messages) != 1 {
		t.Fatal("provider error stored a partial answer")
	}
	if len(s.usages) != 1 {
		t.Fatalf("usage not recorded on provider error: %d", len(s.usages))
	}
	if s.reserves != 1 {
		t.Fatalf("reserve called %d times", s.reserves)
	}
	s.pushText("Recovered")
	contW := s.continueConv("member", convID)
	requireStatus(t, contW, 200)
	contEvents := parseSSE(t, contW.Body.String())
	if done := eventBy(contEvents, "done"); done == nil || done.Data["stop"] != "end" {
		t.Fatalf("unexpected continue events: %v", eventNames(contEvents))
	}
	conv := s.conversation("member", convID)
	if len(conv.Messages) != 2 || conv.Messages[1].Text != "Recovered" {
		t.Fatalf("unexpected conversation after continue: %+v", conv.Messages)
	}
	if s.reserves != 1 {
		t.Fatal("continue reserved another message")
	}
	if len(s.usages) != 2 {
		t.Fatalf("usage count %d, want 2", len(s.usages))
	}
	requireStatus(t, s.continueConv("member", convID), 409)
}

func TestClientDisconnectStoresPartialAnswer(t *testing.T) {
	s := newChatSite(t, "anthropic")
	s.fake.Push(llmtest.Turn{
		Text: []string{"Hello ", "world"}, Delay: 200 * time.Millisecond,
		Usage: llm.Usage{Input: 3, Output: 2},
	})
	srv := httptest.NewServer(s.mux)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/v1/assistant/messages",
		strings.NewReader(`{"text":"Tell me"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "still_session", Value: "member"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected stream headers: %v", resp.Header)
	}
	reader := bufio.NewReader(resp.Body)
	var convID string
	var sawText bool
	for !sawText {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended before text: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
			var m map[string]any
			if json.Unmarshal([]byte(data), &m) == nil {
				if id, ok := m["id"].(string); ok && strings.Contains(data, "\"title\"") {
					convID = id
				}
				if delta, ok := m["delta"].(string); ok && strings.Contains(delta, "Hello") {
					sawText = true
				}
			}
		}
	}
	cancel()
	_ = resp.Body.Close()
	if !s.waitFor(func() bool {
		return s.count(`SELECT count(*) FROM ai_messages WHERE conversation_id=$1 AND content->>'role'='assistant'`, convID) == 1
	}, 3*time.Second) {
		t.Fatal("partial answer was not stored after disconnect")
	}
	var text string
	if err := s.db.QueryRow(s.t.Context(), `SELECT content->>'text' FROM ai_messages WHERE conversation_id=$1 AND content->>'role'='assistant'`, convID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "Hello") || strings.Contains(text, "world") {
		t.Fatalf("unexpected stored partial text %q", text)
	}
	if len(s.usages) == 0 {
		t.Fatal("partial usage was not recorded")
	}
}

func TestBusyAndLimiter(t *testing.T) {
	s := newChatSite(t, "anthropic")
	s.seedProject("APP")
	s.pushText("one")
	w := s.send("member", map[string]any{"text": "First"})
	requireStatus(t, w, 200)
	convID := parseSSE(t, w.Body.String())[0].Data["id"].(string)
	baseRequests := len(s.fake.Requests())
	s.fake.Push(llmtest.Turn{Text: []string{"slow"}, Delay: 150 * time.Millisecond})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- s.send("member", map[string]any{"conversationId": convID, "text": "Second"})
	}()
	if !s.waitFor(func() bool { return len(s.fake.Requests()) > baseRequests }, 3*time.Second) {
		t.Fatal("slow send never reached the provider")
	}
	requireStatus(t, s.send("member", map[string]any{"conversationId": convID, "text": "Busy"}), 409)
	first := <-done
	requireStatus(t, first, 200)

	// Per-user limiter: two active runs per user, then 429 busy.
	if !s.server.limiter.acquire(s.member) || !s.server.limiter.acquire(s.member) {
		t.Fatal("could not acquire limiter slots")
	}
	requireStatus(t, s.send("member", map[string]any{"text": "Over limit"}), 429)
	s.server.limiter.release(s.member)
	s.server.limiter.release(s.member)
}

func TestLimiterBounds(t *testing.T) {
	l := &chatLimiter{perUser: map[string]int{}, maxTotal: 3, maxUser: 2}
	if !l.acquire("a") || !l.acquire("a") {
		t.Fatal("two per-user slots should work")
	}
	if l.acquire("a") {
		t.Fatal("third per-user slot must fail")
	}
	if !l.acquire("b") {
		t.Fatal("another user should fit")
	}
	if l.acquire("c") {
		t.Fatal("server-wide limit must fail")
	}
	l.release("a")
	if !l.acquire("c") {
		t.Fatal("released slot should be reusable")
	}
}

func TestLoadToolsAndAdministration(t *testing.T) {
	s := newChatSite(t, "anthropic")
	s.seedProject("APP")
	s.pushToolTurn(llm.ToolCall{ID: "call-load", Name: "load_tools", Arguments: json.RawMessage(`{"area":"docs"}`)})
	s.pushText("Loaded.")
	w := s.send("member", map[string]any{"text": "Load docs"})
	requireStatus(t, w, 200)
	events := parseSSE(t, w.Body.String())
	steps := eventsBy(events, "step")
	if len(steps) != 2 || steps[0].Data["tool"] != "load_tools" || steps[1].Data["status"] != "done" {
		t.Fatalf("unexpected load_tools steps: %+v", steps)
	}
	reqs := s.fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("expected two provider calls, got %d", len(reqs))
	}
	firstTools := toolNamesFromRequest(reqs[0].Body)
	secondTools := toolNamesFromRequest(reqs[1].Body)
	if hasString(firstTools, "save_doc") {
		t.Fatal("docs area was loaded before load_tools")
	}
	if !hasString(secondTools, "save_doc") {
		t.Fatalf("docs area not loaded after load_tools: %v", secondTools)
	}
	if !strings.Contains(string(reqs[1].RawBody), "Find, read, write and delete pages.") {
		t.Fatalf("load_tools result missing When text: %s", reqs[1].RawBody)
	}
	// Loaded areas survive into the next message of the same conversation.
	convID := events[0].Data["id"].(string)
	s.pushText("Again.")
	w = s.send("member", map[string]any{"conversationId": convID, "text": "Again"})
	requireStatus(t, w, 200)
	third := s.fake.Requests()[2]
	if !hasString(toolNamesFromRequest(third.Body), "save_doc") {
		t.Fatalf("loaded area was not reconstructed: %v", toolNamesFromRequest(third.Body))
	}

	// Administration is never offered to a member.
	s2 := newChatSite(t, "anthropic")
	s2.pushToolTurn(llm.ToolCall{ID: "call-admin-area", Name: "load_tools", Arguments: json.RawMessage(`{"area":"administration"}`)})
	s2.pushText("No.")
	w = s2.send("member", map[string]any{"text": "Load admin"})
	requireStatus(t, w, 200)
	reqs2 := s2.fake.Requests()
	if hasString(toolNamesFromRequest(reqs2[0].Body), "get_admin") {
		t.Fatal("admin tool offered to member")
	}
	if strings.Contains(string(reqs2[0].RawBody), `"administration"`) && strings.Contains(string(reqs2[0].RawBody), `"enum":["context"`) {
		t.Fatalf("load_tools schema offered administration to member: %s", reqs2[0].RawBody)
	}
	if !strings.Contains(string(reqs2[1].RawBody), "Choose one valid area to load.") {
		t.Fatalf("loading administration was not refused: %s", reqs2[1].RawBody)
	}
	if hasString(toolNamesFromRequest(reqs2[1].Body), "get_admin") {
		t.Fatal("admin tools became available to member")
	}

	// An administrator can load and use the administration area.
	s3 := newChatSite(t, "openai")
	s3.pushToolTurn(llm.ToolCall{ID: "call-admin-area", Name: "load_tools", Arguments: json.RawMessage(`{"area":"administration"}`)})
	s3.pushText("Admin loaded.")
	w = s3.send("admin", map[string]any{"text": "Load admin"})
	requireStatus(t, w, 200)
	reqs3 := s3.fake.Requests()
	if !hasString(toolNamesFromRequest(reqs3[1].Body), "get_admin") {
		t.Fatalf("admin did not get admin tools: %v", toolNamesFromRequest(reqs3[1].Body))
	}
}

func TestModelUnavailableLimitsAndValidation(t *testing.T) {
	s := newChatSite(t, "anthropic")
	s.seedProject("APP")
	s.pushText("ok")
	w := s.send("member", map[string]any{"text": "Hello", "context": map[string]any{"kind": "project", "id": "APP"}})
	requireStatus(t, w, 200)
	convID := parseSSE(t, w.Body.String())[0].Data["id"].(string)

	s.cfg.Models = []string{"other-model"}
	requireStatus(t, s.send("member", map[string]any{"conversationId": convID, "text": "Again"}), 409)
	requireStatus(t, s.continueConv("member", convID), 409)
	requireStatus(t, s.send("member", map[string]any{"text": "New"}), 409)
	s.cfg.Models = []string{"test-model"}

	disabled := api.Disabled
	s.status.Reason = &disabled
	requireStatus(t, s.send("member", map[string]any{"text": "Hello"}), 409)
	notConfigured := api.NotConfigured
	s.status.Reason = &notConfigured
	requireStatus(t, s.send("member", map[string]any{"text": "Hello"}), 409)
	daily := api.DailyLimit
	s.status.Reason = &daily
	requireStatus(t, s.send("member", map[string]any{"text": "Hello"}), 429)
	monthly := api.MonthlyLimit
	s.status.Reason = &monthly
	requireStatus(t, s.send("member", map[string]any{"text": "Hello"}), 429)
	s.status.Reason = nil
	s.reserveErr = errLimitDaily
	requireStatus(t, s.send("member", map[string]any{"text": "Hello"}), 429)
	s.reserveErr = nil

	requireStatus(t, s.send("member", map[string]any{"text": "   "}), 400)
	requireStatus(t, s.send("member", map[string]any{"text": strings.Repeat("x", 8001)}), 400)
	requireStatus(t, s.send("member", map[string]any{"text": "x", "context": map[string]any{"kind": "issue", "id": "bad id"}}), 400)
	requireStatus(t, s.send("member", map[string]any{"text": "x", "conversationId": "nope"}), 400)
	requireStatus(t, s.continueConv("member", "nope"), 404)
	requireStatus(t, s.decide("member", "nope", "approve"), 404)
	requireStatus(t, s.decide("member", "11111111-1111-4111-8111-111111111111", "approve"), 404)
}

func TestDuplicateCallIDsAreNormalized(t *testing.T) {
	s := newChatSite(t, "anthropic")
	column := s.seedProject("APP")
	args := fmt.Sprintf(`{"project":"APP","title":"One","columnId":"%s"}`, column)
	args2 := fmt.Sprintf(`{"project":"APP","title":"Two","columnId":"%s"}`, column)
	s.pushToolTurn(
		llm.ToolCall{ID: "dup", Name: "create_issue", Arguments: json.RawMessage(args)},
		llm.ToolCall{ID: "dup", Name: "create_issue", Arguments: json.RawMessage(args2)},
	)
	w := s.send("member", map[string]any{
		"text": "Create two", "context": map[string]any{"kind": "project", "id": "APP"},
	})
	requireStatus(t, w, 200)
	events := parseSSE(t, w.Body.String())
	if len(eventsBy(events, "action")) != 2 {
		t.Fatalf("expected two actions: %v", eventNames(events))
	}
	if s.count(`SELECT count(DISTINCT call_id) FROM ai_actions`) != 2 {
		t.Fatal("duplicate call IDs were not normalized in actions")
	}
	var raw string
	if err := s.db.QueryRow(s.t.Context(), `SELECT content::text FROM ai_messages WHERE content->>'role'='assistant' ORDER BY seq LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Count(raw, `"dup"`) != 1 || !strings.Contains(raw, `"call_2"`) {
		t.Fatalf("stored call IDs are not unique: %s", raw)
	}
}

func TestUsesRealSettingsLimitsAndUsageHelpers(t *testing.T) {
	s := newChatSite(t, "anthropic")
	// Restore the real SETTINGS helpers and enable the workspace.
	s.server.statusFn = s.server.d.status
	s.server.reserveFn = s.server.d.reserve
	s.server.recordUsageFn = s.server.d.recordUsage
	s.server.loadSettingsFn = loadSettings
	fp := settingsFingerprint(s.cfg.Provider, s.cfg.BaseURL, "test-model")
	s.execSQL(`INSERT INTO ai_settings(workspace_id,enabled,model,checked_fingerprint,checked_at)
		VALUES ($1,true,'test-model',$2,now())`, s.workspace, fp)
	s.pushText("Hello real.")
	w := s.send("member", map[string]any{"text": "Hi"})
	requireStatus(t, w, 200)
	events := parseSSE(t, w.Body.String())
	if done := eventBy(events, "done"); done == nil || done.Data["stop"] != "end" {
		t.Fatalf("unexpected events: %v", eventNames(events))
	}
	if s.count(`SELECT count(*) FROM ai_usage WHERE messages=1`) != 1 {
		t.Fatal("reserve did not insert one message row")
	}
	if s.count(`SELECT count(*) FROM ai_usage WHERE provider='anthropic' AND model='test-model' AND input_tokens=10 AND output_tokens=5`) != 1 {
		t.Fatal("usage was not recorded with provider, model and tokens")
	}
	statusW := s.request("member", "GET", "/assistant", nil, "")
	requireStatus(t, statusW, 200)
	st := decodeJSON[api.AssistantStatus](t, statusW)
	if !st.Enabled || !st.Configured || st.Reason != nil || st.MessagesLeftToday != 99 {
		t.Fatalf("unexpected real status: %+v", st)
	}
	// The real reserve refuses a second message when the daily limit is one.
	s.execSQL(`UPDATE ai_settings SET daily_messages_per_user=1 WHERE workspace_id=$1`, s.workspace)
	requireStatus(t, s.send("member", map[string]any{"text": "Again"}), 429)
}
