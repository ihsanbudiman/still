# AI build plan: work packages

How the milestones in `ai-assistant-plan.html` (the spec: read it first) are split between parallel workers.
All workers share one checkout. This file fixes the contract and who owns which files.

## Status: in progress, 24 December 2026

Nothing is committed. The assistant and MCP work in the browser against the fake provider, and Claude Code connects to `/mcp`. No real model has been tried.

Done and reviewed:

- [x] M10 registry: 56 tools, permissions, Markdown conversion
- [x] LLM adapters: Anthropic-compatible and OpenAI-compatible, with a fake server
- [x] WEBLIB: stream client, safe Markdown, chat state
- [x] CONTRACT: API, migration `00010_ai.sql`, wiring, stubs, `/mcp` origin rule, stream shutdown

Second round. Ticked packages are reviewed and tested:

- [x] CHAT: engine, conversations, approvals
- [x] SETTINGS: switch, connection check, limits, usage
- [x] TOKENS: personal access tokens
- [x] MCP: server at `/mcp`
- [x] PANEL: side panel, approval cards, entry points, chat design system (`docs/design-system.md`)
- [x] ADMINUI: AI admin page, token pages
- [x] E2E: browser tests with the fake provider
- [x] DOCS: README, operations, permissions, `IMPLEMENTATION_PLAN.md`
- [x] REVIEW: security and correctness, then fixes and the full test run. One browser test fails, and also fails without this work: `mockup-parity.spec.ts`, "Advanced fields and repeated creation fit a short phone screen"
- [ ] Try it with a real model: needs a chosen provider, key and model from the owner. Also run `tools/testdata/choices.json` against it, which may cost money.

Not planned now: M14 (OAuth), only if a client cannot use a token.

To resume: the detailed instructions for the six workers are in their threads (Chat engine, AI settings and limits, Personal tokens, MCP server, Assistant side panel, AI admin and token pages). They use Pi, DeepSeek V4.1 Flash 1214, thinking `max`.

## Rules for every worker

1. Read this file, the spec, and the code next to what you will change. Then do **only your package**.
2. Edit only files your package owns. If you need a change elsewhere, do not make it: put the exact change in your final report under "Needs from others".
3. Never commit, stage, stash, reset, checkout, switch branch or push. Never revert or reformat changes you did not make; others are editing at the same time. Never run `prettier --write .` or `gofmt -w .` on the whole tree: format only your own files.
4. Never touch the running `still` Docker stack or any other existing container: no `make up`, `down`, `logs` or `bootstrap`. Go database tests run only through `sh ci/test-go.sh <packages>`, browser tests only through `sh ci/verify-stack.sh` as described in the Makefile. Both use isolated resources.
5. No real model calls, API keys, or company data. Use the fake provider and synthetic data. Never print secrets.
6. Do not weaken, skip or delete a test to make it pass. Do not edit an existing migration.
7. Match the surrounding style: short comments that explain why, plain wording, no new dependency unless your package names one. UI uses existing design-system components and tokens (`docs/design-system.md`), works by keyboard, in light and dark, and at 390px.
8. Do the work yourself. Do not start other agents. Temporary files go in `$TMPDIR`, not the repo.
9. If another package's unfinished file breaks a whole-repo command, run the narrower command for your files and say so.
10. Finish with a report under 300 words: files changed, commands run with real results, "Needs from others", and anything unfinished or untested. Never claim a check you did not run.

## Security rules (these are the point of the feature)

- Enforcement is server code, never the prompt. The model and all tool output are untrusted.
- Every tool call goes through `tools.Executor.Run` with the caller's `auth.Principal`. Never query issues or docs directly for the model.
- The assistant never runs a tool whose `Risk` is not `read` during generation. It stores a pending action. Only the signed-in owner's decision request runs it, once, with the stored arguments.
- An approval card is built by the server from the stored arguments and current data. Never from the model's own words.
- Conversations, actions and tokens belonging to someone else return 404, also for administrators.
- Assistant text is rendered without raw HTML, images or remote loading. Only same-origin links are clickable, others show as text. This blocks data leaks through links and images.
- Provider keys, token secrets, prompts and answers never enter logs, metrics labels, the audit log or error messages.

## Contract

### Go packages

`still/internal/llm` (package LLM) has no database or Still imports:

```go
type Role string // "user", "assistant", "tool"
type ToolCall struct { ID, Name string; Arguments json.RawMessage }
type ToolResult struct { CallID string; Content string; IsError bool }
type Message struct {            // JSON tags in lowerCamel, stored in ai_messages.content
    Role Role; Text string
    Calls []ToolCall             // assistant only
    Results []ToolResult         // tool only
    Opaque json.RawMessage       // provider data that must be replayed unchanged (e.g. thinking blocks)
}
type Tool struct { Name, Description string; Schema json.RawMessage }
type Usage struct { Input, Output int64 }
type Request struct { Model, System string; Messages []Message; Tools []Tool; MaxTokens int }
type Response struct { Message Message; Stop string; Usage Usage } // Stop: "end", "tools", "length", "refused"
type Provider interface {
    Name() string // "anthropic" or "openai"
    Stream(ctx context.Context, req Request, onText func(string) error) (Response, error)
}
type Config struct { Provider, BaseURL, APIKey string; Models []string }
func FromEnv() (*Config, error)          // nil, nil when STILL_AI_PROVIDER is empty
func New(Config) (Provider, error)
func Check(ctx context.Context, p Provider, model string) error // proves streaming and a tool round trip
type Error struct { Code, Message string; Retryable bool } // auth, rate_limited, unavailable, bad_request, context_too_long, bad_response
```

Environment: `STILL_AI_PROVIDER` (`anthropic` or `openai`), `STILL_AI_BASE_URL` (optional, provider default), `STILL_AI_API_KEY` (optional for local servers), `STILL_AI_MODELS` (comma-separated allowlist, at least one).
`still/internal/llm/llmtest` offers a scripted fake HTTP server speaking both formats.

`still/internal/assistant` : `type Deps struct { Pool *pgxpool.Pool; Exec *tools.Executor; Config *llm.Config; Provider llm.Provider }`; `Register(mux *http.ServeMux, d Deps)`. Provider and Config may be nil. `registerChat` and `registerSettings` own the chat and settings routes. Shared SETTINGS helpers in `limits.go`: `type Settings`, `loadSettings(ctx, db querier, workspaceID string) (Settings, error)`, `(d Deps) status(ctx, actor access.Actor) (api.AssistantStatus, error)`, `(d Deps) reserve(ctx, actor access.Actor) error`, `(d Deps) recordUsage(ctx, actor access.Actor, provider, model string, u llm.Usage) error`.
`still/internal/tokens` : personal tokens. `Register(mux, pool)`, and `Authenticate(ctx, pool, secret) (Token, error)` where `Token{ID, WorkspaceID, UserID, Role string; Scopes []tools.Scope; Principal auth.Principal}`.
`still/internal/mcpserver` : `New(pool, exec *tools.Executor, version string) http.Handler`.

### Migration `00010_ai.sql` (package CONTRACT)

- `ai_settings`: workspace_id PK, enabled default false, model default '', checked_fingerprint, checked_at, enabled_fingerprint (the check the live model was enabled with, so testing another model never switches it off), daily_messages_per_user default 100, monthly_tokens default 5000000, token_max_days default 90 (1 to 365), version, updated_at. A missing row means these defaults.
- `ai_conversations`: id, workspace_id, user_id, title, provider, model, created_at, updated_at. Deleting one deletes its messages and actions.
- `ai_messages`: id, workspace_id, conversation_id, seq (unique per conversation), content jsonb (`llm.Message`), context jsonb null, created_at. The added workspace_id and `(workspace_id, conversation_id)` FK keep messages in their conversation's workspace; deleting a conversation cascades.
- `ai_actions`: id, workspace_id, conversation_id, message_id, call_id, tool, arguments jsonb, risk (write/high), preview jsonb, status (pending, running, done, partial, failed, rejected), result jsonb null, created_at, decided_at. Unique (message_id, call_id). The action id is the executor key. The added workspace_id and composite FKs scope actions to their conversation and message; deleting a conversation cascades. `decided_at` is set exactly for non-pending/non-running statuses.
- `ai_usage`: id, workspace_id, user_id, provider, model, input_tokens, output_tokens, messages, created_at. No conversation text or id. Survives deletion. `messages` counts user turns for the daily limit (reserve inserts one atomically); provider and model default to empty strings for those rows.
- `personal_tokens`: id, workspace_id, user_id, name, prefix, hash bytea unique (SHA-256 of a 256-bit random secret), scopes text[], created_at, expires_at not null, last_used_at, revoked_at, revoked_by. Secrets look like `still_pat_<43 base64url chars>`.

Foreign keys and workspace scoping follow the existing tables. Add indexes for the listed reads.

### HTTP API (package CONTRACT writes `openapi.yaml`)

| Operation | Route | Notes |
|---|---|---|
| getAssistant | GET /api/v1/assistant | `{enabled, configured, provider, model, messagesLeftToday, reason}`; reason: null, not_configured, disabled, daily_limit, monthly_limit |
| listConversations | GET /api/v1/assistant/conversations | own only, newest first, cursor paging |
| getConversation | GET /api/v1/assistant/conversations/{id} | display messages and actions |
| deleteConversation | DELETE same | |
| sendAssistantMessage | POST /api/v1/assistant/messages | `{conversationId?, text (1..8000), context?: {kind: project/issue/doc, id}}`, `text/event-stream` |
| continueConversation | POST /api/v1/assistant/conversations/{id}/continue | stream; 409 `actions_pending` while any action is undecided |
| decideAssistantAction | POST /api/v1/assistant/actions/{id}/decision | `{decision: approve/reject}`, returns AssistantAction. Repeating the same decision returns the stored outcome |
| getAiSettings, updateAiSettings | GET, PATCH /api/v1/admin/ai | admin; includes provider, base host and allowed models read-only, `version` for conflicts. Enabling needs a passed check for this provider, base URL and model |
| checkAiModel | POST /api/v1/admin/ai/check | `{model}`. A 200 means that model passed. The returned settings still describe the saved model |
| getAiUsage | GET /api/v1/admin/ai/usage | this month: totals and per person. No content |
| listMyTokens, createToken, revokeMyToken | GET, POST /api/v1/account/tokens, DELETE /api/v1/account/tokens/{id} | create returns `secret` once; default scopes `["read"]`; `admin` scope needs the Admin role; expiry at most token_max_days |
| listAllTokens, revokeAnyToken | GET /api/v1/admin/tokens, DELETE /api/v1/admin/tokens/{id} | admin; never returns secrets or hashes |

`AssistantMessage` (display): `{id, role: user/assistant, text, steps: [{tool, title, status: running/done/failed}], actionIds, context?, createdAt}`.
`listConversations` returns `ConversationPage {items: Conversation[], nextBefore?}` with `before` and `limit` (1–100) query parameters. `deleteConversation` and the token revocation operations use the existing delete convention: required `Idempotency-Key` plus an `EmptyAction` body, returning `BatchResult`. `updateAiSettings`, `checkAiModel` and `createToken` also require `Idempotency-Key`; `checkAiModel` returns the updated `AiSettings`. The streaming operations and `decideAssistantAction` take no key. `createToken` returns `CreatedToken`; `secret` is present only on the first successful response and is never stored in the idempotency receipt, so a replay returns the stored token view without `secret`.
`AssistantAction`: `{id, tool, title, risk, status, summary, changes: [{label, before?, after?}], result?: {message, partial, completed, notRun}, createdAt, decidedAt?}`.

Stream events (`event:` name, one-line JSON `data:`), with a `: ping` comment every 15 seconds:
`conversation {id,title}` first, then any of `text {delta}`, `step {id,tool,title,status}`, `action {AssistantAction}`, and exactly one last event: `done {messageId, stop: end/actions/length/refused/step_limit}` or `error {code,message,retryable}`.
Errors known before streaming use normal JSON errors. The `conversation` event is sent only after the user's message is stored. A client disconnect cancels the model call and stores the text received so far as the answer. A provider error stores no partial answer and never runs or stores the calls that came with it, so `continue` can answer again.
`continue` is allowed when the last stored message is a user message or a turn whose actions are all decided; otherwise it returns 409 `actions_pending` or `nothing_to_continue`. The client never resends a message after it saw `conversation`: it calls `continue`, or reloads the conversation if the connection was lost. Conversations stay on their first provider and model; if it is no longer allowed, return 409 `model_unavailable`.

These operations are not tools: add them to the tool coverage exclusion list with a reason.

## Streams, shutdown and saved work

- Streams use `httpx.StreamContext(r.Context())` for the model call, and `http.NewResponseController(w).SetWriteDeadline` before each write. Never raise the server's global timeouts.
- Work that must be saved (partial answers, usage, an approved action and its result) uses `context.WithoutCancel` plus its own short timeout, so a closed tab never leaves it half recorded.
- Never hold a database transaction or lock while calling the model or running a tool.

## Packages

| Package | Owns | After |
|---|---|---|
| M10 registry | `server/internal/{tools,richtext,change,auth}` | – |
| LLM adapters | `server/internal/llm/**` | – |
| WEBLIB stream client, safe Markdown, chat state | `web/src/lib/features/assistant/*.ts` | – |
| CONTRACT | `api/openapi.yaml`, generated files, `00010_ai.sql`, `cmd/still/main.go`, `httpserver/**`, `compose.yaml`, tool exclusion list, compile-ready stubs of `assistant`, `tokens`, `mcpserver` | M10, LLM |
| CHAT engine, conversations, actions | `server/internal/assistant/` except `settings*.go` | CONTRACT |
| SETTINGS switch, limits, check, usage | `server/internal/assistant/settings*.go` | CONTRACT |
| TOKENS | `server/internal/tokens/**` | CONTRACT |
| MCP | `server/internal/mcpserver/**`, `server/go.mod`, `go.sum` | CONTRACT |
| PANEL side panel, cards, entry points | `web/src/lib/features/assistant/*.svelte`, `Workspace`, `Sidebar`, `CommandPalette`, `Shortcuts`, `ProjectShell`, issue and doc view edits | CONTRACT, WEBLIB |
| ADMINUI AI page, token lists | `web/src/lib/features/{admin,account}/**`, `routes/{admin,account}/**` | CONTRACT |
| E2E browser tests with the fake provider | `web/tests/assistant*.spec.ts`, `tokens.spec.ts`, `ci/**` | all above |
| DOCS | `README.md`, `docs/operations`, `docs/quality`, `IMPLEMENTATION_PLAN.md` | all above |
| REVIEW security and correctness | read-only | all above |
