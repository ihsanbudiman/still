<div align="center">
  <img src="web/static/still.svg" width="64" height="64" alt="Still logo" />
  <h1>Still</h1>
  <p><strong>Self-hosted project tracking with coding agents that work your tickets and open pull requests.</strong></p>
  <p>
    <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26" />
    <img src="https://img.shields.io/badge/SvelteKit-2-FF3E00?logo=svelte&logoColor=white" alt="SvelteKit 2" />
    <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
    <img src="https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white" alt="Docker Compose" />
  </p>
</div>

Still is a self-hosted project tracker with coding agents built in. Hand a ticket to an agent, or let agents pick up ready tickets from a board column. Each one works in a throwaway sandbox and opens a draft pull request. A second agent can review the work and send it back before a person looks at it.

The tracker itself is Boards, Backlog, Sprints, Timeline, Burndown, Docs and Inbox, and agents work inside the same permission model. One Go binary serves the SvelteKit frontend and a same-origin JSON API. PostgreSQL stores durable records, RustFS stores private attachments, and Valkey provides an optional cache.

The tracker runs without external accounts. Agents are optional and need three connections: a GitHub App, a sandbox ([OpenSandbox](ops/opensandbox/README.md) on your own server, or the paid InstaBox cloud service) and an AI provider.

**Quick links:** [Screenshots](#screenshots) · [Quick start](#quick-start) · [Coding agents](#coding-agents) · [Features](#features) · [Architecture](#architecture) · [Configuration](#configuration-and-secrets) · [Development](#development-and-testing) · [Operations](#operations-and-backups) · [Repository map](#repository-map)

![Still Board view showing To do, In progress, In review, and Done columns with estimates, due dates, sub-task progress, and assignees](docs/images/board.png)

## Screenshots

| Issue detail                                                                                                                        | Docs with live issue lists                                                                                                          |
| ----------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| [![Issue panel with inline properties, labels, links, and description](docs/images/issue-detail.png)](docs/images/issue-detail.png) | [![Docs page with a live story issue list, task checklist, outline, and linked issues](docs/images/docs.png)](docs/images/docs.png) |
| Inline properties, labels, issue links, sub-tasks, attachments, and discussion.                                                     | Rich pages with headings, checklists, linked issues, and live `/story` blocks.                                                      |

| Burndown                                                                                                                                | Timeline                                                                                                          |
| --------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| [![Sprint burndown chart with remaining work, guideline, and sprint changes table](docs/images/burndown.png)](docs/images/burndown.png) | [![Timeline view with sprint bands and scheduled issue bars](docs/images/timeline.png)](docs/images/timeline.png) |
| Story-point or issue-count burndown, guideline, and daily sprint changes.                                                               | Schedules across sprints, epics, and work items with a live Today line.                                           |

> These are captures of the real application running locally, checked in the **Ardia** browser: board navigation and card opening, the Priority picker and Escape dismissal, Docs live story lists and task items, keyboard burndown inspection, and Timeline. They were taken from an isolated temporary workspace containing fictional demo data. The [interactive prototype](mockups/list-view.html) is a separate design reference with fictional static data.

## Quick start

### Prerequisites

For the containerized application you only need:

- **Docker** with **Docker Compose 2.24.4 or later** (Compose 2.24.4+ is also required by the test override files)
- **Make**
- **OpenSSL**
- Access to container registries on the first build

Go and Node.js do not need to be installed on the host to run `make up`; the Docker build compiles both.

### 1. Clone and start

```sh
git clone https://github.com/ihsanbudiman/still.git
cd still
make up
```

`make up` handles the full local setup:

1. Creates a private `.env` with random credentials if one does not exist.
2. Builds the SvelteKit frontend and Go server into an unprivileged container image.
3. Starts PostgreSQL, Valkey, and RustFS and waits for their health checks.
4. Creates the private `still-files` bucket, refuses to run with a public bucket, and provisions a restricted S3 identity for the app.
5. Runs database migrations and starts the app, waiting for its health check.

Open **[http://127.0.0.1:8787](http://127.0.0.1:8787)**. The port is bound to `127.0.0.1` only. PostgreSQL, Valkey, and RustFS are reachable only on the internal Docker `backend` network and are not published to the host.

### 2. Create the first administrator

On a fresh database, bootstrap the workspace and administrator from a terminal:

```sh
make bootstrap
```

The command prompts for:

- Workspace name
- Administrator name
- Administrator email
- Password (**at least 12 characters**; input is hidden)

Bootstrap succeeds **once** per deployment; a second attempt is refused. Still has **no default accounts, sample projects, or seeded credentials**. Keep the password in your password manager.

After signing in, choose **Create project** or press **C** anywhere in a project to create your first issue. Keep browser and API requests on the **same origin** (`http://127.0.0.1:8787`).

### Everyday local commands

| Command          | Effect                                                                                                  |
| ---------------- | ------------------------------------------------------------------------------------------------------- |
| `make up`        | Rebuilds the app from the current working tree, runs migrations and storage setup, and starts services. |
| `make logs`      | Follows container logs (Ctrl+C stops following without stopping containers).                            |
| `make down`      | Stops the project **while keeping database and file volumes**.                                          |
| `make bootstrap` | Interactive first-time workspace and administrator creation.                                            |

Run `make up` again after changing code to rebuild and restart the app. For non-interactive provisioning scripts, pipe the same four newline-delimited fields (workspace, name, email, password) into `docker compose run --rm -T --no-deps app bootstrap --stdin`.

> **Back up `.env` together with your volumes.** `make up` creates `.env` with mode `0600` and may append newly introduced keys on upgrade, without rotating existing database or storage passwords. Replacing `.env` on an existing deployment breaks access to PostgreSQL and RustFS and invalidates enrolled TOTP authenticators if `STILL_TOTP_KEY` changes. If `.env` is missing while `still` Compose volumes exist, `make up` refuses to generate new credentials over them. Never run `docker compose down -v` unless you intend to delete local data permanently.

## Coding agents

An agent is a profile that an administrator creates: a coding tool (**Claude Code** or **Pi**), a model, instructions, a time limit, a cost limit and the projects it may work in. Agents have no password, cannot sign in and cannot be assignees.

### From ticket to pull request

1. **Start it.** Mention the agent with `@` in a ticket comment, choose **Delegate to agent** from the ticket menu, or turn on auto-pickup.
2. **It works in a sandbox.** Still starts a clean machine with a copy of every repository linked to the project. The agent also gets the project instructions, the ticket, its linked Docs and the state of its blockers.
3. **Follow along.** The **Agent** card on the ticket shows progress, cost, time and limits, with **Stop** next to them. Inbox tells you when an agent finishes, fails or is stopped.
4. **Review the result.** Still opens one draft pull request for each repository that changed and links them on the ticket.

### Auto-pickup and review

Auto-pickup is set per project and is off by default. Turning it on first shows which issues will start and the most they could cost.

- **Pickup:** Agents take tickets from one column in board order, once nothing blocks them. You can limit this to an issue type, epic, assignee, label or the active sprint.
- **Reviewer agent:** A second agent reviews each pull request, then approves it or returns the ticket for rework. After 1–10 rounds (3 by default), the ticket waits for a person.
- **Merging:** Pull requests stay open for a person to merge. **Auto-merge on approval** is a separate setting, and it is off by default.
- **Dependencies:** A ticket waits for its blockers. It can also start from a blocker's unmerged branch, with its pull request stacked on top.

### Staying in control

- **Agents page:** See what is working now, what is up next and why it waits, what needs a person, and spend for today and the last 7 days.
- **Spending:** Each session has a cost and a time limit, and each project can have a daily budget for automatic work.
- **Stopping:** Pause new work, hold a single ticket, or stop every agent in the project or workspace. Auto-pickup pauses itself after repeated failures (3 in a row by default).
- **Concurrency:** Up to 5 issues in flight per project and 3 running sessions per workspace.

### Safety boundaries

- The sandbox never receives GitHub credentials. Still takes the changed files out and opens the pull request itself.
- The sandbox sees a placeholder instead of the AI provider key. Its network access is limited to an allowlist that includes the AI provider and package registries.
- Still never publishes agent changes to `.github/workflows` or `.github/actions`.
- Machines are deleted after the session, and at most 24 hours after they start.
- The AI provider receives the ticket and the code the agent reads. Ticket text can try to instruct an agent, so protect your important branches.

> **Status:** in review. Agents and GitHub are tested against local fakes, and some InstaBox and Coralbricks steps have been tried live. A complete run with a real GitHub App has not. Start with a test repository and a low cost limit. Agents finish in one pass and cannot pause to ask a question yet.

See the [Agents guide](docs/operations/agents.md) for setup, model providers, limits and troubleshooting.

## Features

### Issues, boards, and personal work

- **Hierarchy and fields:** Epics, stories, tasks, bugs, and sub-tasks with type, status/column, priority, assignee, reporter, points, start/due dates, release, labels, parent, flag, and rich-text description.
- **Board and My work:** Board is the first and default project view. **My work** shows the current user's open cards across all sprints, including the backlog. Filtering or revealing more cards does not change saved order.
- **Custom boards and grouping:** Administrators can create shared flow or scoped boards (by epic, assignee, label, or issue type), switch boards from the board name, and group rows by epic or assignee.
- **Columns and WIP limits:** Administrators can reorder columns by dragging headings or using their menus. WIP limits count cards in scope, including cards hidden by personal filters, and warn without blocking moves. Column deletions show affected counts and keep destinations consistent for restored issues.
- **All issues and bulk edits:** A hierarchical list with ancestor context for matching children. Select up to **200** visible issues for an atomic bulk edit—if any item fails, the entire update rolls back. Issue and document search is available from **Search** (`⌘K` / `Ctrl+K`).
- **Issue panel and full view:** Edit properties inline, add sub-tasks, manage directional links (including changing a link's relationship type), link pages, attach files, log time, and discuss. Concurrent edits surface a conflict so you can read current values before reapplying a draft. Deletion includes descendants; **Undo** restores that deletion batch in the current signed-in page session.
- **Labels and releases:** Create labels and releases from issue controls. Unused labels can be deleted; labels still referenced by issues or boards are protected.

### Keyboard-first workflow

| Key         | Action                                                                  |
| ----------- | ----------------------------------------------------------------------- |
| `C`         | Create an issue (`Cmd+Enter` or `Ctrl+Enter` submits from the composer) |
| `?`         | Open the shortcuts reference                                            |
| `/`         | Focus filter / search within the current view                           |
| `J` / `K`   | Move to the next or previous issue                                      |
| `Enter`     | Open the focused issue                                                  |
| `Esc`       | Close a picker, menu, or dialog (topmost layer first)                   |
| `M`         | Move a focused card, or focus the comment editor on an open issue       |
| `Shift+F10` | Open card actions                                                       |
| `X`         | Select a focused issue in **All issues**                                |

Menus, selects, date pickers, dialogs, and chart points support keyboard operation and return focus to their trigger on dismissal. High-contrast (`forced-colors`) mode preserves visible system outlines. See the [Design System](docs/design-system.md) and [UI parity notes](docs/quality/ui-parity.md) for tokens, primitives, and focus rules.

### Sprints, burndown, and timeline

1. **Plan in Backlog:** Create a sprint with dates, time zone, non-working days, and a goal. Drag cards into it or use **Move** to choose sprint and position.
2. **Start:** A project can have one active sprint at a time. Starting reviews the initial scope and locks the sprint's time zone and non-working days.
3. **Read Burndown:** Measure by **Story points** or **Issues** (unfinished stories, tasks, and bugs; epics and sub-tasks are not double-counted). Compare **Remaining** against the dashed **Guideline** on working days (falling back to calendar days when needed). Use arrow keys, Home, and End to inspect dates, expand **Daily values**, and review **Sprint changes**. Unestimated open stories count as 0 points and 1 issue. Sprints imported without event history show **No burndown history**.
4. **Complete:** **Complete sprint** is available from both Backlog and active-sprint views and shows the same confirmation. Completion freezes the report before moving unfinished cards to the backlog or a planned sprint and **cannot be undone**. Scheduled sprints cannot be closed early.

**Timeline** lays out sprints and dated issues across a scrollable calendar. Use **Today** to recenter, and open an issue to edit its dates (timeline bars themselves are read-only).

### Docs, collaboration, and attachments

- **Pages and blocks:** Create blank pages or start from templates, nest pages in a tree, and use `/` block commands. Docs supports rich text, lists, task lists, tables, headings, code blocks, blockquotes, dividers, authenticated images, and private file blocks.
- **Live story blocks:** Type `/story` and choose a story or epic to embed its current child issues and statuses. Only the parent reference is stored, so the block stays current as work changes.
- **Mentions and issue references:** Type `@` to mention a teammate and `#` to reference project issues as status-aware chips. Press **Ctrl+S** or **⌘S** to save.
- **Version history and restore:** Revisions preserve page history and provenance. Restoring an older revision publishes a new version rather than rewriting history.
- **Inline discussions:** Highlight saved text and press **Ctrl+Alt+M** or **⌘+Option+M** to comment on a passage. Anchors live separately from editable document content; after edits Still re-locates a passage only when its quote and context identify it clearly. Ambiguous or missing passages keep their original quote and can be inspected with **Show passage** or marked resolved. Viewers can comment without changing document text or version numbers.
- **Threads and Inbox:** Reply to comments, add reactions, copy links to discussions, and **Watch** issues or pages. **Inbox** collects updates for projects you can access with **Unread** filtering, mark-read controls, and **Undo** for dismissals. Opening an Inbox item marks it read.
- **Time tracking:** Log durations such as `2h 30m`, a bare number of hours, or a day (8 hours). Time estimates and worklogs are independent of story points. Durations and issue links can be edited in place.

#### Attachments and file safety

Save the page or issue before attaching files. Each upload accepts **one file up to 25 MiB** with a safe filename of up to 240 characters. Leading dots, leading or trailing whitespace, non-printable characters, and `<`, `>`, `:`, `"`, `/`, `\`, `|`, `?`, or `*` in the name are rejected.

- **Images:** Only fully validated PNG and JPEG files (with safe, bounded dimensions) are marked as images and eligible for inline display, including pasted images in the editor. All image responses enforce `nosniff` and strict content security policy.
- **PDF and text:** Valid `.pdf` and UTF-8 `.txt` files with matching media types keep their media type and download as attachments.
- **Other files:** Other non-empty files are stored and served strictly as **inert `application/octet-stream` downloads** with `Content-Disposition: attachment` and `nosniff`—never rendered inline.
- **Private and permission-checked:** Objects live in a private RustFS bucket. The app stores no public URLs: every download verifies the file's digest and re-checks current project access, live references, and membership.
- **Reference protection and cleanup:** Files still referenced by a live issue, page version, or comment cannot be deleted. Abandoned staged uploads and pending removals are cleaned up by the app.

### Administration, security, and CSV transfer

- **Access and roles:** Invite people, manage workspace roles, approve or hand off access, set workspace time zone, and control private project access in **Project settings**.
- **Two-step sign-in:** Users can enroll a TOTP authenticator in **Account security** and save recovery codes. Administrators can require two-step sign-in for the workspace. Read the [administration guide](docs/operations/administration.md) before enforcing mandatory enrollment.
- **Visibility and operations:** Review workspace audit/activity and **Operations** metrics for request timings, connection waits, cache errors, and attachment cleanup.
- **Offline CSV import and export:** Administrators can import an offline Jira CSV after reviewing field mappings and validation messages. Members and administrators can export matching issues from **All issues**. See the [CSV guide and example](docs/operations/csv.md).

### GitHub

- **Code on issues:** Connect a GitHub App to see branches, pull requests and checks on each issue, and create a branch from an issue. Put the issue key in a branch name or pull request title to link it.
- **Draft pull requests:** Coding agents use the same GitHub App and linked repositories.
- **Automatic moves:** Each project can move issues when a branch is created or a pull request is opened, merged or closed. Rules are off by default. Works with or without webhooks. See the [GitHub guide](docs/operations/github.md).

### AI assistant and MCP

- **AI assistant:** Off by default. An administrator tests and enables an allowed model, then sets limits for messages per person per day, tokens per month and token lifetime. Answers stream in a side panel, and every change waits for **Approve** or **Reject**. Conversations are private. See the [AI assistant and MCP guide](docs/operations/ai-and-mcp.md).
- **MCP server:** Connect Claude Code or another MCP client to `/mcp` with a personal access token. Clients use the same tools and API permissions as the person. New tokens are read-only by default, expire and can be revoked. See the [AI assistant and MCP guide](docs/operations/ai-and-mcp.md).

## Architecture

```mermaid
flowchart LR
    Browser["Browser"] -->|"HTTP · 127.0.0.1:8787"| App["Still binary<br/>SvelteKit build + /api/v1"]
    App -->|"SQL / pgx"| DB[("PostgreSQL 17<br/>durable records")]
    App -->|"optional cache"| Cache[("Valkey 8<br/>disposable cache")]
    App -->|"S3 API"| S3[("RustFS<br/>private objects")]
    App -.->|"optional: agents"| Sandbox["Sandbox<br/>throwaway machines"]
    App -.->|"optional: branches, pull requests"| GitHub["GitHub"]
    Sandbox -.->|"allowlisted"| AI["AI provider"]
```

Dashed lines are optional connections.

| Layer                            | Details                                                                                                                                                                                                                           |
| -------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Server**                       | Go 1.26, standard `net/http`, pgx/v5, Goose migrations, oapi-codegen types, AWS SDK for Go v2, go-redis                                                                                                                           |
| **Web client**                   | Svelte 5, SvelteKit 2 (static build), TypeScript, Tailwind CSS 4, Bits UI, Tiptap 3, TanStack Query, locally bundled Geist fonts                                                                                                  |
| **Data and storage**             | PostgreSQL 17 for durable state; Valkey 8 as an optional, disposable cache (`--save ""`, append-only off); RustFS (S3-compatible) for private objects                                                                             |
| **Network boundary**             | App joins `default` and `backend` networks and publishes `127.0.0.1:8787:8080`. Database, cache, and storage sit only on the internal `backend` network.                                                                          |
| **Container hardening**          | `FROM scratch`, non-root UID `65532`, read-only root filesystem, bounded `noexec`/`nosuid`/`nodev` tmpfs at `/tmp`, `cap_drop: [ALL]`, and `no-new-privileges`                                                                    |
| **Availability and consistency** | Idempotency keys on mutations, revision/version preconditions on concurrent edits, project-locked write transactions, and S3 digests verified before download. Valkey is not required by the app health check or readiness check. |

## Configuration and secrets

`.env` is created automatically on first `make up` (see [`.env.example`](.env.example)). Keep it private and store it with your deployment backups.

| Variable                                            | Purpose                                                                                                                           |
| --------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| `STILL_POSTGRES_PASSWORD`                           | PostgreSQL cluster administrator password (used by initialization/health administration; the app never connects as superuser)     |
| `STILL_DB_PASSWORD`                                 | Password for the restricted `still` application database role                                                                     |
| `STILL_S3_ACCESS_KEY` / `STILL_S3_SECRET_KEY`       | RustFS administrator credentials, used only for storage provisioning and bucket setup                                             |
| `STILL_FILES_ACCESS_KEY` / `STILL_FILES_SECRET_KEY` | Application S3 identity restricted to get/put/delete on `still-files/attachments/*`                                               |
| `STILL_TOTP_KEY`                                    | Independent 32-byte hex key that encrypts TOTP secrets and saved AI, GitHub and sandbox credentials; losing it breaks all of them |
| `STILL_AGENT_RUNNER`                                | Optional. Empty runs agents once a sandbox is connected; `off` turns them off on this server                                      |
| `AGENT_MCP_ORIGIN`                                  | Optional. Address where sandboxes reach `/mcp`; an `https://` `APP_ORIGIN` is used automatically                                  |

In `compose.yaml`, `APP_ORIGIN` defaults to `http://127.0.0.1:8787` and `HTTP_ADDR` is `:8080` inside the container.

### Production notes

The default local stack uses plain HTTP on loopback and is intended for development and evaluation. For real users, put Still behind **TLS** at a trusted reverse proxy with a matching `APP_ORIGIN`, manage secrets independently, and protect database/object backups. Keep local `.env` files out of version control. Still's application image, Compose policy, and recovery tooling are designed to support that setup; you are responsible for the external TLS and backup infrastructure.

## Operations and backups

- **Day-to-day administration:** [Administration guide](docs/operations/administration.md) covers roles, two-step sign-in policy, and account recovery safeguards.
- **GitHub:** [GitHub guide](docs/operations/github.md) covers the App, permissions, rules, webhooks and troubleshooting.
- **Coding agents:** [Agents guide](docs/operations/agents.md) covers agent profiles, delegation, auto-pickup, reviews, sandboxes (InstaBox or your own [OpenSandbox](ops/opensandbox/README.md) server), limits, safety boundaries and runner modes.
- **CSV workflows:** [CSV guide](docs/operations/csv.md) documents mappings, validation, and export behavior.
- **Backups and point-in-time recovery:** Follow the [restore runbook](docs/operations/restore.md) for coordinated PostgreSQL and RustFS recovery and an empty cache after restore.
- **Development limitation:** The local Compose stack **does not schedule backups**. Valkey is disposable and must never be treated as a source of truth.

## Development and testing

Host toolchains are needed only when running code generation, checks, or tests outside Docker:

- **Go 1.26** (module declares Go `1.26.0`)
- **Node.js `^22.12.0`** (within Node 22) and npm
- **Docker Compose 2.24.4+**, `curl`, `make`, and `openssl`

### Install dependencies and run checks

```sh
npm --prefix web ci --no-audit --no-fund
make browsers
make generate
make check
make test
```

- `make generate` regenerates Go OpenAPI types from `api/openapi.yaml`, TypeScript API types, and `sqlc` database code.
- `make browsers` installs the lockfile-matching Chromium build into the ignored project-local `.browsers/` directory (override with `PLAYWRIGHT_BROWSERS_PATH`).
- `make check` verifies `gofmt`, runs `go vet` and a `CGO_ENABLED=0` server build, checks Prettier formatting, runs Svelte/TypeScript checks (`svelte-check` and `tsc --noEmit`), and builds the production web bundle including `build/200.html`.
- `make test` runs `go test ./...` and Vitest unit tests. For the full Go integration suite against a fresh disposable PostgreSQL instance, run `sh ci/test-go.sh`.

### Integration and browser suites

All stack-level runners create **isolated, randomly named Compose projects** with fresh synthetic credentials and tear down only what they created. Your normal `still` project and its data stay untouched.

| Command                  | Coverage                                                                                                                                      |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `make e2e`               | Session-continuity suite and remaining Playwright suite in two sequential disposable stacks (keeps sign-in traffic within normal rate limits) |
| `make test-cache`        | Disposable Valkey cache warm-up, revision invalidation, outage, PostgreSQL fallback, and recovery                                             |
| `make test-dependencies` | Valkey and RustFS outages and recovery, committed-upload retries, metadata availability, and startup cleanup                                  |
| `make test-policy`       | Mandatory two-step enrollment policy on a separate temporary workspace                                                                        |
| `make test-restore`      | Point-in-time PostgreSQL recovery on loopback port `18793` with matching private files and an empty cache                                     |
| `make test-scale`        | Optional 10,000-issue workload (API percentiles, burndown units, document history/upgrade costs, browser navigation)                          |

Pass extra Playwright flags to `make e2e` via the script form:

```sh
# List reporter for a focused run
sh ci/verify-stack.sh --focused tests/board-resilience.spec.ts --reporter=list

# Full suite with list reporter (continuity cases still run in their own stack)
sh ci/verify-stack.sh --suite --reporter=list

# WebKit or Firefox in a pinned, non-root Playwright container (needs web/node_modules)
STILL_BROWSER=webkit STILL_DOCKER_BROWSER=1 make e2e
STILL_BROWSER=firefox STILL_DOCKER_BROWSER=1 make e2e
```

The Docker browser option shares the disposable test app's loopback network and does not require host browser downloads. By default, local browser reports and traces go under `web/` (`web/playwright-report/`, `web/test-results/`). They contain only synthetic data but may include test credentials and signed-in sessions—keep them private and never publish them.

### Full CI script

Run [the CI script](ci/check.sh) on a clean checkout with the host toolchains above and a running Docker daemon:

```sh
sh ci/check.sh
```

It checks that generated files match the checkout, verifies formatting and types, runs tests with Go race detection, builds the stack, and runs browser suites in disposable Compose projects. By default it uses loopback port `18787`; set `STILL_TEST_PORT` to choose another port.

To reduce host load on a shared machine, run it by itself with bounded compiler/test parallelism and lower scheduling priority:

```sh
GOMAXPROCS=1 GOFLAGS=-p=1 VITEST_MAX_WORKERS=1 \
  RAYON_NUM_THREADS=1 UV_THREADPOOL_SIZE=1 npm_config_jobs=1 \
  nice -n 15 sh ci/check.sh
```

## Documentation and reference

- [Implementation plan and milestone scope](IMPLEMENTATION_PLAN.md) — milestones and their status (GitHub is in review; Jira Cloud and Confluence transfers are **deferred**, so transfers use offline CSV)
- [Design System](docs/design-system.md) — tokens, CSS primitives, and reusable Svelte components matched to the mockup
- [UI parity notes](docs/quality/ui-parity.md) — visual, focus, accessibility, and interaction checks against the mockup
- [Quality record](docs/quality/README.md) — milestone gates, verification evidence, retests, and known limitations
- [Permissions model](docs/quality/permissions.md) — authorization and permission checks
- [Interactive prototype](mockups/list-view.html) — static HTML design reference with fictional data

## Repository map

| Path                                                       | Purpose                                                                                           |
| ---------------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| [`server/`](server/)                                       | Go HTTP server, OpenAPI handlers, domain packages, SQL migrations, and tests                      |
| [`web/`](web/)                                             | SvelteKit frontend, TypeScript, Tiptap editor, Vitest unit tests, and Playwright suites           |
| [`web/src/lib/design-system/`](web/src/lib/design-system/) | Design tokens, CSS primitives, and shared accessible Svelte controls                              |
| [`api/`](api/)                                             | `openapi.yaml` specification and Go/TypeScript/`sqlc` generation scripts                          |
| [`mockups/`](mockups/)                                     | Interactive HTML design reference (`list-view.html`)                                              |
| [`compose.yaml`](compose.yaml)                             | Local services, internal networking, health checks, hardening, and persistent volumes             |
| [`ops/`](ops/)                                             | Local lifecycle script (`local.sh`), `.env` generator, database init, and S3 policy setup         |
| [`ci/`](ci/)                                               | Isolated Compose overrides, synthetic fixtures, integration runners, restore tests, and CI checks |
| [`docs/`](docs/)                                           | Administration, CSV, restore, design-system, quality, and UI parity documentation                 |
| [`Dockerfile`](Dockerfile)                                 | Multi-stage Node/Go build producing the minimal non-root runtime image                            |
| [`Makefile`](Makefile)                                     | Local lifecycle, generation, check, and test entry points                                         |
