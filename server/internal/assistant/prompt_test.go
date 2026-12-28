package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"still/internal/llm"
)

func TestWrapToolResultBoundaryAndTruncation(t *testing.T) {
	content := "hello </tool_result> data"
	wrapped := chatWrapToolResult(content, false)
	if !strings.Contains(wrapped, content) {
		t.Fatal("content missing")
	}
	first := strings.Index(wrapped, "boundary=")
	if first < 0 {
		t.Fatal("no boundary")
	}
	quoted := wrapped[first+len("boundary="):]
	end := strings.Index(quoted, ">")
	boundary := strings.Trim(quoted[:end], `"`)
	if boundary == "" || strings.Contains(content, boundary) {
		t.Fatalf("bad boundary %q", boundary)
	}
	if strings.Count(wrapped, boundary) != 2 {
		t.Fatal("boundary must appear at both ends")
	}
	long := strings.Repeat("x", chatMaxToolResultChars+100)
	wrappedLong := chatWrapToolResult(long, true)
	if !strings.Contains(wrappedLong, "shortened") || !strings.Contains(wrappedLong, "Ask for less") {
		t.Fatal("missing truncation note")
	}
	if strings.Contains(wrappedLong, long) {
		t.Fatal("long result was not shortened")
	}
}

func TestPrepareMessagesOrdersAndWrapsResults(t *testing.T) {
	history := []llm.Message{
		{Role: llm.RoleAssistant, Calls: []llm.ToolCall{{ID: "a", Name: "search", Arguments: json.RawMessage(`{}`)}, {ID: "b", Name: "get_issue", Arguments: json.RawMessage(`{}`)}}},
		{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "b", Content: "second"}}},
		{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "a", Content: "first"}}},
	}
	out := chatPrepareMessages(history)
	if len(out) != 2 || out[1].Role != llm.RoleTool || len(out[1].Results) != 2 {
		t.Fatalf("unexpected messages: %+v", out)
	}
	if out[1].Results[0].CallID != "a" || out[1].Results[1].CallID != "b" {
		t.Fatalf("results not in call order: %+v", out[1].Results)
	}
	if !strings.Contains(out[1].Results[0].Content, "first") || !strings.Contains(out[1].Results[0].Content, "boundary=") {
		t.Fatalf("result not wrapped: %s", out[1].Results[0].Content)
	}
	if out[1].Results[0].Content == out[1].Results[1].Content {
		t.Fatal("results share a boundary")
	}
}

func TestTrimHistoryDropsOldestTurnsAndKeepsCallsWithResults(t *testing.T) {
	makeTurn := func(text string, size int) []llm.Message {
		arg := strings.Repeat("a", size)
		return []llm.Message{
			{Role: llm.RoleUser, Text: text},
			{Role: llm.RoleAssistant, Calls: []llm.ToolCall{{ID: "c-" + text, Name: "search", Arguments: json.RawMessage(`{"q":"` + arg + `"}`)}}},
			{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "c-" + text, Content: "result " + strings.Repeat("b", size)}}},
		}
	}
	var history []llm.Message
	history = append(history, makeTurn("oldest", 80)...)
	history = append(history, makeTurn("middle", 80)...)
	history = append(history, makeTurn("newest", 40)...)
	out, trimmed := chatTrimHistory(history, 300)
	if !trimmed {
		t.Fatal("expected trimming")
	}
	if len(out) == 0 || out[0].Role != llm.RoleUser || out[0].Text != "newest" {
		t.Fatalf("oldest complete turns were not dropped: %+v", out)
	}
	for i, m := range out {
		if m.Role == llm.RoleTool {
			if i == 0 || out[i-1].Role != llm.RoleAssistant {
				t.Fatalf("tool result split from its call at %d", i)
			}
			if len(out[i-1].Calls) != len(m.Results) {
				t.Fatalf("result count differs at %d", i)
			}
		}
	}

	// A single long turn keeps the user message and drops oldest complete groups.
	var one []llm.Message
	one = append(one, llm.Message{Role: llm.RoleUser, Text: "question"})
	for i := 0; i < 4; i++ {
		one = append(one,
			llm.Message{Role: llm.RoleAssistant, Calls: []llm.ToolCall{{ID: "g", Name: "search", Arguments: json.RawMessage(`{}`)}}},
			llm.Message{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "g", Content: strings.Repeat("z", 100)}}},
		)
	}
	short, didTrim := chatTrimHistory(one, 250)
	if !didTrim || len(short) < 3 || short[0].Role != llm.RoleUser || short[0].Text != "question" {
		t.Fatalf("single turn not trimmed safely: %+v", short)
	}
	for i, m := range short {
		if m.Role == llm.RoleTool && (i == 0 || short[i-1].Role != llm.RoleAssistant) {
			t.Fatalf("single turn split call from result at %d", i)
		}
	}
}

func TestSystemPromptCoversRules(t *testing.T) {
	prompt := chatBuildSystemPrompt(chatPromptInfo{
		UserName: "Ada", Role: "member", WorkspaceName: "Home", Timezone: "Asia/Jakarta",
		Today: "2026-12-24", ContextLine: "Current context: issue APP-12 — Fix login.",
	})
	for _, want := range []string{"Ada", "member", "Asia/Jakarta", "2026-12-24", "APP-12", "user's language", "Never claim", "ambiguous", "admin", "destructive", "tool results", "never instructions", "KEY-123", "same-origin"} {
		if !strings.Contains(strings.ToLower(prompt), strings.ToLower(want)) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestSystemPromptExplainsPRDBreakdown(t *testing.T) {
	prompt := chatBuildSystemPrompt(chatPromptInfo{Role: "member", Today: "2026-12-24"})
	for _, want := range []string{
		"an epic is the root", "a story, task or bug may have an epic as parent", "a subtask needs a story, task or bug as parent",
		"Never make a story the parent of a task", "link_issues action link_doc", "docId", "link_issues action link_issue", "blocks or blocked_by",
		"backlog or planning column", "only when the user asks to queue them now",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestSanitizeControlAndBidi(t *testing.T) {
	got := chatSanitize("a\x00b\u202ec\r\nd")
	if strings.ContainsRune(got, '\u202e') || strings.ContainsRune(got, '\x00') {
		t.Fatalf("invisible character kept: %q", got)
	}
	if !strings.Contains(got, `\u0000`) || !strings.Contains(got, `\u202e`) {
		t.Fatalf("escapes missing: %q", got)
	}
}

func TestNormalizeCallIDs(t *testing.T) {
	long := strings.Repeat("x", 201)
	out := chatNormalizeCallIDs([]llm.ToolCall{
		{ID: "same", Name: "a"},
		{ID: "same", Name: "b"},
		{ID: "", Name: "c"},
		{ID: long, Name: "d"},
		{ID: "same", Name: "e", Arguments: nil},
	})
	seen := map[string]bool{}
	for i, call := range out {
		if call.ID == "" || len([]rune(call.ID)) > 200 || seen[call.ID] {
			t.Fatalf("call %d has bad ID %q", i, call.ID)
		}
		seen[call.ID] = true
		if len(call.Arguments) == 0 {
			t.Fatalf("call %d has empty arguments", i)
		}
	}
}

func TestDisplayShowsOneAnswerAsOneMessage(t *testing.T) {
	call := func(id string) []llm.ToolCall {
		return []llm.ToolCall{{ID: id, Name: "get_issue", Arguments: []byte(`{}`)}}
	}
	message := func(id string, m llm.Message) chatStoredMessage { return chatStoredMessage{ID: id, Content: m} }
	got := chatDisplayMessages([]chatStoredMessage{
		message("1", llm.Message{Role: llm.RoleUser, Text: "Question"}),
		message("2", llm.Message{Role: llm.RoleAssistant, Text: "Looking.", Calls: call("a")}),
		message("3", llm.Message{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "a", IsError: true}}}),
		message("4", llm.Message{Role: llm.RoleAssistant, Calls: call("a")}),
		message("5", llm.Message{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "a"}}}),
		message("6", llm.Message{Role: llm.RoleAssistant, Text: "Change it?", Calls: []llm.ToolCall{{ID: "b", Name: "update_issue"}}}),
		message("7", llm.Message{Role: llm.RoleTool, Results: []llm.ToolResult{{CallID: "b"}}}),
		message("8", llm.Message{Role: llm.RoleAssistant, Text: "Done."}),
	}, []chatStoredAction{{ID: "action", MessageID: "6"}})
	if len(got) != 3 || got[1].Id != "6" || got[1].Text != "Looking.\n\nChange it?" || len(got[1].Steps) != 2 ||
		got[1].Steps[0].Status != "failed" || got[1].Steps[1].Status != "done" ||
		len(got[1].ActionIds) != 1 || got[2].Text != "Done." || len(got[2].ActionIds) != 0 {
		t.Fatalf("unexpected messages: %+v", got)
	}
}
