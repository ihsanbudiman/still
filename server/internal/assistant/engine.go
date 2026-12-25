package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/llm"
	"still/internal/tools"
)

const (
	chatMaxModelCalls  = 12
	chatMaxTokens      = 4096
	chatRunTimeout     = 5 * time.Minute
	chatMaxActionsTurn = 10
)

func chatScopesFor(role string) []tools.Scope {
	switch role {
	case "admin":
		return []tools.Scope{tools.ScopeRead, tools.ScopeWrite, tools.ScopeAdmin}
	case "member":
		return []tools.Scope{tools.ScopeRead, tools.ScopeWrite}
	default:
		return []tools.Scope{tools.ScopeRead}
	}
}

func chatContextAreas(ref *api.ContextRef) []tools.Area {
	if ref == nil {
		return nil
	}
	switch ref.Kind {
	case api.ContextRefKindIssue:
		return []tools.Area{tools.Issues, tools.Collaboration}
	case api.ContextRefKindProject:
		return []tools.Area{tools.Issues, tools.Boards, tools.Sprints}
	case api.ContextRefKindDoc:
		return []tools.Area{tools.Docs}
	}
	return nil
}

func chatAllowedAreas(role string) []tools.Area {
	var out []tools.Area
	for _, entry := range tools.Areas {
		if entry.Area == tools.Administration && role != "admin" {
			continue
		}
		out = append(out, entry.Area)
	}
	return out
}

func chatLoadToolsTool(role string) llm.Tool {
	areas := chatAllowedAreas(role)
	enum := make([]string, len(areas))
	for i, area := range areas {
		enum[i] = string(area)
	}
	schema, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"area": map[string]any{"type": "string", "enum": enum, "description": "The area to load."},
		},
		"required":             []string{"area"},
		"additionalProperties": false,
	})
	var description strings.Builder
	description.WriteString("Load the tools of one area for the rest of this conversation. Areas and when to use them: ")
	first := true
	for _, entry := range tools.Areas {
		if entry.Area == tools.Administration && role != "admin" {
			continue
		}
		if !first {
			description.WriteString("; ")
		}
		first = false
		fmt.Fprintf(&description, "%s (%s) — %s", entry.Area, entry.Title, entry.When)
	}
	return llm.Tool{Name: "load_tools", Description: description.String(), Schema: schema}
}

func chatLoadToolsResult(role string, loaded map[tools.Area]bool, chosen tools.Area) string {
	list := make([]map[string]any, 0, len(tools.Areas))
	for _, entry := range tools.Areas {
		if entry.Area == tools.Administration && role != "admin" {
			continue
		}
		list = append(list, map[string]any{
			"area": string(entry.Area), "title": entry.Title, "when": entry.When, "loaded": loaded[entry.Area],
		})
	}
	data, _ := json.Marshal(map[string]any{"loaded": string(chosen), "areas": list})
	return string(data)
}

func chatActiveTools(role string, scopes []tools.Scope, loaded map[tools.Area]bool) []tools.Tool {
	var out []tools.Tool
	for _, tool := range tools.Visible(role, scopes...) {
		if tool.Core || loaded[tool.Area] {
			out = append(out, tool)
		}
	}
	return out
}

func chatRequestTools(active []tools.Tool, role string) []llm.Tool {
	out := make([]llm.Tool, 0, len(active)+1)
	for _, tool := range active {
		schema, err := json.Marshal(tool.Input)
		if err != nil {
			schema = []byte(`{"type":"object","properties":{}}`)
		}
		out = append(out, llm.Tool{Name: tool.Name, Description: tool.Description, Schema: schema})
	}
	out = append(out, chatLoadToolsTool(role))
	return out
}

func chatFindActiveTool(role string, scopes []tools.Scope, loaded map[tools.Area]bool, name string) (tools.Tool, string) {
	tool, ok := tools.Find(name)
	if !ok {
		return tools.Tool{}, "There is no tool with this name."
	}
	if !slices.ContainsFunc(tools.Visible(role, scopes...), func(t tools.Tool) bool { return t.Name == name }) {
		return tools.Tool{}, "This tool is not available to your role."
	}
	if !tool.Core && !loaded[tool.Area] {
		return tools.Tool{}, "This tool's area is not loaded. Call load_tools first."
	}
	return tool, ""
}

func chatNormalizeCallIDs(calls []llm.ToolCall) []llm.ToolCall {
	used := map[string]bool{}
	out := make([]llm.ToolCall, len(calls))
	for i, call := range calls {
		base := strings.TrimSpace(call.ID)
		valid := base != "" && len([]rune(base)) <= 200 && !strings.ContainsFunc(base, func(r rune) bool { return r < 0x20 || r == 0x7f })
		if !valid || used[base] {
			base = fmt.Sprintf("call_%d", i+1)
			for n := 2; used[base]; n++ {
				base = fmt.Sprintf("call_%d_%d", i+1, n)
			}
		}
		used[base] = true
		call.ID = base
		if len(bytes.TrimSpace(call.Arguments)) == 0 || bytes.Contains(call.Arguments, []byte(`\u0000`)) {
			// NUL cannot be stored; without arguments the model is told to retry.
			call.Arguments = json.RawMessage(`{}`)
		}
		out[i] = call
	}
	return out
}

func chatNormalizeStop(stop string) string {
	switch stop {
	case "end", "length", "refused":
		return stop
	case "actions", "step_limit":
		return stop
	default:
		return "end"
	}
}

func chatProviderError(err error) (string, string, bool) {
	if e, ok := llm.AsError(err); ok {
		return e.Code, e.Message, e.Retryable
	}
	return llm.CodeUnavailable, "The AI provider is unavailable. Try again shortly.", true
}

func chatSaveContext(streamCtx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(streamCtx), 15*time.Second)
}

func chatResolveContextLine(ctx context.Context, exec *tools.Executor, principal auth.Principal, scopes []tools.Scope, ref *api.ContextRef) string {
	if ref == nil || exec == nil {
		return ""
	}
	switch ref.Kind {
	case api.ContextRefKindProject:
		if chatProjectKey(ref.Id) {
			out, err := chatReadTool(ctx, exec, principal, scopes, "get_project", map[string]any{"project": ref.Id, "summaryOnly": true})
			if err != nil {
				return ""
			}
			m, _ := out.(map[string]any)
			if project, ok := m["project"].(map[string]any); ok {
				m = project
			}
			name, _ := m["name"].(string)
			key, _ := m["key"].(string)
			if key == "" {
				key = ref.Id
			}
			if name != "" {
				return fmt.Sprintf("Current context: project %s — %s.", key, chatSanitize(name))
			}
		} else if chatUUID(ref.Id) {
			out, err := chatReadTool(ctx, exec, principal, scopes, "get_context", map[string]any{})
			if err != nil {
				return ""
			}
			root, _ := out.(map[string]any)
			list, _ := root["projects"].([]any)
			for _, item := range list {
				project, _ := item.(map[string]any)
				if id, _ := project["id"].(string); id == ref.Id {
					key, _ := project["key"].(string)
					name, _ := project["name"].(string)
					if key != "" && name != "" {
						return fmt.Sprintf("Current context: project %s — %s.", key, chatSanitize(name))
					}
				}
			}
		}
	case api.ContextRefKindIssue:
		if chatIssueKey(ref.Id) || chatUUID(ref.Id) {
			res := chatNewResolver(ctx, exec, principal, scopes)
			res.loadIssue(ref.Id)
			if label := res.issues[ref.Id]; label != "" {
				return "Current context: issue " + chatSanitize(label) + "."
			}
		}
	case api.ContextRefKindDoc:
		if chatUUID(ref.Id) {
			out, err := chatReadTool(ctx, exec, principal, scopes, "get_doc", map[string]any{"docId": ref.Id, "view": "summary"})
			if err != nil {
				return ""
			}
			m, _ := out.(map[string]any)
			page, _ := m["page"].(map[string]any)
			if page == nil {
				page = m
			}
			title, _ := page["title"].(string)
			projectKey, _ := page["projectKey"].(string)
			if title != "" {
				line := fmt.Sprintf("Current context: page %q (id %s)", chatSanitize(title), ref.Id)
				if projectKey != "" {
					line += " in project " + projectKey
				}
				return line + "."
			}
		}
	}
	return ""
}

func (s *chatServer) promptInfo(ctx context.Context, actor access.Actor, principal auth.Principal, scopes []tools.Scope, ref *api.ContextRef) chatPromptInfo {
	info := chatPromptInfo{Role: actor.Role}
	var timezone string
	err := s.d.Pool.QueryRow(ctx, `SELECT u.name,w.name,w.timezone
		FROM users u JOIN memberships m ON m.user_id=u.id JOIN workspaces w ON w.id=m.workspace_id
		WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active`, actor.WorkspaceID, actor.UserID).
		Scan(&info.UserName, &info.WorkspaceName, &timezone)
	if err != nil {
		timezone = "UTC"
	}
	info.Timezone, info.Today = chatToday(time.Now(), timezone)
	info.ContextLine = chatResolveContextLine(ctx, s.d.Exec, principal, scopes, ref)
	return info
}

func (s *chatServer) recordUsage(streamCtx context.Context, actor access.Actor, provider, model string, usage llm.Usage) {
	if s.recordUsageFn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(streamCtx), 5*time.Second)
	defer cancel()
	_ = s.recordUsageFn(ctx, actor, provider, model, usage)
}

func (s *chatServer) storePartial(streamCtx context.Context, actor access.Actor, conv chatConversation, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	saveCtx, cancel := chatSaveContext(streamCtx)
	defer cancel()
	_, _, _ = chatStoreAssistantTurn(saveCtx, s.d.Pool, actor.WorkspaceID, conv.ID,
		llm.Message{Role: llm.RoleAssistant, Text: text}, nil, nil)
}

type chatEngine struct {
	server     *chatServer
	provider   llm.Provider
	stream     *chatStream
	streamCtx  context.Context
	runCtx     context.Context
	cancel     context.CancelFunc
	actor      access.Actor
	principal  auth.Principal
	scopes     []tools.Scope
	conv       chatConversation
	history    []llm.Message
	loaded     map[tools.Area]bool
	baseSystem string
	fatalError bool
}

func (s *chatServer) runEngine(streamCtx context.Context, out *chatStream, provider llm.Provider, actor access.Actor, principal auth.Principal, conv chatConversation, stored []chatStoredMessage, ref *api.ContextRef) {
	runCtx, cancel := context.WithTimeout(streamCtx, chatRunTimeout)
	defer cancel()
	scopes := chatScopesFor(actor.Role)
	history := make([]llm.Message, 0, len(stored))
	for _, m := range stored {
		history = append(history, m.Content)
	}
	loaded := chatLoadedAreasFromMessages(history)
	for _, area := range chatContextAreas(ref) {
		loaded[area] = true
	}
	info := s.promptInfo(runCtx, actor, principal, scopes, ref)
	engine := &chatEngine{
		server: s, provider: provider, stream: out, streamCtx: streamCtx, runCtx: runCtx, cancel: cancel,
		actor: actor, principal: principal, scopes: scopes, conv: conv,
		history: history, loaded: loaded, baseSystem: chatBuildSystemPrompt(info),
	}
	engine.loop()
}

func (e *chatEngine) loop() {
	modelCalls := 0
	lastAssistantID := ""
	spoke := false
	for modelCalls < chatMaxModelCalls {
		modelCalls++
		active := chatActiveTools(e.actor.Role, e.scopes, e.loaded)
		prepared := chatPrepareMessages(e.history)
		messages, trimmed := chatTrimHistory(prepared, chatHistoryBudget)
		system := e.baseSystem
		if trimmed {
			system += "\n\nNote: earlier messages were left out of this conversation to fit the context budget."
		}
		req := llm.Request{
			Model:     e.conv.Model,
			System:    system,
			Messages:  messages,
			Tools:     chatRequestTools(active, e.actor.Role),
			MaxTokens: chatMaxTokens,
		}
		var written strings.Builder
		writeErr := false
		resp, err := e.provider.Stream(e.runCtx, req, func(delta string) error {
			if delta == "" {
				return nil
			}
			shown := delta
			if spoke && written.Len() == 0 {
				shown = chatTextGap + delta
			}
			if err := e.stream.text(shown); err != nil {
				writeErr = true
				e.cancel()
				return err
			}
			written.WriteString(delta)
			return nil
		})
		e.server.recordUsage(e.streamCtx, e.actor, e.conv.Provider, e.conv.Model, resp.Usage)
		if err != nil {
			if e.streamCtx.Err() != nil || writeErr {
				e.server.storePartial(e.streamCtx, e.actor, e.conv, written.String())
				return
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(e.runCtx.Err(), context.DeadlineExceeded) {
				_ = e.stream.errorEvent("unavailable", "The assistant request took too long. Try again.", true)
				return
			}
			code, message, retryable := chatProviderError(err)
			_ = e.stream.errorEvent(code, message, retryable)
			return
		}
		resp.Message.Role = llm.RoleAssistant
		resp.Message.Calls = chatNormalizeCallIDs(resp.Message.Calls)
		if e.streamCtx.Err() != nil {
			text := written.String()
			if text == "" {
				text = resp.Message.Text
			}
			e.server.storePartial(e.streamCtx, e.actor, e.conv, text)
			return
		}
		if len(resp.Message.Calls) > 0 {
			actions, results, aborted := e.processCalls(resp.Message.Calls)
			if aborted {
				if e.fatalError {
					return
				}
				if e.streamCtx.Err() == nil {
					return
				}
				text := written.String()
				if text == "" {
					text = resp.Message.Text
				}
				e.server.storePartial(e.streamCtx, e.actor, e.conv, text)
				return
			}
			saveCtx, cancel := chatSaveContext(e.streamCtx)
			if len(actions) > 0 {
				assistantID, storedActions, storeErr := chatStoreAssistantTurn(saveCtx, e.server.d.Pool, e.actor.WorkspaceID, e.conv.ID,
					resp.Message, results, actions)
				cancel()
				if storeErr != nil {
					_ = e.stream.errorEvent("internal_error", "Request failed.", false)
					return
				}
				for _, stored := range storedActions {
					if err := e.stream.action(chatActionFromStored(stored)); err != nil {
						return
					}
				}
				_ = e.stream.done(assistantID, "actions")
				return
			}
			assistantID, _, storeErr := chatStoreAssistantTurn(saveCtx, e.server.d.Pool, e.actor.WorkspaceID, e.conv.ID,
				resp.Message, results, nil)
			cancel()
			if storeErr != nil {
				_ = e.stream.errorEvent("internal_error", "Request failed.", false)
				return
			}
			lastAssistantID = assistantID
			spoke = spoke || written.Len() > 0
			e.history = append(e.history, resp.Message, llm.Message{Role: llm.RoleTool, Results: results})
			stop := chatNormalizeStop(resp.Stop)
			if stop == "length" || stop == "refused" {
				_ = e.stream.done(assistantID, stop)
				return
			}
			if modelCalls >= chatMaxModelCalls {
				_ = e.stream.done(assistantID, "step_limit")
				return
			}
			continue
		}
		saveCtx, cancel := chatSaveContext(e.streamCtx)
		assistantID, _, storeErr := chatStoreAssistantTurn(saveCtx, e.server.d.Pool, e.actor.WorkspaceID, e.conv.ID,
			resp.Message, nil, nil)
		cancel()
		if storeErr != nil {
			_ = e.stream.errorEvent("internal_error", "Request failed.", false)
			return
		}
		lastAssistantID = assistantID
		_ = e.stream.done(assistantID, chatNormalizeStop(resp.Stop))
		return
	}
	_ = e.stream.done(lastAssistantID, "step_limit")
}

func (e *chatEngine) processCalls(calls []llm.ToolCall) ([]chatNewAction, []llm.ToolResult, bool) {
	var actions []chatNewAction
	var results []llm.ToolResult
	highCount := 0
	actionCount := 0
	for _, call := range calls {
		if e.runCtx.Err() != nil {
			if e.streamCtx.Err() != nil {
				return nil, nil, true
			}
			if errors.Is(e.runCtx.Err(), context.DeadlineExceeded) {
				e.fatalError = true
				_ = e.stream.errorEvent("unavailable", "The assistant request took too long. Try again.", true)
			}
			return nil, nil, true
		}
		if call.Name == "load_tools" {
			title := "Load tools"
			if err := e.stream.step(call.ID, call.Name, title, "running"); err != nil {
				return nil, nil, true
			}
			args, decodeErr := tools.DecodeArguments(call.Arguments)
			areaName, _ := args["area"].(string)
			allowed := false
			for _, area := range chatAllowedAreas(e.actor.Role) {
				if string(area) == areaName {
					allowed = true
					break
				}
			}
			if decodeErr != nil || len(args) != 1 || !allowed {
				_ = e.stream.step(call.ID, call.Name, title, "failed")
				results = append(results, llm.ToolResult{CallID: call.ID, Content: "Choose one valid area to load.", IsError: true})
				continue
			}
			chosen := tools.Area(areaName)
			e.loaded[chosen] = true
			_ = e.stream.step(call.ID, call.Name, title, "done")
			results = append(results, llm.ToolResult{CallID: call.ID, Content: chatLoadToolsResult(e.actor.Role, e.loaded, chosen)})
			continue
		}
		tool, reason := chatFindActiveTool(e.actor.Role, e.scopes, e.loaded, call.Name)
		if reason != "" {
			results = append(results, llm.ToolResult{CallID: call.ID, Content: reason, IsError: true})
			continue
		}
		if tool.Risk == tools.RiskRead {
			if err := e.stream.step(call.ID, tool.Name, tool.Title, "running"); err != nil {
				return nil, nil, true
			}
			if e.server.d.Exec == nil {
				_ = e.stream.step(call.ID, tool.Name, tool.Title, "failed")
				results = append(results, llm.ToolResult{CallID: call.ID, Content: "Tools are unavailable.", IsError: true})
				continue
			}
			result := e.server.d.Exec.Run(e.runCtx, tools.Call{
				Tool: tool.Name, Arguments: call.Arguments, Principal: e.principal,
				Scopes: e.scopes, Origin: change.Assistant,
			})
			if e.runCtx.Err() != nil {
				if e.streamCtx.Err() != nil {
					return nil, nil, true
				}
				if errors.Is(e.runCtx.Err(), context.DeadlineExceeded) {
					e.fatalError = true
					_ = e.stream.errorEvent("unavailable", "The assistant request took too long. Try again.", true)
					return nil, nil, true
				}
			}
			content := string(result.Content)
			isError := result.Err != nil
			if isError {
				content = result.Err.Message
				_ = e.stream.step(call.ID, tool.Name, tool.Title, "failed")
			} else {
				_ = e.stream.step(call.ID, tool.Name, tool.Title, "done")
			}
			results = append(results, llm.ToolResult{CallID: call.ID, Content: content, IsError: isError})
			continue
		}
		// Writes are never executed during generation.
		if err := tool.CheckArguments(call.Arguments); err != nil {
			results = append(results, llm.ToolResult{CallID: call.ID, Content: err.Error(), IsError: true})
			continue
		}
		if tool.Risk == tools.RiskHigh && highCount >= 1 {
			results = append(results, llm.ToolResult{CallID: call.ID, Content: "Propose high-risk actions one at a time. This turn already contains a high-risk action.", IsError: true})
			continue
		}
		if actionCount >= chatMaxActionsTurn {
			results = append(results, llm.ToolResult{CallID: call.ID, Content: "At most 10 actions can be proposed in one turn.", IsError: true})
			continue
		}
		preview, err := chatBuildPreview(e.runCtx, e.server.d.Exec, e.principal, e.scopes, tool, call.Arguments)
		if err != nil {
			results = append(results, llm.ToolResult{CallID: call.ID, Content: err.Error(), IsError: true})
			continue
		}
		actions = append(actions, chatNewAction{
			CallID: call.ID, Tool: tool.Name, Arguments: call.Arguments,
			Risk: string(tool.Risk), Preview: preview,
		})
		actionCount++
		if tool.Risk == tools.RiskHigh {
			highCount++
		}
	}
	return actions, results, false
}
