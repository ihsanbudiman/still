# Agents

Agent profiles let workspace administrators create coding agents that people can hand tickets to. Each delegation opens one session on a throwaway machine and ends in a draft pull request, or one for each repository it changed, for a person to review. The machines come from a sandbox that an administrator connects in Still: [InstaBox](https://instabox.sh), a paid cloud service, or [OpenSandbox](https://github.com/opensandbox-group/OpenSandbox) on your own server. No server setting is needed.

## How it works

- An administrator creates an agent profile. People with write access to a project delegate a ticket to an allowed agent.
- An agent is a workspace account without an email, password or sign-in. It cannot be an assignee, project lead or administrator.
- The ticket's **Assignee** stays as it is. Delegation is recorded separately on the ticket.
- Viewers can read delegation progress but cannot delegate, reply or stop a session.
- A ticket can have only one unfinished session (`queued`, `working` or `needs_reply`) at a time. A second delegation returns a conflict until the first session finishes or is stopped.
- A paused agent accepts no new work.
- Editing a profile affects new sessions only. Each session keeps a copy of the profile settings it started with.
- Removing an agent stops its unfinished sessions, removes its project access and keeps past sessions and history on tickets.
- Members can see session progress and who delegated it. A profile's instructions, key names and saved keys stay with administrators. [Project instructions](#project-instructions) are for everyone on the project.

## Admin setup

1. **Connect a sandbox.** In **Workspace settings → Agents → Sandbox**, choose [InstaBox or OpenSandbox](#sandboxes), fill in the form, choose **Test connection** and save. One sandbox is active at a time.
2. **Changing the sandbox.** Still encrypts the sandbox's API key with `STILL_TOTP_KEY` and never shows it again. **Edit** changes the settings, the key or the service; **Disconnect** clears them, and new work cannot start until an administrator connects a sandbox again. Switching, replacing the key or disconnecting is refused with a `409 agent_machines_active` conflict while a machine may still exist: sessions with a saved machine (for at most 25 hours), or a create-in-flight marker that may still produce a machine (a lost create response, a queued session backing off before retrying, a failed attempt, or a lost machine Still could not delete, until the sweep confirms no machine exists, with a 25-hour fallback). A session stopped while it was only waiting for room (the sandbox refused the create, so no machine exists) does not hold the key. Stop or finish sessions and let cleanup finish first. Replacing the key, and leaving an OpenSandbox server, is also allowed 10 minutes after an ended session with a lost create, or after three failed deletions; you can always remove or replace a key Still cannot decrypt.
3. **Add the AI provider keys.** With **OpenSandbox**, save each key with its provider under **Model providers**; agents need nothing else. With **InstaBox**, save provider API keys directly in InstaBox as Org Secrets. Use names with letters, numbers and underscores, not hyphens, such as `CALVIN_KEY`; InstaBox exposes each secret under that environment-variable name, and the agent profile's key name is that same environment-variable name. Each agent profile stores only the secret name, so Still does not need the provider key. InstaBox injects the real key through its proxy and the machine sees only a placeholder. If the placeholder is not ready when the machine starts, the runner briefly retries. Org Secrets must be enabled for the InstaBox account; Still turns off the key owner's personal Vault on each machine.

   Allow each Org Secret only for the host of its provider's base URL, for example `CORALBRICKS_KEY` for `inference.coralbricks.ai`. The agent's page shows that host under **Model providers**.

4. **Connect GitHub and link repositories.** In **Workspace settings → GitHub**, connect a GitHub App with these repository permissions:
   - **Contents: Read and write** — read code and create branches.
   - **Pull requests: Read and write** — show pull requests and open draft pull requests for delegated agents.
   - **Checks: Read-only**, **Commit statuses: Read-only** and **Metadata: Read-only**.
     Link each repository the agents may use to its project. Agents use the same GitHub connection. See the [GitHub guide](github.md).
5. **Allow projects on the profile.** Choose the projects the agent may work in. Only those projects are offered when someone delegates a ticket.

## Sandboxes

|                   | InstaBox                                            | OpenSandbox                                                             |
| ----------------- | --------------------------------------------------- | ----------------------------------------------------------------------- |
| What it is        | A paid cloud service                                | Open-source software on your own server                                 |
| What you enter    | An API key (`ibk_...`)                              | Server URL, API key, container image, CPUs and memory                   |
| AI keys           | In InstaBox, as Org Secrets that agents name        | In Still, with each model provider                                      |
| How a key is used | InstaBox's proxy adds it on the way to the provider | OpenSandbox's Credential Vault adds it on the way to the provider       |
| Coding tools      | InstaBox's template has them                        | Pi is installed if the image lacks it; Claude Code must be in the image |

- **InstaBox** needs a key with the `machines:read`, `machines:write` and `machines:delete` scopes.
- **OpenSandbox** needs a server with `mode = "dns+nft"` under `[egress]`. [OpenSandbox for Still](../../ops/opensandbox/README.md) has an example configuration, an image and steps for a computer and a server. Plain `http://` is accepted only for private addresses and names. The defaults are `node:22-bookworm`, 4 CPUs and 8192 MiB. The API key may stay empty only if the server runs without authentication.

**Test connection** asks the service whether it accepts what the form has now, before or after saving. It starts no machine and saves nothing. For OpenSandbox, the strict mode shows only when the first machine starts.

Switching affects new sessions. A session that is waiting uses the sandbox that is active when it starts.

## Create an agent profile

Open **Workspace settings → Agents** and choose **New agent**.

- **Name and avatar** — shown in the delegate picker, sessions and audit entries.
- **Coding tool** — Claude Code, Pi or OpenCode.
- **Provider and model** — any provider under **Model providers** and one of its models. Changing the provider selects one of its models; nothing else changes. Claude Code needs a provider at `api.anthropic.com` and accepts any Claude model name. If the provider or model is missing, add it from the same dialog; what you typed stays.
- **InstaBox key name** — only for InstaBox. With OpenSandbox connected, the dialog shows instead whether the provider has a saved API key. The Org Secret name, not the key itself. Use letters, numbers and underscores, and do not start with a number, such as `CALVIN_KEY`. Hyphens are not supported by InstaBox. Allow the Org Secret for the host of the provider's base URL.
- **Instructions** — up to 10,000 characters.
- **Time limit** — 1–1440 minutes per session.
- **Cost limit** — $0.01–$1,000 per session.
- **Allowed projects** — the projects this agent may work in.

**Test** checks the tool, the AI key, the sandbox connection, GitHub and a linked repository without opening a session or spending anything. With InstaBox it needs a key name; with OpenSandbox it asks the server and needs a saved API key on the provider. **Pause** stops the agent accepting new work; **Resume** allows it again. **Remove** stops unfinished sessions and keeps history.

## Model providers

Still is not tied to an AI company. A provider is a base URL, the protocol it speaks and the models agents may use there with their prices. Workspaces start with Anthropic, Coralbricks and Fireworks, and administrators can change, remove or add any of them in **Workspace settings → Agents → Model providers**.

- **Protocol** — OpenAI-compatible (`/chat/completions`) or Anthropic-compatible (`/v1/messages`). Most services and gateways, such as OpenRouter, LiteLLM or vLLM, offer the first.
- **Base URL** — a public `https://` address without a port, query or credentials. The dialog shows the address the agent will call. The machine can reach only this host and the package registries. It must have a public host name. GitHub and Google Storage hosts are refused because of the [safety boundaries](#safety-boundaries).
- **API key** — optional. Sandboxes with a Credential Vault, such as OpenSandbox, use it; with InstaBox the key stays in Org Secrets. Still encrypts it with `STILL_TOTP_KEY` and never shows it again. Leave the field blank to keep the saved key, or choose **Remove saved key**. The key is only ever sent to the host of the base URL, so moving a provider to another host needs the key again.
- **Bearer token** — for Anthropic-compatible services that expect `Authorization: Bearer` as well as `x-api-key`.
- **Models** — the exact name the provider uses, and its price in US dollars per million tokens. Input and output prices must be above zero, because the cost limit adds them up. For a free or self-hosted model, enter a small nominal price. Without a cache price, Still counts cached tokens at the input price. Context and output size are optional. Turn on **Thinks** only if the model accepts a thinking level.

Still sends exactly the model name that is entered, and never another model. Prices change, so check the ready-made ones against the provider's price list. Prices that rise with the length of the prompt are not supported, so enter the higher one.

A provider's ID comes from its name and never changes, so it can be renamed. A change that would leave a working agent without its provider or model, and removing a provider that an agent uses, is refused until that agent uses something else. A session keeps the address and prices it started with.

Claude Code always calls `api.anthropic.com` with its own prices. To use Claude through another service, choose Pi.

## Project instructions

**Project settings → Agents** (`/p/KEY/settings/agents`) holds what every agent should know about a project. Everyone who can open the project can read it. Members and administrators can edit it, in the browser only: the AI assistant, MCP clients and tokens can neither read nor change it.

- **Project instructions** — up to 10,000 characters: the architecture, how to run the tests, how the repositories work together. Do not put secrets here.
- **What this repo is for** — one line of up to 500 characters for each linked repository. It belongs to the link, so unlinking a repository from the project removes it.

The page also shows the folder in which agents find each repository. Agents get the text in this order: the profile's instructions, the project instructions, the repositories with their descriptions, the ticket, and the additional instructions for the run. A session keeps the project instructions from the moment it was delegated, and the repositories and descriptions from the moment its machine was requested.

If two people edit the page at once, the second one is told and can load the latest text or keep their own. The activity log records that the settings changed and how long the instructions are, not what they say.

## Several repositories

An agent gets every repository that is linked to the project and that GitHub currently offers, on one machine.

- **One repository** is the agent's working directory itself.
- **Several repositories** each have a folder named after the repository, such as `still/`. Where two repositories have the same name, the folder includes the owner, such as `acme--api/`. Characters that are not safe in a folder name become `-`.
- Still opens one draft pull request for each repository that changed and leaves the others alone. The ticket shows all of them.
- All repositories start from the commit that their base branch had when the session began, also when Still has to try again to get a machine.
- If any repository has a change that Still does not accept, it opens no pull request at all.
- If GitHub refuses a pull request after others are open, the session fails and names the repository and the pull requests that are open. Close them, or finish the work by hand, before you delegate the ticket again: a new session opens new ones.
- On a rework session, repositories that already have an open pull request from an earlier session keep that pull request even when the rework only edits another repository, so the next review sees every open pull request. A worker that changes no files on a branch that already has an open pull request finishes cleanly instead of failing, and a review of a branch whose pull request was already merged finishes as approved without starting a machine.

## Delegate from a ticket

Members and administrators with write access to the project can delegate a ticket to an agent allowed in that project; Viewers cannot. Still checks that the agent is allowed in the project and not paused, stores a copy of the profile settings, and creates a `queued` session. The assignee does not change.

There are two ways to start an agent yourself. An agent can also [start by itself](#auto-pickup).

- **From a comment,** type `@` and choose an agent. Posting a new comment or reply on a ticket starts the agent and passes the rest of the comment as its instructions (up to 5,000 characters). If that agent is waiting for an answer, the comment becomes the reply and the session continues. Editing a comment never starts an agent, and only the first agent mentioned in a comment starts.
- **From the issue list,** open the `…` menu of a ticket and choose **Delegate to agent**, optionally adding **Additional instructions** (up to 5,000 characters).

Additional instructions apply to that session only, and the agent gets them after the profile's instructions and with the ticket. Everyone who can read the ticket can read them.

Starting an agent from a comment needs the same permission as delegating. The comment is always posted; if the agent could not start, for example because it is paused or a session is already running, Still says why below the comment. Agents cannot be mentioned in Docs or descriptions. Comments posted by the assistant, MCP clients or tools never start an agent.

Once a ticket has an agent session, a collapsible **Agent** card appears on the ticket. Active runs open automatically to show live progress, questions and controls; finished runs collapse into a compact summary bar with status, usage and pull request links, and expand on click to show the result, metadata and earlier steps. Watchers, the issue assignee and the person who delegated receive Inbox alerts for agent questions, results and failures. People can reply or stop the session from the ticket.

## Auto-pickup

With auto-pickup, agents start by themselves on tickets in a watched workflow column as soon as nothing blocks them. It can move tickets through a review loop and optionally merge approved pull requests. Project managers and administrators configure it for each project under **Project settings → Agents → Auto-pickup**; it is off until someone turns it on. Enabling it, or turning on auto-merge, shows a preview first with the issues that will start and the maximum potential spend.

- **Agent** — one of the agents allowed in the project. While it is paused, nothing starts.
- **Pickup column** — any column that does not mean done. Tickets start in their board order.
- **Workflow columns** — optional in-progress, review and done columns. Issues move to the in-progress column when picked up and back there when a reviewer requests changes. Once a worker opens a pull request they move to the review column; when the reviewer approves they move to the done column.
- **Reviewer agent** — optional. Reviews pull requests in the review column and either requests changes (sending the issue back for rework) or approves it. Requires in-progress, review and done columns.
- **Max review rounds** — 1–10 automatic review cycles on one issue before rework stops and the issue needs a person. At the limit the ticket offers **Run another rework round** instead of re-reviewing unchanged code.
- **Auto-merge on approval** — when on, approved pull requests are marked ready and merged on GitHub before the issue moves to done. When off, pull requests stay open and dependent tasks stack on them. If a merge fails because required checks or branch protection are still pending, the approval is kept as **Merge failed** so a person can click **Retry merge** later without paying for another review. A real merge conflict gets one automatic rework round per cycle; after that it stays **Merge failed** for a person.
- **Sessions at a time** — 1–5 project slots, counted as **issues in flight**: an issue holds its slot until it is merged or needs a person. Held, flagged, blocked, failed/stopped, and paused-agent issues hold no slot. Auto-pickup waits while this many issues are in flight, including those people started. Workspace slots are shared fairly across projects.
- **When a blocker is resolved** — a ticket waits for every ticket that blocks it.
  - **In a done column** (recommended): the agent starts from the base branch.
  - **Agent session is done**: a blocker also counts when its latest agent session is `done`, before its pull request is merged. If exactly one blocker has unmerged work in a repository, the agent starts from that branch, and its draft pull request targets it. If several do, the agent starts from the base branch, and both the agent and the ticket are told which work is missing. This choice also decides where sessions that people start on blocked tickets begin.
- **Blocked tickets recover automatically.** A worker that reports `BLOCKED:` records the named ticket keys and returns the card to pickup. When all of those tickets resolve, the ticket restarts automatically, capped at two automatic restarts per cycle; unknown keys or dependency cycles stay surfaced for a person.
- **Lane priority.** Every queue and claim uses the same order: **review → rework → a person's retry → fresh work**. A review waiting for a machine is never overtaken by a fresh worker.
- **Server-owned next action.** Still computes the single next action for every session and issue (`Start review`, `Send to review`, `Retry merge`, `Start rework`, `Retry`, `Retry review`, `Run anyway`, `Stop`, or **Resume and retry** while paused) and the UI only renders its label and disabled reason. Retrying always acts on the latest non-cancelled session; Done issues cannot be retried; **Retry merge** merges on GitHub with no sandbox machine. When auto-pickup is paused, **Resume and retry** clears the pause and runs the action atomically.
- **Manual runs join review when dragged.** A worker session that a person or comment started can be dragged to **In review** and then reviewed like automatic work.

### Safety controls

- **Pause (drain)** pauses new automatic starts but lets running sessions finish. **Resume** clears a manual, failure or budget pause.
- **Turn off** cancels unstarted queued automatic sessions. Running sessions keep going unless stopped separately.
- **Stop agents… / Emergency stop** pauses starts and stops sessions immediately. You can stop automatic sessions only or all agents in the project (or workspace). Stopping ends machines but cannot undo commits, comments or merges already sent to GitHub.
- **Per-issue Hold** blocks automatic pickup on one issue without changing its column. **Flagged** issues are also skipped. Release the hold or remove the flag to let auto-pickup resume.
- **Circuit breaker** pauses auto-pickup after a configurable number of consecutive automatic failures (1–10, default 3), records the last error, and sends the person who enabled auto-pickup an Inbox notification. Blocked and merge-failed outcomes do not count as failures. While paused by failures, reviews and rework continue; only fresh work waits. Resume after fixing the cause.
- **Daily project budget** stops starting automatic work once today's actual plus projected spend reaches the configured dollar amount (or no limit when blank).
- **Scope filters** limit pickup to all issues, an issue type, an epic, an assignee or a label. **Active sprint only** skips issues outside active sprints.
- **Grace delay** waits a configured time after an issue was last created, edited, moved, or re-armed before picking it up. It uses the database clock, and comments never restart the delay.
- **Workspace pause** in **Workspace settings → Agents** pauses all new starts across every project.

Each ticket is picked up once per cycle. After a session ends, retry it from the ticket, the Agents panel or **Needs attention** to start a new cycle. Epics are never picked up, and tickets that block each other in a loop wait until someone removes a link. Agents also get the text of Docs linked to the ticket and the state of its blockers.

### Control panels

- **Project agents panel** (`/p/KEY/agents`) shows live status, workflow summary, slot usage, today's and 7-day spend, issues needing attention with one-click Retry, running sessions with Stop, the pickup queue with Hold/Release and Run now, and session history with Retry. People with `issue.write` can pause/resume, stop sessions, hold issues and retry; people with `project.manage` configure auto-pickup and auto-merge in project settings.
- **Workspace agents panel** (**Workspace settings → Agents**) adds workspace pause/resume, emergency stop, visible unfinished sessions across projects and the auto-pickup project list. Private projects you cannot open are only counted, never named.
- The project header shows a compact agent status chip with quick Pause/Resume, Stop agents and a link to the project panel whenever auto-pickup is on/paused or sessions need attention.

A ticket in the column shows what it waits for: its blockers, a free place, a paused agent, an on-hold state, budget or scope limits, or what is missing before agents can run. Sessions are recorded under the name of the person who last saved auto-pickup. If that person can no longer edit issues in the project, nothing starts until someone else saves it. Deleting the column, making it a done column, or removing the agent from the project turns auto-pickup off.

## Session states and actions

| State         | Meaning                                                |
| ------------- | ------------------------------------------------------ |
| `queued`      | Waiting for a machine to start                         |
| `working`     | The agent is running on a machine                      |
| `needs_reply` | The agent asked a question and is waiting for a person |
| `done`        | Finished, with its draft pull request links            |
| `stopped`     | Ended by a person, agent removal or issue deletion     |
| `failed`      | Ended with an error                                    |

- **Reply** is available only in `needs_reply`. The reply is 1–5,000 characters and moves the session back to `working`.
- **Stop** works in any unfinished state and needs no version check, so progress cannot make someone miss it. The session becomes `stopped`, the runner deletes the machine, and history stays on the ticket.
- **Advance** exists only with the fake runner for tests. It moves a fake session one step and returns not found on a normal server.
- A lost machine is retried once from the start, then the session fails.
- The real Claude Code and Pi runners work in one pass and do not pause for questions yet, so real sessions do not enter `needs_reply`; the fake runner and later adapters can.

## Limits

- Each session is limited by the profile's time and cost limits. The limits are copied when the session starts. Still tracks reported cost and stops the agent at the session limit; a run that ends over its cost limit is failed and its changes are discarded. Pi has no built-in spending cap, so Still's session limit is the per-run cap; set a spending limit on the provider account as well. If Pi's provider sends no usage or cost, the session fails instead of reporting $0. Time is capped at 23 hours per attempt so the machine finishes before the sandbox deletes it; this cap still applies when the configured time limit is longer.
- InstaBox Free allows one machine and limits how long a run can go without a pause. A run pauses after at most 8 hours, and waking the machine can return a `machine_cooldown` (about 5–135 minutes). The runner treats a cooldown as waiting, respects `Retry-After`, counts no failures, posts the waiting note and stays within the agent's time limit. The runner starts at most 3 sessions per workspace at once; when the InstaBox plan limit is reached, Still waits and retries instead of failing sessions, for up to 24 hours for a queued session. Deleting a machine wakes a waiting session. A machine paused by InstaBox waits on the same attempt up to the agent's time limit. Machines left by the M15 trial also count toward the plan, so delete them when done.
- OpenSandbox has no plan limits. When its server has no capacity left, sessions wait in the same way.
- Every machine gets an automatic delete time of at most 24 hours when created, even if Still is down. Still also deletes machines after a session finishes or is stopped and cleans up forgotten machines.
- A session can use at most 8 repositories, and their archives together may be at most 256 MB (128 MB for a single one). Above that, the session fails before the agent starts and says why.
- One ticket can have only one unfinished session.
- Replies are limited to 5,000 characters; stored progress entries are bounded plain text. Progress is reported at most every 30 seconds, about 100 entries per run.

## Troubleshooting

- **Runner diagnostics.** Server log lines start with `agent session=… attempt=… machine=…:` and include the step outcome, the sandbox's error codes, status, request and operation IDs, GitHub error codes, tool exit status, and the redacted end of the tool's stderr (last 1,000 characters). They include the redacted last tool error line (for example Pi's `the last error was …`), but never raw upstream response bodies, ticket text, instructions or keys; stderr and the last tool error line are scrubbed for secrets and quoted ticket text.
- **Machines Still cannot delete.** After three failed deletion attempts, Still writes a workspace audit entry `agent.machine.kept` naming the sandbox's machine and error code. **Test** on an agent reports machines Still cannot delete; check that the saved key is readable and, for InstaBox, has the `machines:delete` scope. Every machine also deletes itself at most a day after it started.
- **`409 agent_machines_active`.** Switching or disconnecting the sandbox, or replacing its key, is refused while a machine may still exist. This includes saved machines (held until cleanup finishes or 25 hours after the attempt started) and a create-in-flight marker that may still produce a machine even before its ID is saved: a lost create response, a queued session backing off before retrying, a failed attempt, or a lost machine Still could not delete, until the sweep confirms no machine exists, with a 25-hour fallback. A session stopped while it was only waiting for room (the sandbox refused the create, so no machine exists) does not hold the key. Stop or finish sessions and let cleanup and the sweep run. Replacing the key, and leaving an OpenSandbox server, is also allowed 10 minutes after an ended session with a lost create, or after three failed machine deletions; a key Still cannot decrypt can always be removed or replaced.
- **OpenSandbox refuses to start agents.** [OpenSandbox for Still](../../ops/opensandbox/README.md#when-it-does-not-work) explains each message.
- **Waiting for a machine.** On InstaBox Free (one machine and start limits), extra sessions stay `queued` with the note “InstaBox cannot start another machine yet, because of its limits or free capacity. The agent starts as soon as it can.” A paused machine that cannot be woken says “InstaBox paused the machine and cannot wake it yet, because of its limits or free capacity. The agent continues as soon as it can.” On InstaBox Free, a run pauses after at most 8 hours, and waking it can return `machine_cooldown` (about 5–135 minutes); the runner treats this as waiting, respects `Retry-After`, counts no failures, posts the waiting note and keeps the same attempt within the agent's time limit. The server logs `InstaBox cannot start or wake its machine yet, code=…`. A queued session that waits 24 hours fails; a paused or cooling-down session waits up to its time limit. Delete leftover trial machines so they do not use the one place.
- **Live trial.** Run `sh ops/instabox/trial.sh --runner-path-only` first, then delegate a session on the server against a test repository with a low cost limit. Delete trial machines when done (`--delete-at-end` or `--cleanup MACHINE`). Org Secrets delivery is verified live with Coralbricks (the placeholder/proxy worked). Claude Code, other providers, GitHub Apps, webhooks and rate limits remain unverified and are covered by the first live trial. The `github.com` block and `storage.googleapis.com` removal are already documented under Safety boundaries.
- **Pi cost unknown.** If the provider returns no usage or cost, the Pi session fails instead of recording $0, so the cost limit cannot be silently bypassed.

## Safety boundaries

- **No GitHub or Still credentials on the machine.** Still copies the repository code and ticket text into the sandbox and takes only changed files out. Still creates the branch and draft pull request through GitHub's API; GitHub access stays in Still. The pull request starts from the commit the agent saw, so later merges are not silently undone.
- **Draft pull requests by default.** Still only merges or approves automatically when auto-pickup has a reviewer agent and **Auto-merge on approval** is explicitly turned on (the preview warns before enabling it). Otherwise a person reviews and merges. Turn on branch protection so a person must approve changes.
- **Treat ticket text and repository content as untrusted.** Anyone who can write a ticket can try to instruct the agent. Safety comes from what the machine can reach: no Still or GitHub credentials, an AI key that exists only behind the sandbox's proxy, and network access limited to an allowlist of the AI provider and package registries. `github.com` is blocked and `storage.googleapis.com` is no longer allowlisted, so builds that download from GitHub or use that Google storage host fail. Allowlisted hosts can also relay data, so this is not full leak protection; keep real secrets out of repositories.
- **Protect CI and workflows.** Still never publishes changes to `.github/workflows` or `.github/actions`: any modified workflow/action files are skipped and listed in the session result and pull request body for manual review (a run that only touches workflow files fails without opening a pull request). Still also rejects symbolic links, more than 300 files, a file over 8 MB, or more than 15 MB in total. This applies to every repository, and the totals count all repositories of a session together. Keep production secrets out of pull request checks.
- **OpenSandbox is always strict.** Still asks for a default-deny network and the Credential Vault with every machine, checks that the server enforces both before any code or key is used there, and deletes the machine if it does not. There is no relaxed mode. A container shares the host's kernel, so give OpenSandbox a host of its own.
- **Limit spending and access.** Use an InstaBox key with only the `machines:read`, `machines:write` and `machines:delete` scopes, and set a spending limit on each AI provider account in addition to the per-session limit.
- **A provider sees the code.** Whoever runs a provider's base URL receives the ticket, the parts of the repository the agent reads and the AI key. Add only services your organization trusts with them.
- **Administrative actions are browser-only.** Agent profiles, model providers, the sandbox connection and ticket delegation/session actions are not available to the assistant, MCP clients or tools.

## `STILL_AGENT_RUNNER` modes

Agents need no setting: leave `STILL_AGENT_RUNNER` empty. To change it, set it in `.env` or the environment and restart the app. An unknown value stops startup with a safe configuration error.

| Value                       | Effect                                                                                                                                                                                               |
| --------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| empty, `auto` or `instabox` | Agents run as soon as a sandbox is connected, on whichever one is active: Claude Code or Pi, progress, and a draft pull request. At most 3 sessions run per workspace. `instabox` is the older name. |
| `off` or `none`             | Agents are off on this server. Delegation returns `409 agents_unavailable`, and nothing starts or deletes machines.                                                                                  |
| `fake`                      | Deterministic in-process test runner. It never creates a machine or a real pull request; **Advance** moves a session through test steps.                                                             |

Before migration 00019, an empty value kept agents off. A server that already has an InstaBox key saved starts to run agents after the upgrade; set `off` if you do not want that.

## Backups

- `STILL_TOTP_KEY` encrypts the saved sandbox and AI provider API keys with AES-256-GCM. Keep the exact key with your database backups. Still refuses to start if saved agent credentials cannot be decrypted with it.
- Agent profiles, model providers, sessions, activities and connection metadata are stored in PostgreSQL. Back them up and restore them with the database. Valkey and RustFS hold no agent state.
- Migration `00017_agent_providers.sql` adds the model providers. Existing agents keep their provider and model, and waiting sessions get the address and prices they need. An agent whose model is not listed cannot start until the model is added with its price; **Test** says so. The migration can be undone only while the three first providers are unchanged; after that, restore the backup from before the upgrade.
- Migration `00019_sandbox_backends.sql` turns the InstaBox connection into a sandbox connection and keeps its key. It can be undone only while no sandbox is connected, no provider has a saved API key and every agent has a key name; after that, restore the backup from before the upgrade.
- Migration `00020_project_agent_instructions_multirepo.sql` adds project instructions, repository descriptions and the repositories of each session. It can be undone only while no instructions or descriptions are saved and no session has more than one repository; after that, restore the backup from before the upgrade. Agents used only the first linked repository before this version and use all of them after it, so check which repositories are linked to each project.
- Machines are external and temporary, not backups. A restored copy runs agents as soon as it has a sandbox connection, so set `STILL_AGENT_RUNNER=off` there, or fence outgoing traffic to the sandbox and GitHub, until validation ends.

## Current limitations

- The real runner supports Claude Code, and Pi with any provider under **Model providers**. OpenCode runner adapters arrive in M18.
- Claude Code and Pi run one pass without asking questions; the real runner does not yet support replying days later on a new machine. A lost first attempt's spending is not counted in the session cost.
- An agent always gets all available repositories of the project; you cannot choose some of them for a session. Stopping a session during publishing can still leave draft pull requests on GitHub. Collecting changes and opening a pull request can hit GitHub rate limits when a run changes close to the 300-file limit.
- The M15 trial harness also exercises the real launch, run and peek path through the REST API; use `sh ops/instabox/trial.sh --runner-path-only` to run only that check with `CALVIN_KEY` and a throwaway machine that deletes itself. InstaBox machine create, wait, get and delete have been checked live, and the Coralbricks API has been verified. Org Secrets delivery has been verified live with Coralbricks (the placeholder/proxy worked). Claude Code, other providers, GitHub Apps, webhooks and rate limits remain unverified and are covered by the first live trial. For the first live run, use a test repository and a low cost limit, and confirm the GitHub App has read and write access to Contents and Pull requests. Delete the trial machine when done (`ops/instabox/trial.sh --delete-at-end` or `--cleanup MACHINE`) so it does not keep counting against the InstaBox plan.
- Agent accounts cannot sign in and cannot be assignees, project leads or administrators.
- There is no live cost or time dashboard beyond session usage, and no review-comment loop back into the agent yet.
