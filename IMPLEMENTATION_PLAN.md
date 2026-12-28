# Still — implementation plan and tracker

**Status** · Release 1 passed local review and QA on 23 December 2026. See the [verification results and performance limits](docs/quality/README.md#release-1-verification). The AI assistant and MCP work (M10–M13) is implemented against the fake provider; no real model has been tried. Claude Code has connected to the MCP server, but no AI has used the tools through it. See [M10–M13 notes](docs/quality/m10-m13.md).

**Release scope** · M0–M7, offline CSV included. M10–M13 add the AI assistant and MCP and are in review. M14 (OAuth) is not planned. M8 (GitHub) is in review against a fake GitHub; it has not been tried with a real GitHub App. M9 is deferred.

**Product reference** · [Interactive Still mockup](mockups/list-view.html). Warung POS is a fictional project inside Still, not the application to build.

- [Milestones and acceptance tests](#milestones-and-acceptance-tests)
- [Implementation decisions](#implementation-decisions)
- [Architecture and API](#architecture-and-api)
- [Data and consistency rules](#data-and-consistency-rules)
- [Sprint reporting specification](#sprint-reporting-specification)
- [Review checklist](#review-checklist)

## How to track progress

Use the milestone table for status and the checkboxes for work. Assign an owner when work starts. Change status to `In progress`, `Blocked`, `In review` or `Done`. Mark a milestone done only when its acceptance tests pass and the evidence column links to the change and test results. Record product decisions in the decision table rather than silently treating proposals as requirements.

| ID | Deliverable | Depends on | Status | Owner / evidence |
|---|---|---|---|---|
| M0 | Foundation and design system | Design gates | Done | [Gates and evidence](docs/quality/README.md#m0) |
| M1 | Sign in, create a project and move a card | M0 | Done | [Gates and evidence](docs/quality/README.md#m1) |
| M2 | Issues, All issues and My work | M1 | Done | [Gates and evidence](docs/quality/README.md#m2) |
| M3 | Boards and workflows | M2 | Done | [Gates and evidence](docs/quality/README.md#m3) |
| M4 | Backlog, sprints and history capture | M3 | Done | [Gates and evidence](docs/quality/README.md#m4) |
| M5 | Burndown and Timeline | M4 | Done | [Gates and evidence](docs/quality/README.md#m5) |
| M6 | Collaboration, Docs and Inbox | M2; can run alongside M3–M5 | Done | [Gates and evidence](docs/quality/README.md#m6) |
| M7 | Administration, CSV and release readiness | M5, M6 | Done | [Gates and evidence](docs/quality/README.md#m7) |
| UI | Match the interactive mockup across pages, dialogs and keyboard states | M0–M7 | In review | [Page checks and evidence](docs/quality/ui-parity.md) |
| M8 | GitHub integration | M7 | In review | [M8 notes](docs/quality/m8.md) |
| M9 | Jira Cloud and Confluence transfers | M7; independent of M8 | Deferred | D7 |
| M10 | Tool registry | M7 | Done | [M10–M13 notes](docs/quality/m10-m13.md#m10) |
| M11 | MCP server and personal tokens | M10 | In review | [M11 notes](docs/quality/m10-m13.md#m11) |
| M12 | Read-only assistant | M10; independent of M11 | In review | [M12 notes](docs/quality/m10-m13.md#m12) |
| M13 | Assistant actions | M12 | In review | [M13 notes](docs/quality/m10-m13.md#m13) |
| M14 | OAuth for hosted clients | M11 | Not planned | Only if a client cannot use a personal token |

## Design gates

Neon's verdict on the original plan was **revise before implementation**. The proposed corrections are incorporated below. The design decisions below apply to this implementation. The review checklist requires separate test evidence.

- [x] **P0-1 — Access:** Decide workspace scope, project visibility and lead privileges (D3, D6). Write down expected permissions for each role, including project denial, imports, moderation and attachments.
- [x] **P0-2 — Dependencies:** Confirm M0 uses static fixtures only, M1 provisions access tables before protected endpoints, and M4 connects every earlier write path to sprint history before activating sprints.
- [x] **P0-3 — Retries and moves:** Agree on the mutation contract, retry key scope, project-wide rank and stale-anchor behavior. Include dropped-response and concurrent-move tests in M1.

### Access rules for Release 1

Check active membership and project visibility before every action. Workspace-visible projects are visible to active workspace members. Private projects require an explicit grant for every role, including administrators. Grant the creator and assigned lead access at creation. The lead designation adds no capabilities. Return 401 for unauthenticated access, 404 for hidden and cross-workspace objects, and 403 for disallowed actions on visible resources.

| Capability on accessible resources | Admin | Member | Viewer |
|---|---|---|---|
| Read, download authorized files, comment, react, watch, manage own inbox | Yes | Yes | Yes |
| Edit or remove own comments | Yes | Yes | Yes |
| Create, edit, move, delete and restore issues, manage taxonomy, log own time | Yes | Yes | No |
| Upload, link, edit Docs, manage sprints and export CSV | Yes | Yes | No |
| Manage boards, columns, project creation, access, settings and CSV import | Yes | No | No |
| Moderate others, administer workspace, people and sign-in policies | Yes | No | No |

Workspace administration is workspace-scoped. Project moderation and configuration still require project access. Use a single workspace per deployment. Check every referenced object, including links, search results, private files, and idempotent responses. See [write ordering](#writes-ordering-and-retries) for the agreed transaction sequence.

## Product scope

### Confirmed behavior

- **Board** is the first and default project view. Tabs: **Board → Backlog → All issues → Timeline → Burndown**.
- **My work** opens Board, filtered to open issues assigned to the signed-in user. It must not navigate to All issues. D1 includes backlog and counts only matching board cards.
- **Burndown** is a Jira-style sprint report with a sprint selector, story points or issue count, remaining work versus guideline, non-working days, summary metrics and linked change history.
- Preserve the mockup's compact visual language, light and dark themes, responsive layout, issue panel and keyboard interactions.
- The application uses **SvelteKit, shadcn-svelte, Go, PostgreSQL and Valkey**. Private files live in RustFS.

### Release boundaries

- **Release 1 (M0–M7):** A usable issue tracker with projects, workflows, sprints, reporting, collaboration, Docs, administration and Jira-compatible CSV transfer.
- **Release 2 (M8–M9):** Live GitHub, Jira Cloud and Confluence integrations, subject to D7. External registrations and credentials are separate prerequisites.
- **Later:** Workspace switching, custom-field administration and Slack. These are placeholders in the mockup. Minimal project creation is required in M1 even though the prototype only shows a notice.
- **Test fixtures only:** Demo people, projects, dates, seeded sprint events and integration activity. Do not ship fake progress, demo PR actions, mock saves or a hard-coded timeline window.

## Milestones and acceptance tests

### M0 — Foundation and design system

- [x] Set up `web/`, `server/`, `api/`, local Compose, CI, migrations and generated API types. Keep the mockup as a reference, not production source.
- [x] Build the SvelteKit shell against static fixtures. Map shadcn-svelte and Tailwind tokens to the mockup's OKLCH colors. Self-host Geist; preserve the 13px base text, 240px sidebar, 470px issue panel and container breakpoints.
- [x] Implement sidebar, breadcrumbs, tab order, Create, command palette, theme switch, shortcuts and responsive navigation.
- [x] **Accept:** One documented command starts the local shell and dependencies without domain seed tables. CI checks build, types, formatting and generated API drift. Compare the shell at 1440, 1024, 760 and 390px in both themes.

### M1 — First working slice: sign in and move a card

1. [x] Migrate workspace, user, membership, role permissions, session, project, project access, column, board, issue, history and idempotency tables. Add scoped constraints, indexes and a synthetic seed after migrations.
2. [x] Implement admin bootstrap, password login/logout, workspace-bound sessions and a shared authorization check. Create a project with a key, name, lead, default board and four initial columns.
3. [x] Implement create, list, issue-by-key lookup and move APIs. Make numbering, order, history, retry handling and project revision transactional.
4. [x] Connect Board, Create, card details, drag and drop, keyboard-accessible **Move to**, and optimistic rollback. Support direct links and browser refresh.
5. [x] **Accept:** Sign in, create a project and two cards, move one to In progress, reload and verify status and order. `/` and `/p/{key}` open Board. A failed move restores the original placement and shows an error.
6. [x] **Accept:** Viewer read-only mutations return 403; hidden and cross-workspace resources return 404. Fifty concurrent successful creates allocate 50 distinct consecutive issue numbers. Replaying a committed request creates no duplicate rows or history. A stale move anchor produces a recoverable conflict.

### M2 — Issues, All issues and My work

- [x] Implement epic → story/task/bug → sub-task hierarchy, title, description, status, priority, dates, points, labels, releases, reporter, assignee, flags, comments and history. Sprint UI arrives in M4; files, links, time and watchers in M6.
- [x] Build the issue panel and full-page view, inline editing, duplicate, soft delete and undo. Validate rich text on the server; preserve local drafts on conflicts.
- [x] Build tree and grouped views, sorting, display options, search, preset views, assignee shortcuts, filter chips, multi-select, atomic bulk edits and read-only JQL text. Paginate trees by root with complete descendants.
- [x] Route My work to the default project board with symbolic `assignee=me&status=open` filters. Finalize sprint and badge behavior in D1 and verify again in M4.
- [x] **Accept:** From every project tab, My work opens Board with the expected cards. Two edits to different fields both succeed; stale edits to the same field return 409. Undo restores only the affected deletion batch. A failed bulk edit changes nothing.

### M3 — Boards and workflows

- [x] Support multiple sprint and flow boards, board scope filters, row grouping by epic or assignee, ranking, contextual actions and column creation, rename, reorder, category, WIP limit and deletion.
- [x] Preserve at least one done and one non-done column. Require a destination when deleting a populated column, including references from soft-deleted issues.
- [x] Compute WIP counts before personal filters, within board scope. Warn rather than block. Use `done_at`, not last edit time, if D9 limits completed cards.
- [x] **Accept:** Keyboard and touch alternatives exist for drag operations. Filtered views cannot hide a WIP warning. Concurrent moves never duplicate ranks. Deletion and restoration leave no invalid references.

### M4 — Backlog, sprints and event capture

- [x] Add sprint tables, membership, baseline, event history and the one-active-sprint constraint. Implement backlog ranking, sprint creation, planning, schedule, start, completion, carry-over and planned-sprint deletion.
- [x] Connect all existing issue writes to the same event logic: create, duplicate, move, edit, bulk change, delete, restore, column recategorization and column deletion with reassignment. Require future import and automation paths to use it too.
- [x] Freeze the completed report before carrying unfinished work to the backlog or a planned sprint. Return reopened work to the backlog if its former sprint is closed.
- [x] **Accept:** Exactly one of two concurrent starts succeeds. A move racing completion lands wholly before or after close. Verify issue history, sprint events and revision for every write path. Restoring a deleted open issue after sprint completion cannot change the closed report.

### M5 — Burndown and Timeline

- [x] Implement the [sprint reporting specification](#sprint-reporting-specification) in Go. Render the chart in SVG with pointer and keyboard inspection, summary metrics, date labels and linked events. Handle planned, empty, untracked and completed sprints.
- [x] Build Timeline with epic and issue bars, sprint rows, a today marker and a date range derived from project data. Bars are read-only in the mockup.
- [x] Add Valkey for shared project configuration and computed reports, with timeouts, failure metrics and PostgreSQL fallback.
- [x] **Accept:** Both golden fixtures below match. Test compound edits, weekends, one-day sprints, overdue and early completion, timezone boundaries and daylight saving. Closing stops actuals at completion. Subsequent changes cannot rewrite history. Cache on, off and interrupted return identical data.

### M6 — Collaboration, Docs and Inbox

- [x] Add threaded comments, reactions, mentions, watchers, worklogs, issue and document links, attachments, notifications and Inbox. Authorize the target of every link and download.
- [x] Implement document tree, templates, rich editor, tables, slash commands, issue chips, version history, restore, page comments and inline discussions.
- [x] Add a page block that lists the current issues of a chosen story or epic, for tracking a release from a document. Store only the parent reference.
- [x] Keep inline comment anchors separate from editable document content. Accept a quote, range/context and comment body, not a replacement document from a viewer. Re-anchor or mark unresolved positions after edits.
- [x] Store uploaded and pasted images as private blobs, not inline data URLs. Validate size and type; serve non-raster content safely. Keep blob I/O outside project write locks.
- [x] **Accept:** A viewer can comment without changing text, moving another person's highlight or invalidating an editor's content version. Restore creates a new document version. Unauthorized users cannot fetch files. Retried comments and worklogs are not duplicated.

### M7 — Administration, transfers and launch

- [x] Implement workspace settings, people, invitations, roles, project details/access, audit log, reset and sign-in policies. Support TOTP and administrator-reviewed company-domain requests. Google sign-in is deferred with the external providers. Protect the last admin and last usable sign-in method.
- [x] Implement Jira CSV preview, validation, collision policy (D8), transactional application and export. Parse before taking write locks. Preserve parent relationships, keys, sprints and points; escape spreadsheet formulas on export.
- [x] **Accept:** Test every endpoint against the permission matrix. Failed imports roll back, new issue numbers exceed imported ones, and historical sprints without events show **No burndown history**.
- [x] **Release gate:** Run accessibility, visual, concurrency and load tests; verify migrations, monitoring and a restore of both PostgreSQL and blobs. Record results before launch.

### M8 — GitHub integration

- [x] Implement GitHub App repository mapping, branches, PRs, checks and configurable status rules. Explain the actual GitHub permission scope and restrict writes to approved operations.
- [x] **Accept (fake GitHub):** Verify signatures, deduplicate deliveries, ignore disabled rules and prevent a branch event from moving already-started work backwards. Automated changes follow the same history rules as manual changes.
- [ ] Try it with a real GitHub App and a test repository. Needs an App and explicit approval.

### M9 — Jira Cloud and Confluence transfers

- [ ] Implement background import/export jobs with mapping, preview, progress, resumable checkpoints and a skipped-item report.
- [ ] **Accept:** Restarting an interrupted transfer cannot duplicate entities. Verify links, permissions and unsupported-content reporting with isolated fixtures before any authorized live integration test.

### M10 — Tool registry

- [x] Define 56 tools in 8 areas with schemas, scopes, risk levels and descriptions in `server/internal/tools`. Map 99 of the 132 OpenAPI operations to tools and list the other 33 with a reason.
- [x] Run every tool through the existing API handlers with the caller's principal, so permissions, private-project checks, validation, locking, history and retries stay in one place. Record `mcp` or `assistant` as the change source.
- [x] Convert Markdown to and from Still rich text without silently losing mentions, issue chips, files or live story blocks.
- [x] **Accept:** Every API operation is mapped or explicitly excluded. Role and private-project checks run through tools. Covered by the registry, coverage, principal and full-tool integration tests in [M10–M13 notes](docs/quality/m10-m13.md#m10).

### M11 — MCP server and personal tokens

- [x] Serve Streamable HTTP at `/mcp` with the official Go SDK. Accept only personal tokens in an `Authorization: Bearer` header, never cookies or query parameters. Allow a missing `Origin` and reject a wrong one.
- [x] Add personal access tokens: hashed, shown once, expiring and revocable, read-only by default. Add admin list and revocation and the workspace maximum lifetime. Record token creation and revocation in the audit log.
- [x] **Accept:** A client can plan a sprint and edit a page, and revoking a token or deactivating its owner blocks the next call. The Go MCP client integration test and token tests cover this against the fake application; Claude Code has also connected, as a connection check only.
- [ ] Use the tools from a real MCP client such as Claude Code.

### M12 — Read-only assistant

- [x] Add the side panel, private conversations, streaming answers with same-origin links, a stop button and context from the current project, issue or page.
- [x] Support Anthropic-compatible and OpenAI-compatible providers, with a connection check that proves streaming and tool use before a model can be enabled.
- [x] Add the company switch, model choice, daily and monthly limits, token lifetime limit, usage view and audit entries. Keep the assistant off when no provider is configured and keep Still working during a provider outage.
- [x] **Accept:** Answers cite issues and pages with same-origin links and conversations stay private. Fake-provider tests cover both formats, read tool rounds, limits, usage and link rendering rules. A real model and browser test are still open.
- [ ] Try a real model provider and key. Run `server/internal/tools/testdata/choices.json` against it; this may cost money.
- [ ] Browser tests for the assistant panel and admin pages.

### M13 — Assistant actions

- [x] Show a server-built card with **Approve** and **Reject** before every write. Keep pending approvals after a refresh and recheck permissions and versions on approval. Confirm high-impact actions one at a time.
- [x] Never run a write tool during generation. Run an approved action once with its stored arguments and action ID as the idempotency key, so retries do not apply a change twice.
- [x] **Accept:** Nothing is written without approval, retries never apply a change twice, and hostile text in an issue or page cannot bypass approval. Covered by the assistant integration, preview and action-card tests. Browser tests for the panel and cards are still open.

### M14 — OAuth for hosted clients

Not planned. It is optional and needs a public HTTPS address. Build it only if a client cannot use a personal token. It would allow OAuth discovery through the path guard, which currently returns 404 for `/.well-known/`.

## Implementation decisions

Implementation defaults chosen on 22 December 2026 for autonomous delivery. D5 storage and D7 external integrations follow the user’s explicit scope. Other defaults can be revised.

| ID | Decision | Recommended starting point | Needed by | Resolution |
|---|---|---|---|---|
| D1 | My work sprint scope and badge | Default unfiltered board of the current/last project, `sprint=all`, including backlog. Count only matching board cards, excluding epics and sub-tasks. The mockup currently keeps the selected sprint and counts more than it shows. | M2; retest M4 | Use the matching card count and include backlog across all sprints on the default board. |
| D2 | Independent sprint assignments | Epics have none; sub-tasks inherit the parent's sprint. Neither contributes directly to reports. | M2 | Inherit the parent sprint. Count only stories, tasks and bugs. |
| D3 | Project visibility and lead authority | Support workspace-visible and private projects. Use a single lead assignment. Do not silently grant delete or settings rights beyond the role policy. | Before M1 | Use the role matrix above and explicit private grants. |
| D4 | New labels and releases | Provide a permission-checked Create action in the picker. | M2 | Allow admins and members to create from the picker. |
| D5 | Hosting, blob storage and email | One container host, S3-compatible storage and SMTP. Confirm upload limit; 25 MB is proposed. | M6 | Docker Compose, private RustFS, 25 MiB per file, local invitation and reset flows. External email deferred. |
| D6 | Workspace model | One workspace per deployment initially. Bind sessions to a workspace and scope all lookups now. No workspace switcher in Release 1. | Before M1 | One workspace, workspace-bound access. |
| D7 | Release boundary | Defer live GitHub, Jira Cloud and Confluence integrations to Release 2. Keep CSV in Release 1. | Before release planning | Keep offline CSV. On 25 December 2026 the owner started M8 (GitHub) ahead of the AI agents that will reuse it. Jira Cloud and Confluence stay deferred. |
| D8 | CSV key collisions | Reject duplicates during preview; do not overwrite or silently renumber existing issues. | M7 | Reject key collisions in preview and recheck on apply. |
| D9 | Completed cards on flow boards | Preserve existing visibility unless a retention window is approved. Opus proposed the most recent 14 days. | M3 | Keep completed cards visible without a time limit. |

## Architecture and API

One Go process serves the static SvelteKit application and `/api/v1` on the same origin. The [local stack](compose.yaml) publishes HTTP on loopback. A deployment for real users needs an HTTPS origin and TLS termination. The navigation fallback applies to application routes and excludes API calls and missing static assets.

| Layer | Release 1 implementation |
|---|---|
| Web | SvelteKit, TypeScript, `adapter-static`, shadcn-svelte, Tailwind CSS, TanStack Query, Tiptap |
| API | Go `net/http`, generated Go and TypeScript types, and a [typed browser client](web/src/lib/api/client.ts) |
| Persistence | PostgreSQL, `pgx`, `sqlc`, `goose` migrations |
| Cache | Optional Valkey via `go-redis` |
| Background work | The [cleanup worker](server/internal/files/cleanup.go) leases due attachment rows with `FOR UPDATE SKIP LOCKED` and retries failed deletions. |
| Files | Private RustFS bucket with access checks on download |
| Local development | Docker Compose for app, PostgreSQL, Valkey and RustFS |

```text
api/openapi.yaml
server/cmd/still/                 serve, migrate, bootstrap, healthcheck
server/internal/                  access, admin, auth, cache, change, issues, projects,
                                  reports, collab, docs, files, inbox, metrics, notify
server/db/{migrations,queries}/
web/src/lib/{api,components,features,state}/
web/src/routes/
web/tests/
mockups/list-view.html            approved visual and interaction reference
compose.yaml
```

### Browser routes and state

- `/` opens the last accessible project’s Board or project onboarding. `/p/[key]` opens Board. Project routes include `/board`, `/board/[boardId]`, `/backlog`, `/issues`, `/timeline`, `/burndown`, `/docs` and `/settings/[section]`.
- Direct routes include `/issue/[key]`, `/docs/[id]`, `/inbox`, `/admin/[section]`, `/account`, `/login` and `/join`. Invitation and reset links use URL fragments on `/invite` and `/reset`. The page consumes the fragment and removes it from the address bar.
- Put filters, sprint, report unit and open issue in the URL. Use symbolic `me` and `open`, not names of people or columns. Keep personal display preferences local and remember the last accessible project per user.
- Refetch after changes and on window focus. Roll back failed optimistic moves. Start without WebSockets; add real-time delivery only if needed.

### API examples

The [OpenAPI contract](api/openapi.yaml) lists all operations. The [permissions matrix](docs/quality/permissions.md) records access expectations. The examples below use the `/api/v1` prefix. Errors use `{code, message, fields?, current?}`.

```text
POST   /auth/login                                       POST /auth/logout
GET    /me                                               GET /projects
POST   /projects                                         GET /projects/{key}
GET    /projects/{key}/issues                            POST /projects/{key}/issues
GET    /projects/{key}/issues/{number}                   GET /boards/{id}/cards
PATCH  /issues/{id}                                      PUT /issues/{id}/body
POST   /issues/{id}/move                                 POST /projects/{key}/issues/bulk
DELETE /issues/{id}                                      POST /delete-batches/{id}/restore
POST   /projects/{key}/columns/{id}/delete               POST /projects/{key}/sprints
POST   /sprints/{id}/start                               POST /sprints/{id}/complete
GET    /sprints/{id}/burndown?unit=points|issues         GET /search?q=...
POST   /docs/{id}/inline-comments                        GET /inbox
GET    /admin/people                                     GET /admin/audit
POST   /projects/{key}/csv/preview                       POST /projects/{key}/csv/apply
```

## Data and consistency rules

### Core records

- **Identity:** `workspaces`, `users`, `memberships`, `role_permissions`, `sessions`, `account_handoffs`, `account_requests`, `project_access`. Store hashed session tokens, workspace ID, user ID and expiry. Scope invitations and project membership to the same workspace.
- **Projects:** `projects` with unique `(workspace_id, key)`, `next_issue_no`, `revision`, visibility and color. `columns` with category, position, color and optional WIP limit. `boards` with kind and scope. Labels and releases are project-scoped.
- **Issues:** Unique `(project_id, number)`, parent, type, title, rich body JSON and version, column, priority, assignee, reporter, sprint, nonnegative points, dates, rank, `done_at`, `deleted_at` and deletion batch. Use composite foreign keys to prevent cross-project references; add matching `UNIQUE(project_id, id)` constraints on referenced tables. Index live issues by sprint/rank, column/rank and assignee.
- History uses `issue_history`, `sprint_baseline`, `sprint_events` and `audit_log`. Since [migration 9](docs/operations/restore.md#issue-history-and-schema-upgrades), `issue_documents` stores immutable body versions. `issue_history_full` reconstructs the before and after documents when needed.
- **Sprints:** `sprints` with state, dates, timezone, non-working days, `started_at`, `baseline_at`, `completed_at`, event sequence and `tracked|untracked` mode. Enforce one active sprint per project with a partial unique index.
- **Collaboration:** `docs`, `doc_versions`, `doc_issue_refs`, `comments`, `comment_anchors`, `reactions`, `attachments`, `issue_links`, `issue_watchers`, `worklogs`, `notifications`. Track rich comment bodies, edit and deletion timestamps.
- PostgreSQL stores retry receipts in `idempotency_keys` and pending cleanup work in `attachments`. Live integration jobs are deferred.

### Authorization and security

- Check membership and resource permissions on every request, including search, exports, issue links and downloads. Hidden resources return 404; a known resource with a forbidden action returns 403.
- Apply the [role and access rules](#access-rules-for-release-1), including explicit private project grants for administrators.
- Still uses Argon2id for passwords and stores session digests in PostgreSQL. Session cookies use `HttpOnly` and `SameSite=Lax`, with `Secure` on HTTPS origins. The [administration guide](docs/operations/administration.md) covers local account recovery and two-step sign-in. Keep credentials, issue bodies and comments out of logs.
- Validate Tiptap nodes, marks, links and attachment references server-side. Use a restrictive CSP. Enforce upload limits and type checks; use random object keys, `nosniff` and attachment disposition for unsafe inline formats.

### Writes, ordering and retries

1. Authenticate, authorize and validate the request. Use an `Idempotency-Key` for retryable writes. Scope keys by workspace and user, and hash the method, target and payload. Recheck access before returning a stored result. A reused key with a different request returns 409.
2. For project writes, resolve the project in the current workspace and authorize the action before locking. Acquire the project row with `FOR NO KEY UPDATE` and recheck permission before reading mutable state. Verify expected values and anchors under the lock. Do not perform remote calls, file transfers or CSV parsing inside it.
3. Use gapped integer ranks in a project-wide order. Renumber under lock when needed. If a known anchor moved out of the target container or was soft-deleted, return 409 and refetch. Return the same 404 for unknown and out-of-project references.
4. Scalar edits carry the previously seen value; rich text carries a body version. Use add/remove operations for labels and watchers. Bulk edits are atomic, initially capped at 200 issues.
5. Commit the mutation, history, sprint events, notifications, queued work, revision increment and retry result together. A replay after a lost response returns the original result without repeating side effects. Never return a record solely because a submitted UUID already exists.
6. Preserve references for soft-deleted records when removing columns or planned sprints. Restore a deletion batch into valid columns; unfinished work from closed sprints returns to the backlog.

### Cache and operations

- Cache only caller-independent configuration and reports. Check access in PostgreSQL first. Compute permissions separately. Never use Valkey as the source of sessions, permissions, history or jobs.
- [Burndown cache keys](server/internal/issues/burndown.go) include workspace, project, revision, sprint, unit, local reporting date, state, date window and change cursor. Results expire after ten minutes. On a miss the server reads the revision and report inputs from one database snapshot. A project change advances the revision.
- The cache has a 50 ms budget and a five-second cooldown after failure. PostgreSQL serves reads during an outage. `/healthz` checks the process. `/readyz` checks PostgreSQL and schema compatibility.
- **Operations** shows request timings, errors, cache failures, pending attachment cleanup and lock waits. Run migrations before serving a new version. Rehearse [coordinated database and file recovery](docs/operations/restore.md). The local stack does not schedule backups.
- Proposed load targets at 10,000 issues/project: p95 reads under 200 ms, writes under 300 ms, uncached burndown under 300 ms. Validate under a documented workload, including a cache outage.

## Sprint reporting specification

**Scope:** Count non-deleted stories, tasks and bugs. Never double-count epics or sub-tasks. Done is a column category, not a status name. Save the sprint timezone and working calendar; use local calendar dates for daily buckets.

1. **Start:** Snapshot issue membership, points and done state. Effective baseline time is the later of the start action and local midnight on the scheduled start date. Fold earlier scheduled changes into the baseline. Lock the start date once effective; do not backdate changes across recorded history.
2. **Track:** Give events a unique `(sprint_id, seq)` and timestamp after locking. For compound edits, removal uses the full old state and addition the full new state. For retained items apply estimate changes before done-state changes. Keep edit and undo as separate events.
3. **Close:** Capture the completion timestamp and stop accepting events before moving open issues. Carry-over must not look like scope removal. Completed reports must never depend on today's issue status or keep advancing with the current date.
4. **Calculate:** One pure Go function returns `totals`, `days[]` and `events[]`. Weight is points (missing = 0) or one issue. Absent items have zero weight. Open weight is zero when done. Starting scope is baseline weight; scope change is the sum of weight deltas; remaining is initial open weight plus open-weight deltas; completed is final scope minus remaining.
5. **Draw:** Plot daily closing remaining as a step line. The guideline starts at initial remaining and declines on working days after day one, staying flat on weekends. If no working days exist, use calendar days. Handle a single-day sprint explicitly. Show the planned end and extend for overruns; stop actuals at today or completion, whichever applies.
6. **Explain:** Show linked changes with running remaining. Use saved keys and titles when issues are deleted. Prefer the active sprint, then the most recently completed one. Distinguish no issues, not started and missing imported history.

### Golden fixture — Sprint 24

Synthetic dates: 14–25 December 2026, evaluated on 22 December. The story-point guideline on 22 December is **12**.

| Unit | Starting scope | Scope change | Completed | Remaining | Daily remaining, 14–22 Dec |
|---|---:|---:|---:|---:|---|
| Story points | 36 | +1 | 6 | 31 | 36, 31, 34, 33, 28, 28, 28, 29, 31 |
| Issues | 9 | +2 | 2 | 9 | 9, 8, 9, 8, 7, 7, 7, 8, 9 |

Test both fixtures and generate random event sequences. After each mutation, the computed remaining work must equal a direct recount at the same point in time.

## Review checklist

Close these findings with implementation and test evidence, not just a design decision. IDs correspond to the independent review.

- [x] **P0-1 · M1:** Workspace-bound access, private projects, one lead authority and permissions tested across users and workspaces.
- [x] **P0-2 · M0–M4:** Fixtures and migrations ordered correctly; no early UI depends on later tables; every eligible write emits the required events.
- [x] **P0-3 · M1 onward:** Scoped retry handling and stale anchors tested. Extend replay coverage to completion, comments and worklogs as they land.
- [x] **P1-1 · M2–M4:** Delete, column reassignment, sprint close and restore preserve references and frozen reports.
- [x] **P1-2 · M4–M7:** Compound events, scheduled-date changes and untracked imports have explicit tests.
- [x] **P1-3 · M6:** Viewer comments cannot change document content or other anchors. Concurrent editor saves remain valid.
- [x] **P1-4 · M1–M7:** Scoped issue lookup, completion timestamps, constraints, cache isolation, outage fallback and private media handling verified.
- [x] **P2-1 · M2/M4:** My work and its badge follow D1 across scoped boards, backlog items, epics, sub-tasks and multiple projects.
- [x] **P2-2 · M2–M7:** Tree pagination, unfiltered WIP counts, preset filters, last project, document-link authorization and CSV collisions tested.

## Source notes

- [Plan Still from the approved interactive mockup](t3-thread://v2/564c89be-c729-4bf8-bd82-df7e5d53a45a/thread:delegated-task:command%3Amcp%3A06e318ee-c94d-41b0-ae3f-055f021b32e8%3Adelegate-task%3A90d467f6-685b-4046-b301-8d8d70cb0354) — Claude Opus 5.6.
- [Review the Still implementation plan](t3-thread://v2/564c89be-c729-4bf8-bd82-df7e5d53a45a/thread:delegated-task:command%3Amcp%3A06e318ee-c94d-41b0-ae3f-055f021b32e8%3Adelegate-task%3A2e9d800d-1737-4c18-bbd8-70464234ee15) — Gemini Neon High.
- [Mockup](mockups/list-view.html) — navigation: `TABS`, `route`, `ACT.mine`; work views: `board`, `backlog`, `timeline`; sprint reporting: `burnScope`, `burnReport`, `burnPlot`, `burndown`; administration: `ADM`, `PRJ`.
