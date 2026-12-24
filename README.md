# Still

Still is a self-hosted project tracker. The Go application serves a SvelteKit frontend and a same-origin JSON API. PostgreSQL stores the durable records. Valkey is an optional cache and RustFS provides private object storage.

See the [implementation tracker](IMPLEMENTATION_PLAN.md) for current scope, the [quality record](docs/quality/README.md) for checks performed, and the [interactive prototype](mockups/list-view.html) for the design reference. The prototype contains fictional data.

## Run locally

Install Docker with Compose, Make and OpenSSL. From the repository root run

```sh
make up
```

On a new deployment, provision the first workspace and administrator from a terminal with

```sh
make bootstrap
```

The command prompts for the workspace name, administrator name, email and a password of at least 12 characters. Password input is hidden. A second bootstrap is refused. Keep the password in your own password manager. There are no default accounts or sample projects in the application.

Open [Still on localhost](http://127.0.0.1:8787). Sign in and select **Create project**. The project opens on Board. Use **Create** or the plus button in a column to add a card. Open a card and use **Move to** and **Position** to move it without dragging. Use the same origin for browser and API calls. The app binds to loopback. PostgreSQL, Valkey and RustFS are internal services. The first build needs access to the image and package registries.

Keep the generated `.env` private. The RustFS administrator is used only for storage and provisioning. Each `make up` ensures a separate identity for the app with get, put and delete access to `still-files/attachments/*`. The first upgrade adds missing attachment credentials and a separate 32-byte `STILL_TOTP_KEY`. The original database and storage credentials stay intact. Keep the key with the deployment secrets. Enrolled authenticators depend on it. Back up the updated file separately from the data. See [RustFS identity and access management](https://docs.rustfs.com/en/security-compliance/iam) for the policy model.

`make logs` follows service logs. `make down` stops the project and preserves its data volumes. Run `make up` again after a code change. Keep local credentials private and preserve them alongside local volumes. Replacing the credentials file does not rotate credentials inside existing databases.

The local HTTP setup is for development. Deployments handling real users need TLS, independently managed credentials, protected backups and a verified restore procedure. No external integrations or cloud accounts are required.

## Set up a workspace

- In **Workspace settings**, invite users, manage roles, set the time zone and review activity. Use **Account security** in the profile menu to set up an authenticator and save your recovery codes. Read the [administration guide](docs/operations/administration.md) before requiring two-step sign-in.
- Use **Project settings** to manage private access. Administrators can import an offline Jira CSV file after reviewing mappings and validation messages. Members and administrators can export matching issues from **All issues**. See the [CSV guide and example](docs/operations/csv.md).
- Review **Operations** for request timings, connection waits, cache errors and attachment cleanup. Follow the [recovery runbook](docs/operations/restore.md) for coordinated PostgreSQL and RustFS restores. The development stack does not schedule backups.

## Work with issues

- Press **C** or choose **Create** to start an issue. Enter a title and use the controls below the description for common properties. Choose **…** (More fields) for reporter, points, start date, release, labels and flag. Press **Cmd+Enter** or **Ctrl+Enter** to create the issue. Turn on **Create another** to reuse the chosen properties.
- **Board** shows stories, tasks and bugs. **My work** opens the current project’s default Board with your open cards across all sprints, including the backlog. The badge counts those same cards. Filtering or revealing more cards leaves the saved order intact.
- Use the board name above the columns to switch boards. An administrator can create a shared view for one epic, assignee, label or issue type. Removing a board keeps its issues. Choose **Display** to arrange cards in rows by epic or assignee.
- Use the menu on a card to change fields, move it, duplicate it or add a child. To move into an empty epic, group by epic, choose **Move** and then **Find another epic**. Changing the row can take the card outside the saved board scope. You can still find it in **All issues**.
- Administrators can reorder columns by dragging a heading or using its menu. Column changes apply to every board in the project. A work-in-progress limit counts all cards in that column within the saved board scope, including cards hidden by personal filters. It warns when exceeded and still permits moves. Review the affected counts before changing a category or deleting a column. The destination also applies to deleted issues if restored later.
- **All issues** shows epics, their stories, tasks and bugs, and the sub-tasks beneath them. Search results retain the path to each match. Select up to 200 visible issues for an atomic bulk update. If a single edit fails, the entire update rolls back.
- Open a card or row for the issue panel. **Full view** has its own link. If a field changed elsewhere, read the current value before reapplying your draft and saving. Deletion includes descendants. **Undo** restores that deletion batch only. Undo notices and unsaved drafts live in the current signed-in page session. A full reload clears them.
- Press **?** for shortcuts. Use **/** to filter, **J** and **K** to navigate, **Enter** to open and **Esc** to close. **Shift+F10** opens card actions. **M** moves a focused card or focuses the comment editor on an open issue. Editors can use **C** to create and **X** to select a focused issue in All issues.

## Plan a sprint and read the burndown

1. Open **Backlog** and choose **Create sprint**. Set the dates, time zone and non-working days. Drag cards into the sprint or use **Move** to choose the sprint and position.
2. Choose **Start sprint** and review the initial scope. A project can have one active sprint. Starting it locks the time zone and non-working days.
3. Open **Burndown** and select the sprint. **Story points** measures remaining estimates. **Issues** counts unfinished stories, tasks and bugs, including those without estimates. Epics and sub-tasks do not count separately. Compare **Remaining** with the dashed **Guideline**. Use the arrow keys on the chart to inspect a date. **Home** and **End** jump to the first and last dates in the current chart. Expand **Daily values** for the table. **Sprint changes** explains changes in scope and remaining work.
4. Choose **Complete sprint** in Backlog. Review the totals and send unfinished cards to the backlog or a planned sprint. Completion freezes the report before the cards move. This action cannot be undone.

The guideline starts at the initial remaining work and falls on working days after day one. If no working days remain after day one, Still uses calendar days. An open story with no estimate counts as one issue and zero points. Historical sprints imported without events show **No burndown history**.

Use **Timeline** to see the schedule across epics, work items and sprints. **Today** recenters the calendar. Open an issue to edit its dates. The bars are read-only.

## Collaborate on issues and pages

- Use **Watch** for issue updates. Type **@** to mention a teammate. Reply to comments, add a reaction or copy the discussion link. **Inbox** shows updates for projects you can access. Opening one marks it read. Use **Unread** for pending items or **Undo** after a dismissal.
- In **Time**, enter a duration such as `2h 30m`. A bare number represents hours. A day represents eight hours. Time estimates and logs are independent of story points. **Link issue** supports directional relationships. **Link page** adds a manual link that can coexist with a reference in the page text.
- In **Docs**, start a blank page or choose a template. Type **/** for block commands and **#** for project issues. Type **/story** and pick a story or epic to list its issues and linked issues with their current status. The list follows the story, so the page needs no edits. Save with **Ctrl+S** or **⌘S**. Restore an older version to publish a new version. Highlight saved text and press **Ctrl+Alt+M** or **⌘+Option+M** to start a discussion. For overlapping selections use **Show passage** in the thread or the keyboard links above the page. An ambiguous or missing passage keeps its original quote in the discussion.
- Save a page or issue before attaching files. **Attach a file** accepts PNG, JPEG, PDF and UTF-8 text up to 25 MiB each. Paste a PNG or JPEG into the editor to insert an authenticated image. Files still used by a document version, issue or comment stay protected from removal. Someone opening a file link must sign in and have access to its project.

## Develop and verify

The test runners require Compose 2.24.4 or later for configuration overrides, plus curl. The web toolchain uses Node.js 22.12 or later within Node 22 and npm. The API requires Go 1.26. For browser checks, install the Chromium build matching the npm lockfile.

```sh
npm --prefix web ci --no-audit --no-fund
make browsers
make generate
make check
make test
make up
make e2e
make test-dependencies
make test-policy
make test-restore
```

By default `make browsers` installs Chromium into the ignored project-local `.browsers/` directory. Set `PLAYWRIGHT_BROWSERS_PATH` to use a shared browser cache. `make e2e` runs the session continuity cases and the remaining tests in two sequential, disposable Compose projects. Each starts with fresh synthetic accounts so repeated sign-ins stay within the normal limits. Only those test projects are removed on exit. To pass Playwright options to both groups, use `sh ci/verify-stack.sh --suite --reporter=list`. For other engines on a machine with Docker, run

```sh
STILL_BROWSER=webkit STILL_DOCKER_BROWSER=1 make e2e
STILL_BROWSER=firefox STILL_DOCKER_BROWSER=1 make e2e
```

The Docker browser option runs a pinned, non-root Playwright image sharing the test app’s loopback network. It needs the web dependencies installed and does not require host browser downloads. Browser reports and traces contain only disposable data but may include test credentials. Keep them private.

Run `make test-cache` for the disposable Valkey check. It warms project configuration and both burndown units, verifies revision changes, stops the test cache, compares PostgreSQL responses and checks for hits after recovery.

Run `make test-policy` for mandatory enrollment on a separate temporary workspace. `make test-restore` uses loopback port 18793 and restores a named PostgreSQL point in time, matching private files and an empty cache on new disposable volumes.

Run `make test-scale` for the optional [10,000-issue workload](docs/quality/README.md#m7). It measures API percentiles, checks both burndown units against 10,000 changes, verifies large document history and upgrade costs, and exercises browser navigation beyond the first visible cards.

Run [the CI script](ci/check.sh) on a clean checkout with those toolchains and a Docker daemon.

```sh
sh ci/check.sh
```

For a lower-impact local run, limit compiler and test parallelism and give other processes priority. Run this command by itself on a clean checkout. The limits apply to this command and its children. Docker and the browser still use multiple processes.

```sh
GOMAXPROCS=1 GOFLAGS=-p=1 VITEST_MAX_WORKERS=1 \
  RAYON_NUM_THREADS=1 UV_THREADPOOL_SIZE=1 npm_config_jobs=1 \
  nice -n 15 sh ci/check.sh
```

The script runs its checks in disposable Compose projects. By default, the browser runs use loopback port 18787. Set `STILL_TEST_PORT` to select another port. The script compares regenerated files against the checkout, checks formatting and types, runs tests including Go race detection, builds the stack and exercises the served app in Chromium. The local Playwright HTML report contains the reference and application screenshots. Container browser runs print the test summary to the terminal.

For a faster iteration, `sh ci/test-go.sh` creates a disposable PostgreSQL instance for the Go suite. `sh ci/verify-stack.sh` checks migration replay, anonymous bucket denial, Valkey failure, database loss, recovery and browser behavior. For one UI change, use `sh ci/verify-stack.sh --focused tests/board-resilience.spec.ts`. This still creates a clean stack and runs one browser worker. It skips the duplicate migration, storage smoke tests and service interruptions covered by the default run. Both commands tear down only the temporary resources they created. The normal development services stay online.

Use `make test-dependencies` to exercise Valkey and RustFS outages and recovery on a disposable stack. The storage check verifies committed upload retries, readable metadata during downtime, resumed downloads and startup cleanup of abandoned uploads and pending removals.

## Repository map

| Path | Purpose |
|---|---|
| [web](web/) | SvelteKit, TypeScript, shadcn-svelte, Tailwind, browser tests |
| [api](api/) | OpenAPI specification and generation entry point |
| [server](server/) | Go application, PostgreSQL migrations and backend tests |
| [compose.yaml](compose.yaml) | Local containers, health checks, network and persistent volumes |
| [docs/quality](docs/quality/) | Evidence, retests and outstanding limitations for each milestone |
