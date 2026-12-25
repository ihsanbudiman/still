package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/llm"
	"still/internal/tools"
)

type chatDB interface {
	Begin(context.Context) (pgx.Tx, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// chatTextGap separates the texts of two model calls in one answer.
const chatTextGap = "\n\n"

type chatConversation struct {
	ID        string
	Title     string
	Provider  string
	Model     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type chatStoredMessage struct {
	ID        string
	Seq       int
	Content   llm.Message
	Context   *api.ContextRef
	CreatedAt time.Time
}

type chatStoredAction struct {
	ID             string
	ConversationID string
	MessageID      string
	CallID         string
	Tool           string
	Arguments      json.RawMessage
	Risk           string
	Preview        json.RawMessage
	Status         string
	Result         json.RawMessage
	CreatedAt      time.Time
	DecidedAt      *time.Time
}

type chatNewAction struct {
	CallID    string
	Tool      string
	Arguments json.RawMessage
	Risk      string
	Preview   chatPreview
}

func chatLoadConversation(ctx context.Context, db chatDB, workspaceID, userID, id string) (chatConversation, error) {
	var c chatConversation
	err := db.QueryRow(ctx, `SELECT id,title,provider,model,created_at,updated_at
		FROM ai_conversations WHERE workspace_id=$1 AND user_id=$2 AND id=$3`, workspaceID, userID, id).
		Scan(&c.ID, &c.Title, &c.Provider, &c.Model, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func chatLoadConversationByID(ctx context.Context, db chatDB, workspaceID, id string) (chatConversation, error) {
	var c chatConversation
	err := db.QueryRow(ctx, `SELECT id,title,provider,model,created_at,updated_at
		FROM ai_conversations WHERE workspace_id=$1 AND id=$2`, workspaceID, id).
		Scan(&c.ID, &c.Title, &c.Provider, &c.Model, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func chatLoadMessages(ctx context.Context, db chatDB, workspaceID, conversationID string) ([]chatStoredMessage, error) {
	rows, err := db.Query(ctx, `SELECT id,seq,content::text,coalesce(context::text,''),created_at
		FROM ai_messages WHERE workspace_id=$1 AND conversation_id=$2 ORDER BY seq`, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chatStoredMessage
	for rows.Next() {
		var m chatStoredMessage
		var contentRaw, contextRaw string
		if err := rows.Scan(&m.ID, &m.Seq, &contentRaw, &contextRaw, &m.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(contentRaw), &m.Content); err != nil {
			return nil, err
		}
		if contextRaw != "" {
			var ref api.ContextRef
			if err := json.Unmarshal([]byte(contextRaw), &ref); err != nil {
				return nil, err
			}
			m.Context = &ref
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func chatLoadActions(ctx context.Context, db chatDB, workspaceID, conversationID string) ([]chatStoredAction, error) {
	rows, err := db.Query(ctx, `SELECT id,conversation_id,message_id,call_id,tool,arguments::text,risk,preview::text,
		status,coalesce(result::text,''),created_at,decided_at
		FROM ai_actions WHERE workspace_id=$1 AND conversation_id=$2 ORDER BY created_at,id`, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chatStoredAction
	for rows.Next() {
		var a chatStoredAction
		var argsRaw, previewRaw, resultRaw string
		if err := rows.Scan(&a.ID, &a.ConversationID, &a.MessageID, &a.CallID, &a.Tool, &argsRaw, &a.Risk, &previewRaw,
			&a.Status, &resultRaw, &a.CreatedAt, &a.DecidedAt); err != nil {
			return nil, err
		}
		a.Arguments = json.RawMessage(argsRaw)
		a.Preview = json.RawMessage(previewRaw)
		if resultRaw != "" && resultRaw != "null" {
			a.Result = json.RawMessage(resultRaw)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func chatNextSeq(ctx context.Context, tx pgx.Tx, conversationID string) (int, error) {
	var seq int
	err := tx.QueryRow(ctx, `SELECT coalesce(max(seq),0)+1 FROM ai_messages WHERE conversation_id=$1`, conversationID).Scan(&seq)
	return seq, err
}

func chatInsertMessageTx(ctx context.Context, tx pgx.Tx, workspaceID, conversationID string, content llm.Message, ref *api.ContextRef) (chatStoredMessage, error) {
	// PostgreSQL cannot store NUL, which a model or a text file may contain.
	content.Text = strings.ReplaceAll(content.Text, "\x00", "")
	content.Results = slices.Clone(content.Results)
	for i := range content.Results {
		content.Results[i].Content = strings.ReplaceAll(content.Results[i].Content, "\x00", "")
	}
	data, err := json.Marshal(content)
	if err != nil {
		return chatStoredMessage{}, err
	}
	var contextArg any
	if ref != nil {
		ctxData, err := json.Marshal(ref)
		if err != nil {
			return chatStoredMessage{}, err
		}
		contextArg = string(ctxData)
	}
	seq, err := chatNextSeq(ctx, tx, conversationID)
	if err != nil {
		return chatStoredMessage{}, err
	}
	var msg chatStoredMessage
	err = tx.QueryRow(ctx, `INSERT INTO ai_messages(workspace_id,conversation_id,seq,content,context)
		VALUES ($1,$2,$3,$4::jsonb,$5::jsonb) RETURNING id,created_at`,
		workspaceID, conversationID, seq, string(data), contextArg).Scan(&msg.ID, &msg.CreatedAt)
	if err != nil {
		return chatStoredMessage{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE ai_conversations SET updated_at=statement_timestamp() WHERE workspace_id=$1 AND id=$2`, workspaceID, conversationID); err != nil {
		return chatStoredMessage{}, err
	}
	msg.Seq = seq
	msg.Content = content
	msg.Context = ref
	return msg, nil
}

func chatCreateConversation(ctx context.Context, pool chatDB, workspaceID, userID, title, provider, model string, content llm.Message, ref *api.ContextRef) (chatConversation, chatStoredMessage, error) {
	var conv chatConversation
	var msg chatStoredMessage
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO ai_conversations(workspace_id,user_id,title,provider,model)
			VALUES ($1,$2,$3,$4,$5) RETURNING id,title,provider,model,created_at,updated_at`,
			workspaceID, userID, title, provider, model).
			Scan(&conv.ID, &conv.Title, &conv.Provider, &conv.Model, &conv.CreatedAt, &conv.UpdatedAt)
		if err != nil {
			return err
		}
		msg, err = chatInsertMessageTx(ctx, tx, workspaceID, conv.ID, content, ref)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT updated_at FROM ai_conversations WHERE id=$1`, conv.ID).Scan(&conv.UpdatedAt)
	})
	return conv, msg, err
}

func chatAppendMessage(ctx context.Context, pool chatDB, workspaceID, conversationID string, content llm.Message, ref *api.ContextRef) (chatStoredMessage, error) {
	var msg chatStoredMessage
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		msg, err = chatInsertMessageTx(ctx, tx, workspaceID, conversationID, content, ref)
		return err
	})
	return msg, err
}

func chatInsertToolMessage(ctx context.Context, pool chatDB, workspaceID, conversationID string, results []llm.ToolResult) (chatStoredMessage, error) {
	var msg chatStoredMessage
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		msg, err = chatInsertMessageTx(ctx, tx, workspaceID, conversationID, llm.Message{Role: llm.RoleTool, Results: results}, nil)
		return err
	})
	return msg, err
}

func chatStoreAssistantTurn(ctx context.Context, pool chatDB, workspaceID, conversationID string, assistant llm.Message, nonActionResults []llm.ToolResult, actions []chatNewAction) (string, []chatStoredAction, error) {
	var assistantID string
	stored := make([]chatStoredAction, 0, len(actions))
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		msg, err := chatInsertMessageTx(ctx, tx, workspaceID, conversationID, assistant, nil)
		if err != nil {
			return err
		}
		assistantID = msg.ID
		if len(nonActionResults) > 0 {
			if _, err := chatInsertMessageTx(ctx, tx, workspaceID, conversationID, llm.Message{Role: llm.RoleTool, Results: nonActionResults}, nil); err != nil {
				return err
			}
		}
		for _, action := range actions {
			previewData, err := json.Marshal(action.Preview)
			if err != nil {
				return err
			}
			var row chatStoredAction
			err = tx.QueryRow(ctx, `INSERT INTO ai_actions(workspace_id,conversation_id,message_id,call_id,tool,arguments,risk,preview,status)
				VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8::jsonb,'pending')
				RETURNING id,conversation_id,message_id,call_id,tool,arguments::text,risk,preview::text,status,coalesce(result::text,''),created_at,decided_at`,
				workspaceID, conversationID, assistantID, action.CallID, action.Tool, string(action.Arguments), action.Risk, string(previewData)).
				Scan(&row.ID, &row.ConversationID, &row.MessageID, &row.CallID, &row.Tool, new(string), &row.Risk, new(string),
					&row.Status, new(string), &row.CreatedAt, &row.DecidedAt)
			if err != nil {
				return err
			}
			row.Arguments = action.Arguments
			row.Preview = previewData
			stored = append(stored, row)
		}
		return nil
	})
	return assistantID, stored, err
}

func chatPendingActionCount(ctx context.Context, db chatDB, workspaceID, conversationID string) (int, error) {
	var count int
	err := db.QueryRow(ctx, `SELECT count(*) FROM ai_actions
		WHERE workspace_id=$1 AND conversation_id=$2 AND status IN ('pending','running')`, workspaceID, conversationID).Scan(&count)
	return count, err
}

func chatActionTitle(tool string) string {
	if t, ok := tools.Find(tool); ok {
		return t.Title
	}
	return tool
}

func chatActionFromStored(a chatStoredAction) api.AssistantAction {
	var preview chatPreview
	_ = json.Unmarshal(a.Preview, &preview)
	if preview.Changes == nil {
		preview.Changes = []api.AssistantActionChange{}
	}
	out := api.AssistantAction{
		Id:        a.ID,
		Tool:      a.Tool,
		Title:     chatActionTitle(a.Tool),
		Risk:      api.AssistantActionRisk(a.Risk),
		Status:    api.AssistantActionStatus(a.Status),
		Summary:   chatSanitize(preview.Summary),
		Changes:   preview.Changes,
		CreatedAt: a.CreatedAt,
		DecidedAt: a.DecidedAt,
	}
	if a.Status != "pending" && a.Status != "running" && len(a.Result) > 0 {
		var result api.AssistantActionResult
		if json.Unmarshal(a.Result, &result) == nil {
			if result.Completed == nil {
				result.Completed = []string{}
			}
			if result.NotRun == nil {
				result.NotRun = []string{}
			}
			out.Result = &result
		}
	}
	return out
}

func chatLoadedAreasFromMessages(messages []llm.Message) map[tools.Area]bool {
	loaded := map[tools.Area]bool{}
	for _, m := range messages {
		if m.Role != llm.RoleAssistant {
			continue
		}
		for _, call := range m.Calls {
			if call.Name != "load_tools" {
				continue
			}
			args, err := tools.DecodeArguments(call.Arguments)
			if err != nil {
				continue
			}
			if area, ok := args["area"].(string); ok && chatValidArea(tools.Area(area)) {
				loaded[tools.Area(area)] = true
			}
		}
	}
	return loaded
}

func chatValidArea(area tools.Area) bool {
	for _, entry := range tools.Areas {
		if entry.Area == area {
			return true
		}
	}
	return false
}

// chatDisplayMessages shows one answer as one message, exactly as it streamed,
// although every model call is stored on its own. Proposed actions end a message.
func chatDisplayMessages(messages []chatStoredMessage, actions []chatStoredAction) []api.AssistantMessage {
	byMessage := map[string][]chatStoredAction{}
	for _, a := range actions {
		byMessage[a.MessageID] = append(byMessage[a.MessageID], a)
	}
	out := make([]api.AssistantMessage, 0, len(messages))
	for i, msg := range messages {
		if msg.Content.Role == llm.RoleTool {
			continue
		}
		if msg.Content.Role == llm.RoleUser {
			out = append(out, api.AssistantMessage{
				Id: msg.ID, Role: api.User, Text: msg.Content.Text,
				Steps: []api.AssistantStep{}, ActionIds: []string{},
				Context: msg.Context, CreatedAt: msg.CreatedAt,
			})
			continue
		}
		if msg.Content.Role != llm.RoleAssistant {
			continue
		}
		results := map[string]bool{}
		for j := i + 1; j < len(messages) && messages[j].Content.Role == llm.RoleTool; j++ {
			for _, r := range messages[j].Content.Results {
				results[r.CallID] = r.IsError
			}
		}
		steps := []api.AssistantStep{}
		for _, call := range msg.Content.Calls {
			if call.Name == "load_tools" {
				status := api.AssistantStepStatusDone
				if isErr, ok := results[call.ID]; ok && isErr {
					status = api.AssistantStepStatusFailed
				}
				steps = append(steps, api.AssistantStep{Tool: call.Name, Title: "Load tools", Status: status})
				continue
			}
			tool, ok := tools.Find(call.Name)
			if !ok || tool.Risk != tools.RiskRead {
				continue
			}
			status := api.AssistantStepStatusDone
			if isErr, ok := results[call.ID]; ok && isErr {
				status = api.AssistantStepStatusFailed
			}
			steps = append(steps, api.AssistantStep{Tool: call.Name, Title: tool.Title, Status: status})
		}
		actionIDs := []string{}
		for _, a := range byMessage[msg.ID] {
			actionIDs = append(actionIDs, a.ID)
		}
		if n := len(out); n > 0 && out[n-1].Role == api.Assistant && len(out[n-1].ActionIds) == 0 {
			last := &out[n-1]
			if last.Text != "" && msg.Content.Text != "" {
				last.Text += chatTextGap
			}
			last.Id, last.CreatedAt = msg.ID, msg.CreatedAt
			last.Text += msg.Content.Text
			last.Steps = append(last.Steps, steps...)
			last.ActionIds = actionIDs
			continue
		}
		out = append(out, api.AssistantMessage{
			Id: msg.ID, Role: api.Assistant, Text: msg.Content.Text,
			Steps: steps, ActionIds: actionIDs, CreatedAt: msg.CreatedAt,
		})
	}
	return out
}

func chatDisplayActions(actions []chatStoredAction) []api.AssistantAction {
	out := make([]api.AssistantAction, 0, len(actions))
	for _, a := range actions {
		out = append(out, chatActionFromStored(a))
	}
	return out
}

func chatIsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
