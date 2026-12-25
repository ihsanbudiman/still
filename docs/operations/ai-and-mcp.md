# AI assistant and MCP

This guide is for the administrator of a company installation. It covers the server environment, the **AI assistant** page, limits, data sent to the model provider, approvals, personal access tokens, the `/mcp` endpoint, reverse proxies, errors, restarts and upgrades.

The assistant is off by default. The MCP endpoint is available whenever a person has a token, even if the assistant is off. Both use the same [tool registry](../../server/internal/tools) and the same API handlers as the browser. The assistant needs a configured provider on the server; MCP clients do not.

## Configuring the AI provider

You can configure the LLM provider directly from **Workspace settings → AI assistant** (`/admin/ai`) without editing `.env` or restarting Still, or via environment variables on the server.

### Admin UI configuration (recommended)

Open **Workspace settings → AI assistant** and fill in the **Provider** section:

- **Provider:** `Anthropic` (Messages API) or `OpenAI-compatible` (Chat Completions API).
- **Base URL:** Optional. Leave blank for the default (`https://api.anthropic.com` or `https://api.openai.com/v1`), or enter a gateway/local URL such as `http://host.docker.internal:11434/v1`.
- **API key:** Optional for local servers. Stored encrypted at rest in PostgreSQL using AES-256-GCM with `STILL_TOTP_KEY` (generated automatically by `make up`). The saved key is never returned to the browser, written to logs or recorded in audit entries.
- **Allowed models:** Comma-separated list of 1–50 model IDs.

Choose **Save provider**, then run **Test connection** and turn on **Allow the assistant**. Changes take effect immediately for new requests without restarting the server. Choose **Remove provider** to clear workspace-saved credentials (falling back to environment variables if set).

If both workspace settings and environment variables are set, workspace settings take precedence.

### Environment variables (optional)

Alternatively, the server reads four variables in `llm.FromEnv` when it starts as defaults when no provider is saved in workspace settings.

| Variable            | Default | Accepted values and effect                                                                                                                                                                                                                             |
| ------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `STILL_AI_PROVIDER` | empty   | Empty means the assistant is not configured; other AI variables are ignored. Must be exactly `anthropic` or `openai` (lowercase; surrounding spaces are trimmed). Any other value stops startup with `invalid AI configuration`.                       |
| `STILL_AI_BASE_URL` | empty   | Optional. Empty uses the provider default: `https://api.anthropic.com` for `anthropic`, `https://api.openai.com/v1` for `openai`. Must be an `http` or `https` URL with a host and no credentials, query or fragment. A trailing slash is removed.     |
| `STILL_AI_API_KEY`  | empty   | Optional; empty sends no key header, which works for a local server. Surrounding spaces are trimmed. Anthropic sends it as `x-api-key`; OpenAI sends `Authorization: Bearer <key>`. It is never logged or returned.                                    |
| `STILL_AI_MODELS`   | empty   | Required when `STILL_AI_PROVIDER` is set. Comma-separated allowlist. Each name is trimmed; an empty entry or a duplicate is an error, and the list must contain at least one model. Model names are limited to 1–200 characters when checked or saved. |

`compose.yaml` passes all four variables to the app with empty defaults. `ops/init-env.sh` does not generate them. Add them to `.env` or export them before `make up`; shell variables take precedence over the `.env` file used by Compose. Restart the app after changing them.

If the provider is empty, startup succeeds and the admin page shows **The assistant is not configured on this server.** If the provider is set with an invalid value, missing model list or invalid base URL, startup fails with a safe message that does not include the key.

### Anthropic-compatible provider

Use the Anthropic Messages API format. The server sends `POST <base>/v1/messages` with `stream: true`, tools, `max_tokens` and the `anthropic-version: 2023-06-01` header. When the key is set it sends `x-api-key`. A gateway must support streaming, tool use and thinking blocks if the model returns them; opaque provider blocks are stored and replayed unchanged.

```sh
STILL_AI_PROVIDER=anthropic
STILL_AI_API_KEY=replace-with-provider-key
STILL_AI_MODELS=model-id-1,model-id-2
# Optional. Omit for https://api.anthropic.com.
# STILL_AI_BASE_URL=https://api.anthropic.com
```

`STILL_AI_BASE_URL` is the prefix before `/v1/messages`. For the official API use `https://api.anthropic.com`. For a gateway use its root or prefix, for example `https://gateway.example.com/anthropic`, which becomes `https://gateway.example.com/anthropic/v1/messages`.

### OpenAI-compatible provider

Use the Chat Completions API format. The server sends `POST <base>/chat/completions` with `stream: true`, `stream_options.include_usage: true`, tools and `max_tokens`. For the hostname `api.openai.com` it sends `max_completion_tokens` instead of `max_tokens`. When the key is set it sends `Authorization: Bearer <key>`. The server must support streaming, tool calls and usage reporting. OpenAI, vLLM, Ollama, LiteLLM and similar servers work when they support these features.

```sh
STILL_AI_PROVIDER=openai
STILL_AI_API_KEY=replace-with-provider-key
STILL_AI_MODELS=model-id-1
# Optional. Omit for https://api.openai.com/v1.
# STILL_AI_BASE_URL=https://api.openai.com/v1
```

`STILL_AI_BASE_URL` is the prefix before `/chat/completions`. The OpenAI default already includes `/v1`. For a local server without a key:

```sh
STILL_AI_PROVIDER=openai
STILL_AI_BASE_URL=http://host.docker.internal:11434/v1
STILL_AI_MODELS=model-id-1
```

The address is opened from inside the app container, so `127.0.0.1` would be the container itself. `host.docker.internal` works with Docker Desktop. On Linux use an address of the model server that the container can reach.

## Check and enable a model

1. Open **Workspace settings → AI assistant** (`/admin/ai`). Configure **Provider**, **Base URL** (optional), **API key** (optional for local servers) and **Allowed models**, then choose **Save provider** — or rely on the server environment variables if configured.
2. Choose a model in **Model**. Choose **Test connection**. The server sends a small request with one tool named `still_check`. It requires the model to call that tool and then answer after the tool result. The check has a 60-second timeout and can run one at a time. The page says **Testing connection. This can take up to a minute.**
3. On success the page shows **Connection test passed at …**. The server stores the check fingerprint for the provider, effective base URL and model, and records `assistant.model_checked` in the audit log. A failed check returns `502 check_failed` with a safe provider message and stores nothing.
4. Turn on **Allow the assistant**. The switch is disabled with **Test a model first** until the selected model has a passed check. Saving an enabled setting for an unchecked model, or for another provider or base URL, returns `409 check_required`. Testing another model does not switch off the live enabled model. Changing the provider or base URL invalidates the old check and the assistant reports `disabled` until the model is checked again. Changing only the API key does not invalidate the check.
5. Provider changes save when you click **Save provider**. The switch, model and limit fields save automatically (limits save on blur or after a short pause). A concurrent edit returns `409 version_conflict` and shows **Settings changed elsewhere. Reload before editing.** with **Reload**. Settings changes are written to the audit log with old and new values (API key changes record only that the key was updated or removed, never the key itself).

The settings page also shows **Usage this month**: total input and output tokens, the percentage of the monthly token limit, and a table by person with messages, input tokens and output tokens. It shows totals only, never conversation content. The month and daily limits use the workspace time zone.

## Limits

The workspace settings row has these defaults when no row exists yet:

| Setting in **AI assistant**       |   Default | Range     | What it does                                                                                                                                                                                                                                                                                                                                                                                                                         |
| --------------------------------- | --------: | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Messages per person per day**   |       100 | 1 or more | Counts each accepted user message once per workspace calendar day for that person. Reserving a message writes an `ai_usage` row with `messages=1` atomically. At the limit, `POST /api/v1/assistant/messages` returns `429 daily_limit` and the assistant status reports `daily_limit`. A message that is accepted counts even if the provider later fails. `continue` does not add a message, but the monthly token limit stops it. |
| **Tokens per month**              | 5,000,000 | 1 or more | Counts provider-reported input and output tokens for the whole workspace in the workspace calendar month. Checked before a request starts; a request may start below the limit and exceed it while it runs. At or above the limit, new messages return `429 monthly_limit` and the status reports `monthly_limit`.                                                                                                                   |
| **Longest token lifetime (days)** |        90 | 1–365     | Maximum `expiresInDays` for new personal access tokens. Existing tokens keep their original expiry. The create-token form offers 7, 30, 90 or custom days; the server rejects values outside 1 to the maximum with `400 invalid_request`. This setting can be saved even when the assistant is not configured or is off.                                                                                                             |

Other limits in the server code:

- Message text is 1–8,000 characters after trimming. A new conversation title is the first line of the message, cleaned of control characters and limited to 80 characters.
- At most 16 assistant runs run at once per server process, and at most 2 per person. More returns `429 busy`. One conversation can run only one answer at a time; a second attempt returns `409 busy`. A crashed run's claim expires after about 6 minutes.
- One answer run times out after 5 minutes. It can make at most 12 model calls and at most 4,096 output tokens per call. Reaching the call limit ends with `done` and stop `step_limit`; a length or refusal stop is reported as `length` or `refused`.
- One turn can propose at most 10 actions and at most 1 high-risk action.
- Tool results sent to the model are cut at 60,000 characters with a note. Conversation history is trimmed from the oldest complete turns to fit 120,000 characters; a call and its tool results are kept together.
- A tool result larger than 1 MiB fails with `result_too_large` instead of being cut silently.
- Provider HTTP limits: 10-second connect and TLS timeouts, 120-second response-header timeout, 90-second idle stream timeout, 16 MiB maximum response and 4 MiB maximum SSE line. Redirects are not followed, so a key cannot reach another host.
- Streams send a `: ping` comment every 15 seconds and set a 30-second write deadline before each write.
- A person can have at most 20 active tokens. The admin token list returns at most 500 tokens. A person's own token list shows active tokens and tokens that ended in the last 90 days.

## Data sent to the provider

When the assistant runs, the server sends the selected provider:

- A system prompt with the person's name, workspace role, workspace name, workspace time zone, current date, and a short current-context line when the conversation has a project, issue or page context. The context line is resolved through authorized reads and includes the project key and name, issue key and title, or page title and ID.
- The conversation history for that conversation: user messages, assistant text, tool calls and tool results, and opaque provider data needed for replay such as Anthropic thinking blocks. Older turns may be left out to fit the context budget.
- Tool definitions for the core tools plus any tool areas loaded in that conversation: tool names, descriptions and JSON schemas. Admin tool definitions are included only for an admin who loads the administration area.
- Tool results from authorized API reads and actions, with rich text converted to Markdown. These can include issue, page, comment, user and attachment data that the signed-in person can already open. A result is wrapped with a random boundary before it is sent to the model.

The provider also receives the model name, maximum output tokens and stream flag. It does not receive the person's password, session cookie, personal access token, other conversations, or projects the person cannot access. A self-hosted model can keep this data inside the company network.

Conversations are stored in PostgreSQL in `ai_conversations`, `ai_messages` and `ai_actions`. Messages store the full `llm.Message`, including tool calls, results and opaque provider data. Actions store the arguments, the server-built preview, status and result. Deleting a conversation deletes its messages and actions. Usage rows in `ai_usage` store workspace, user, provider, model, token counts and message count, with no conversation ID or text; they survive conversation deletion.

## What is never logged

The assistant, MCP, token and provider code writes no prompts, answers, conversation text, tool arguments, tool results, personal token secrets or provider API keys to application logs, metrics labels, the audit log or error messages. Provider errors are fixed safe messages; upstream response bodies, URLs and keys do not enter them. Provider keys saved in workspace settings are encrypted at rest with AES-256-GCM using `STILL_TOTP_KEY` and are never returned to the browser. Personal token secrets are shown once and only a SHA-256 hash is stored; an idempotency receipt stores the token view without the secret.

Audit entries record assistant setting changes, model checks, token creation and revocation (name, prefix, scopes, expiry and owner, never the secret or hash), and administrative changes. Changes made through MCP or the assistant record `mcp` or `assistant` as their source in issue history, sprint events and the audit log. They do not record conversation text.

## Approvals

In the Still assistant, nothing is changed without a click. During answer generation the server runs only tools with risk `read`. When the model proposes a write or high-risk tool, the server validates the arguments and builds an approval card from stored arguments and current data through read tools. The model's own wording is never used to build the card. The card shows a title, summary, risk, and changes with labels and before/after values where available; control characters and bidirectional controls are escaped and oversized preview values are refused.

The action is stored with status `pending`. Pending or running actions block another message or `continue` in that conversation with `409 actions_pending`. The signed-in owner chooses **Approve** or **Reject**. Another person, including an administrator, gets `404 not_found` for someone else's action.

- **Reject** stores `rejected`; nothing runs.
- **Approve** marks the action `running` and runs the stored tool once with the stored arguments and the action ID as the idempotency key. The API handlers recheck current permissions, role, project access and versions. A lost permission marks the action `failed` with "You no longer have permission to run this change." A version conflict marks it `failed` with advice to read the latest state and propose a new change. The outcome is `done`, `partial` or `failed`; a partial result lists `completed` and `notRun` operations.
- Repeating the same decision returns the stored outcome without running again. The opposite decision returns `409 already_decided`. A double click lets one request run; the other gets the stored outcome or `409 busy`. If the process stops while an action is `running`, the card shows that it did not report back. For 3 minutes after the run started both choices return `409`. After that, **Check again** retries with the same action ID and step keys, so a change that was already saved is not applied twice, and **Close** marks it `failed`, even while the assistant is off.
- Approval requires the assistant to be enabled and configured at decision time. It rechecks the tool against the person's current role. High-risk actions are proposed one at a time.

External MCP clients are not covered by these approvals. They call tools directly under their own prompts and controls. That is why new tokens are read-only by default and why **Read and change** is a separate choice.

## Access tokens

People create tokens under **Account security → Access tokens (MCP)**. Administrators see all workspace tokens under **Workspace settings → Access tokens**.

- **Create:** Choose **Create token**, enter a **Token name** (1–80 characters, no control characters), an **Access level** (**Read only (recommended)** or **Read and change**), and optionally **Administration** for administrators. Choose **Expiry**: **7 days**, **30 days**, **90 days** or **Custom…** with **Expiry in days**. The server enforces 1 day to the workspace's **Longest token lifetime (days)**. A person can have at most 20 active tokens; creating more returns `409 token_limit`.
- **Secret:** A secret looks like `still_pat_` plus 43 base64url characters from 32 random bytes. The page shows it once in **Token created** with **Copy**, a **Claude Code** command and JSON for **Other MCP clients**. Only a SHA-256 hash is stored. The displayed prefix is `still_pat_` plus the first 6 characters of the secret. If the response with the secret is lost, the page says the secret was not received and offers **Revoke and make a new token**; the server never shows it again.
- **Scopes:** `read` allows read tools, `write` allows change tools, and `admin` allows admin tools. Admin tools that change something also need `write`. The page always includes `read` in a new token. A Viewer can only create a read-only token; a Member cannot choose `admin`; only an Admin can create a token with `admin`. At authentication, effective scopes are reduced to the person's current role: `write` is dropped for a Viewer and `admin` is dropped unless the person is an Admin. Tool visibility also checks the role. If no scopes are sent, the API defaults to `["read"]`.
- **Revocation:** **Revoke** stops a token immediately. A person can revoke only their own token; an administrator can revoke any token in the workspace. The request needs an `Idempotency-Key` and an empty JSON body and returns a `BatchResult` with `affectedCount` 1 for the first revocation and 0 if already revoked. Revocation writes a `token.revoked` audit entry. A revoked or unknown token returns `401 unauthorized` on its next `/mcp` call, including inside a change that already passed authentication but has not committed.
- **What ends a token automatically:** its expiry time (checked against database time); deactivating the owner revokes all of their tokens permanently, and reactivating does not restore them; changing or resetting a password revokes all of the owner's tokens; role changes lower effective scopes without revoking the row; and when the workspace requires two-step sign-in, a token cannot authenticate for a person who has not enrolled an authenticator. `last_used_at` is updated at most once every five minutes, best effort.

## Connect an MCP client

The endpoint is `POST <APP_ORIGIN>/mcp`. It serves the MCP Streamable HTTP transport with JSON responses and no server-side session, so any server instance can answer any request. Only `POST` is accepted; `GET`, `DELETE`, `PUT` and `PATCH` return `405` with `Allow: POST`. The request body limit is 36 MiB.

Send exactly one header:

```http
Authorization: Bearer still_pat_...
Content-Type: application/json
Accept: application/json, text/event-stream
```

Cookies and query parameters are never used for authentication. The server checks the prefix, shape and hash of the token, the person's active membership, the workspace two-step policy and the token's revocation and expiry on every request. A missing, malformed, expired, revoked or unknown token gets the same `401 unauthorized` body with `WWW-Authenticate: Bearer`. Repeated failed attempts from one remote address (10 or more in a minute) get `429 too_many_requests` with `Retry-After: 60`; a valid token is never blocked by other failures. The limiter uses the connection address and ignores `X-Forwarded-For`.

`/mcp` does not require an `Origin` header, so non-browser clients can connect. If an `Origin` header is present, there must be exactly one and it must equal `APP_ORIGIN` exactly; otherwise the server returns `403 invalid_origin`. Browser cookies are never accepted at `/mcp`. The other API routes keep their browser origin rule.

Claude Code example, with the token in an environment variable:

```sh
export STILL_TOKEN='still_pat_replace_with_your_token'
claude mcp add --transport http still https://still.example.com/mcp \
  --header "Authorization: Bearer $STILL_TOKEN"
```

For the local stack the URL is `http://127.0.0.1:8787/mcp`. The **Token created** dialog shows the same command with the current origin and token, plus a JSON snippet for other clients. Keep the token out of shell history, shared scripts and logs. Revoke and replace it if it leaks.

For writes, a client can set `_meta["still/idempotencyKey"]` to 1–200 printable characters. The server hashes that value with the token ID and tool name, so the same retry on the same tool and token reuses the receipt without applying the change twice. Without this field, every call gets a fresh random key and is a new change even with identical arguments. A retried call with a different request body returns `409 idempotency_conflict`.

## Tool areas and scopes

The registry has 56 tools in 8 areas. `read` tools require the `read` scope; `write` tools require `write`; admin tools require `admin`, and admin tools that change something also require `write`. The role is checked as well: a tool whose lowest role is Member or Admin is hidden from a Viewer, and Admin tools require the Admin role. MCP lists every tool the caller can use. The assistant starts with the 7 core tools and adds an area when the model calls `load_tools`; the administration area is offered only to admins.

| Area                    | Read                                                                              | Write                                                                                                   | High risk                                                                              |
| ----------------------- | --------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| Context and projects    | `get_context`, `get_project` (core); `get_project_settings` (admin)               | `create_project`, `update_project_settings`, `set_project_access` (admin)                               | –                                                                                      |
| Issues                  | `search`, `query_issues`, `get_issue` (core); `get_issue_activity`                | `create_issue`, `update_issue`, `move_issue`, `restore_issues`, `manage_labels_releases`, `link_issues` | `bulk_update_issues`, `unlink_issues`, `delete_label`, `delete_issue`                  |
| Boards                  | `get_board`; `get_column_impact` (admin)                                          | `save_board`, `save_column` (admin)                                                                     | `delete_board`, `delete_column` (admin)                                                |
| Sprints and reports     | `get_burndown`, `get_timeline`                                                    | `save_sprint`                                                                                           | `start_sprint`, `complete_sprint`, `delete_sprint`                                     |
| Docs                    | `list_docs`, `get_doc` (core)                                                     | `save_doc`                                                                                              | `delete_doc`                                                                           |
| Collaboration and Inbox | `get_inbox`                                                                       | `update_inbox`, `save_comment`, `respond_to_comment`, `set_watching`, `save_worklog`                    | `delete_worklog`, `delete_comment`                                                     |
| Files and CSV           | `list_attachments`, `read_attachment`; `export_csv`; `preview_csv_import` (admin) | `upload_attachment`                                                                                     | `delete_attachment`, `apply_csv_import` (admin)                                        |
| Administration          | `get_admin` (admin)                                                               | –                                                                                                       | `update_workspace`, `change_member_role`, `set_member_active`, `revoke_access` (admin) |

A Viewer gets the read tools only, except `export_csv` and admin tools, because `write` is never effective for that role. The tool descriptions and the [permissions matrix](../quality/permissions.md) record the same rules. The server enforces scopes, role, project access and validation; the model's choice is never trusted.

## Reverse proxy and streaming

Assistant answers stream as `text/event-stream` from `POST /api/v1/assistant/messages` and `POST /api/v1/assistant/conversations/{id}/continue`. The server sends `Cache-Control: no-store` and `X-Accel-Buffering: no`. Configure the reverse proxy so it does not buffer or compress these responses:

- Turn off response buffering for `/api/v1/assistant/` (for example `proxy_buffering off` in nginx) and do not cache or gzip `text/event-stream`.
- Allow a read timeout longer than the 15-second ping interval and the 5-minute run limit. For example set `proxy_read_timeout` to at least 6 minutes so a slow model is not cut off between pings.
- Allow the model check to run up to 60 seconds (`POST /api/v1/admin/ai/check`; the server extends that response's write deadline to 90 seconds).
- For `/mcp`, allow a request body of at least 36 MiB (`client_max_body_size`) because an attachment tool call can carry a 25 MiB file as base64.
- Preserve the `Authorization` header to `/mcp` and do not add a browser `Origin` header. Set `APP_ORIGIN` to the exact public HTTPS origin; the server checks it for browser writes and for any `/mcp` request that carries an `Origin`.
- Terminate TLS at the proxy and keep `APP_ORIGIN` on `https`. The app itself publishes plain HTTP on loopback in the default stack.

## Troubleshooting

HTTP errors use the JSON body `{code, message}`. After a stream has started, failures arrive as an `error` event with `{code, message, retryable}`. MCP tool failures return `isError: true` in the tool result, not an HTTP error.

| Code                                                                                                            | Where                             | Meaning and action                                                                                                                                                                                                                                                                             |
| --------------------------------------------------------------------------------------------------------------- | --------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `unauthorized` (401)                                                                                            | API and `/mcp`                    | No valid browser session, or missing, malformed, expired or revoked token on `/mcp`. Sign in or create a new token. `/mcp` also sends `WWW-Authenticate: Bearer`.                                                                                                                              |
| `forbidden` (403)                                                                                               | API and tool results              | Signed in, but the role lacks the permission or the request asks for a token scope the role cannot have. Use an account or token with the right role and scope.                                                                                                                                |
| `invalid_origin` (403)                                                                                          | Browser API and `/mcp`            | On browser writes the `Origin` header is missing, repeated or not exactly `APP_ORIGIN`. On `/mcp` a missing `Origin` is allowed, but a repeated or wrong one is rejected. Set `APP_ORIGIN` to the public origin and do not add an `Origin` header to MCP clients.                              |
| `not_found` (404)                                                                                               | API and tool results              | The object does not exist or is hidden from this person. Conversations and actions belonging to someone else return 404, also to administrators. The own-token routes return 404 for someone else's token; administrators list and revoke workspace tokens in the admin routes.                |
| `invalid_request` (400)                                                                                         | API                               | Invalid JSON, field, message text, context, conversation ID, decision, limit or token name/scope/expiry. Read the message and fix the request.                                                                                                                                                 |
| `invalid_idempotency_key` (400)                                                                                 | Write API                         | No `Idempotency-Key`, or not one value of 1–128 characters. Send one key per write and reuse it only for the same request.                                                                                                                                                                     |
| `idempotency_conflict` (409)                                                                                    | Write API                         | The same key was used with a different request. Use a new key for a new request.                                                                                                                                                                                                               |
| `unsupported_media_type` (415)                                                                                  | JSON API                          | The request is not `application/json`. Send the right `Content-Type`.                                                                                                                                                                                                                          |
| `not_configured` (409)                                                                                          | Assistant and model check         | `STILL_AI_PROVIDER` is empty or the provider could not be built. Set the server variables and restart.                                                                                                                                                                                         |
| `disabled` (409)                                                                                                | Assistant and action decision     | The workspace has not enabled the assistant, the model is empty or no longer allowed, or the provider/base URL/model check is stale. Check the model and enable it on **AI assistant**.                                                                                                        |
| `check_required` (409)                                                                                          | Update AI settings                | Enabling or choosing a model without a passed check for the same provider, base URL and model. Run **Test connection** for the selected model.                                                                                                                                                 |
| `version_conflict` (409)                                                                                        | Update AI settings                | Someone else changed the settings. Reload the page and submit again.                                                                                                                                                                                                                           |
| `busy` (409 or 429)                                                                                             | Assistant, action and model check | A model check is already running; the conversation already has a running answer; an approved action is still running (retry after 3 minutes); or too many assistant runs are active (429: 16 total, 2 per person). Wait and retry.                                                             |
| `actions_pending` (409)                                                                                         | Send or continue                  | The conversation has a pending or running action. Approve or reject it first.                                                                                                                                                                                                                  |
| `nothing_to_continue` (409)                                                                                     | Continue                          | The conversation is not waiting for an answer after a stored user message or decided action. Send a new message instead.                                                                                                                                                                       |
| `model_unavailable` (409)                                                                                       | Send or continue                  | The conversation's provider or model is no longer in the allowlist or the server provider changed. Start a new conversation or restore the model configuration.                                                                                                                                |
| `already_decided` (409)                                                                                         | Action decision                   | The action was already decided with the opposite decision, or a reject arrived while it was running. Read the stored outcome.                                                                                                                                                                  |
| `daily_limit` (429)                                                                                             | Send message and status           | The person reached **Messages per person per day** for the workspace day. Wait for the next day or raise the limit. The status endpoint returns this as `reason`.                                                                                                                              |
| `monthly_limit` (429)                                                                                           | Send message and status           | The workspace reached **Tokens per month**. Wait for the next month or raise the limit. The status endpoint returns this as `reason`.                                                                                                                                                          |
| `token_limit` (409)                                                                                             | Create token                      | The person has 20 active tokens. Revoke one first.                                                                                                                                                                                                                                             |
| `too_many_requests` (429)                                                                                       | `/mcp`                            | Ten or more failed token attempts from one remote address in a minute. Wait for `Retry-After: 60`; use a valid token.                                                                                                                                                                          |
| `check_failed` (502)                                                                                            | Model check                       | The provider check failed: credentials, rate limit, unavailable, bad request, unsupported tools, bad response or timeout. The message is safe; fix the provider or model.                                                                                                                      |
| `unavailable` (503)                                                                                             | `/mcp` authentication             | The database lookup for token authentication failed. Retry when the database is ready.                                                                                                                                                                                                         |
| `not_ready` (503)                                                                                               | `/readyz`                         | The database or schema is not ready. Run migrations and check PostgreSQL.                                                                                                                                                                                                                      |
| `internal_error` (500)                                                                                          | API, stream or tool result        | Unexpected server failure. The message is generic. Check server logs, `/readyz` and the database.                                                                                                                                                                                              |
| `auth`, `rate_limited`, `bad_request`, `context_too_long`, `bad_response`                                       | Stream `error` event              | The provider rejected credentials (`auth`), is busy (`rate_limited`, retryable), rejected the request (`bad_request`), the conversation is too long (`context_too_long`), or returned an invalid response (`bad_response`). `unavailable` is retryable and also covers a 5-minute run timeout. |
| `unknown_tool`, `insufficient_scope`, `invalid_arguments`, `missing_key`, `result_too_large`, `unknown_outcome` | MCP tool result                   | The tool does not exist; the token lacks its scope; arguments or `_meta["still/idempotencyKey"]` are invalid; a write had no key; the result exceeded 1 MiB; or an interrupted write may or may not have saved. Retry an `unknown_outcome` with the same key, or read current state first.     |
| HTTP 413                                                                                                        | `/mcp`                            | Request body larger than 36 MiB. Send a smaller file or split the call.                                                                                                                                                                                                                        |

## Restarts, upgrades and backups

**Restart and open answers.** When the app stops, open answer streams are cancelled through `httpx.StreamContext`. The model call stops and the server saves the text received so far if it is not empty, using a 15-second save context that is not tied to the closed request. That partial text is stored as an assistant message; the conversation stays in PostgreSQL. Because that turn ends with an assistant message and no pending tool call, `continue` returns `nothing_to_continue`; send a new message to continue. A provider error stores no partial answer, so `continue` can retry from the last stored user message. Pending approvals survive a restart and can still be decided. An action that was running stays `running`; **Approve** returns `409 busy` for 3 minutes after it started, then retries safely with the same action ID and step keys. Usage returned by the provider before the stop is recorded. Ordinary requests get up to 10 seconds of graceful shutdown.

**Upgrade.** Migration [`00010_ai.sql`](../../server/db/migrations/00010_ai.sql) adds `ai_settings`, `ai_conversations`, `ai_messages`, `ai_actions`, `ai_usage` and `personal_tokens`. It does not change existing tables or backfill rows. The migration tests cover the constraints, cascades and a populated upgrade from schema 9. Run the normal migration step (`still migrate` or `make up`) before starting the new version. The down migration drops all six tables, including conversations, usage, settings and tokens; do not run it on a deployment whose data you need. The new settings row is absent until first save, which means the assistant is off with the defaults above.

**Backups.** Conversations, messages, actions, settings, usage and personal tokens live in PostgreSQL. Valkey does not store them. Back up PostgreSQL together with the matching `.env` or deployment secret containing `STILL_AI_API_KEY` (the key itself is not in the database). Treat database backups as private: they contain conversation text, tool arguments and results, and token metadata and hashes, even though token secrets and provider keys are not stored there. After restoring an older backup, remember that a token revoked after that backup can become usable again if it has not reached its expiry; revoke affected tokens or restore to a recent enough point. The [restore runbook](restore.md) covers coordinated PostgreSQL and private file recovery. There is no automatic retention cleanup for conversations, usage or expired/revoked token rows; delete conversations in the app and revoke tokens as needed.
