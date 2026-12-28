# M15 InstaBox trial harness

Self-contained trial harness for M15 from `docs/agent-delegation-plan.html`.
It lives under `ops/instabox/` and makes **no live calls** unless you run it
without `--dry-run` with real InstaBox credentials. No real secrets or account
IDs are stored here.

## What M15 proves

The harness checks the risky parts of the planned InstaBox adapter before we
build it into Still:

- Start a throwaway **4 vCPU / 8 GiB** InstaBox machine from the
  `agent-browser` template, with a session metadata label and an automatic
  delete time (`deleteAfterSeconds`).
- Copy a small dummy repo fixture and ticket text into the machine.
- Run **Claude Code** and **Pi** on the tiny fix, each as a detached
  `instabox exec --background` job whose log is read with `instabox jobs ...`,
  so a run can exceed InstaBox's 10-minute single-command `exec` limit.
- Verify the AI keys inside the machine are InstaBox proxy placeholders
  (`ibsec_...`), not real keys, and compare placeholder hashes with the local
  real-key hashes (if available) without sending real keys to the machine.
- Verify restricted outbound networking: allowed provider/package hosts work
  while blocked test sites do not resolve/connect.
- Optionally run Still's own tests (including PostgreSQL, Valkey, object
  storage and Playwright) on 4 CPU / 8 GB inside the machine.
- Copy changed fixture files back out, record machine ID, duration, usage and
  cost/usage figures, and always offer an explicit cleanup command.
- Optionally prove a background job longer than 10 minutes (`--long-job-test`,
  default 620 seconds) survives past the single-command cap.

## Files

| Path             | Purpose                                                                                                                                                                               |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `trial.sh`       | Main harness; supports `--dry-run`, `--skip-runner-path`, `--runner-path-only`, `--long-job-test`, `--with-still-tests`, `--delete-at-end`, `--cleanup MACHINE`.                      |
| `runner-path.py` | Runs the server's own scripts (`setup.sh`, `launch.sh`, `run.sh`, `peek.sh`, `collect.sh`) through REST, with the runner's machine request and allowlist. Always deletes its machine. |
| `check.sh`       | Local non-live validation: `sh -n`, dry-run rendering, config rejection, fixture failing/passing test.                                                                                |
| `fixture/`       | Minimal Node repo with a failing `add()` test; no dependencies, no secrets.                                                                                                           |
| `TICKET.md`      | Tiny ticket copied into the machine for both agents.                                                                                                                                  |
| `remote/`        | Scripts pushed into the machine: Claude/Pi runners, Pi installer, secret/network checks, fixture verifier, Still test runner.                                                         |
| `env.example`    | Placeholder-only environment template.                                                                                                                                                |
| `evidence/`      | Generated output (git-ignored); created by a real run.                                                                                                                                |

## Prerequisites (real run only)

- InstaBox account and CLI. The docs install it with `npx instabox@latest`
  (signs in and installs `instabox`), or put the CLI on `PATH` / set
  `INSTABOX_BIN`. The harness shells out to the documented CLI.
- An InstaBox API key (`ibk_...`) with the scopes `machines:read`,
  `machines:write` and `machines:delete`, or a signed-in CLI session. Without
  `machines:delete` nothing can clean up: each machine then costs money until
  its automatic delete time. The key saved in Still needs the same three. Set `INSTABOX_API_KEY` for the usage API
  calls; without it the harness uses `instabox usage --json` only and skips
  `GET /v1/machines/{id}/usage`.
- Org Secrets already saved in the InstaBox workspace by an owner/admin (or a
  `workspace:admin` key). Current docs call these **Org Secrets**: the sandbox
  sees a placeholder, and the outbound proxy adds the real value to HTTPS
  headers for the secret's allowed hosts. The plan's "hidden-key support"
  check corresponds to Org Secrets being enabled for the account/server.
  Save them without echoing values, for example from files or local env:
  ```sh
  # Run as owner/admin or with a workspace:admin key.
  printf '%s' "$ANTHROPIC_API_KEY" | instabox secrets set ANTHROPIC_API_KEY --ai anthropic
  printf '%s' "$FIREWORKS_API_KEY" | instabox secrets set FIREWORKS_API_KEY --host api.fireworks.ai
  # The runner path uses its own name, like an agent called Calvin would.
  printf '%s' "$ANTHROPIC_API_KEY" | instabox secrets set CALVIN_KEY --ai anthropic
  ```
  `--ai anthropic` maps to `api.anthropic.com`; Fireworks is not in the
  `--ai` shortcut list, so its exact host is `api.fireworks.ai`. Check with
  `instabox secrets ls --json` and `instabox secrets show <machine>`.
- Anthropic key for Claude Code and Fireworks key for Pi, both with low
  spending limits. Claude's command uses `--max-budget-usd`; Pi has no
  documented spending cap, so time and provider limits matter.
- `curl` and `python3` on the machine running `trial.sh`. With
  `--skip-runner-path`, `jq` can take the place of `python3`.
- For `--with-still-tests`: Docker (inside `agent-browser`), Node/npm, Go, and
  Playwright browser downloads. The machine's allowlist must cover the
  package/Docker/Playwright hosts (defaults include them; adjust if InstaBox
  or the repo needs more).

### Assumptions / not verified live yet

- Live InstaBox create, wait, get and delete were verified once with a throwaway machine. Org Secrets delivery was verified live with Coralbricks (the placeholder/proxy worked), and the Pi Coralbricks runner path has run. Claude, other providers, GitHub, and the remaining harness steps have not been tried live yet.
- CLI flags/fields are taken from the InstaBox docs (`llms-full.txt`, CLI/API
  docs): create fields `vcpus`, `memMiB`, `deleteAfterSeconds`, `metadata`,
  `secrets`, `vault: false`, `networkPolicy` / CLI `--allow-domain`; exec
  `timeoutSeconds` max 600 and `--background`/`jobs`; files via `push`/`pull`;
  Org Secrets proxy placeholders `ibsec_...`; usage via
  `GET /v1/machines/{id}/usage` and `GET /v1/usage`.
- Current docs describe the key-hiding mechanism as **Org Secrets** proxy
  delivery. The plan's older "hidden-key support must be enabled" wording is
  assumed to map to that account/server feature. `secrets show` status and the
  in-machine placeholder check both need to pass.
- Template `agent-browser` is documented to preinstall Node.js 22, npm, Go,
  Docker, Chromium and Claude Code; Pi is installed via
  `npm install -g --ignore-scripts @earendil-works/pi-coding-agent`.
- Model names default to the plan's examples (`claude-opus-5-6`,
  `fireworks/accounts/fireworks/models/deepseek-v4p1-flash` for the full
  harness). The runner path uses a provider-specific Pi default
  (`deepseek-v4.1-flash-abliterated-value` for Coralbricks, the Fireworks ID
  above for Fireworks). Adjust via env if the real account uses different
  model IDs.
- The default allowlist is a best-effort list for npm, Go modules, Debian,
  Docker Hub and Playwright. Network-policy docs warn this is **not full DLP**
  (shared CDN addresses, allowed services can relay, DNS-over-HTTPS bypasses
  the firewall opener). It is a check of the documented allowlist behavior.
- Open question "two agents using different keys for the same provider": not
  automated here; Org Secrets name the env var after the secret. If two
  profiles need different keys for one provider, that still needs the small
  start-script mapping mentioned in the plan.

## Required environment variables

All placeholders; see `env.example`. No real keys belong in this directory.

| Variable                       | Default / placeholder                                                           | Notes                                                                                                                                                         |
| ------------------------------ | ------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `INSTABOX_API_KEY`             | `ibk_placeholder`                                                               | `machines:read,machines:write,machines:delete`; or use CLI login (not for the runner path).                                                                   |
| `INSTABOX_API_URL`             | `https://api.instabox.sh`                                                       | Used for usage API calls.                                                                                                                                     |
| `INSTABOX_BIN`                 | `instabox`                                                                      | CLI executable.                                                                                                                                               |
| `TRIAL_SESSION_LABEL`          | `still-m15-<utc>-<pid>`                                                         | Stored in machine metadata `session=...`.                                                                                                                     |
| `TRIAL_TEMPLATE`               | `agent-browser`                                                                 | Documented template with Claude Code, Node, Go, Docker.                                                                                                       |
| `TRIAL_VCPUS`                  | `4`                                                                             | M15 target size.                                                                                                                                              |
| `TRIAL_MEM_MIB`                | `8192`                                                                          | M15 target 8 GiB.                                                                                                                                             |
| `TRIAL_DELETE_AFTER`           | `4h`                                                                            | CLI duration; maps to `deleteAfterSeconds` (60s..24h).                                                                                                        |
| `TRIAL_AUTO_SUSPEND`           | unset                                                                           | Optional CLI `--auto-suspend`; Free is fixed at 30m.                                                                                                          |
| `TRIAL_ANTHROPIC_SECRET`       | `ANTHROPIC_API_KEY`                                                             | Org Secret name and env var in sandbox.                                                                                                                       |
| `TRIAL_FIREWORKS_SECRET`       | `FIREWORKS_API_KEY`                                                             | Org Secret name and env var in sandbox.                                                                                                                       |
| `TRIAL_RUNNER_SECRET`          | tool/provider-specific                                                          | Org Secret for the runner path: `CALVIN_KEY` for Claude Code, `CORALBRICKS_KEY` for Pi+Coralbricks, `FIREWORKS_API_KEY` for Pi+Fireworks.                      |
| `TRIAL_RUNNER_TOOL`            | `claude-code`                                                                   | Runner path tool: `claude-code` or `pi`.                                                                                                                      |
| `TRIAL_PI_PROVIDER`            | `coralbricks`                                                                   | Ready-made Pi provider: `coralbricks` or `fireworks`. `--base-url` takes any other.                                                                                                |
| `TRIAL_RUNNER_PI_MODEL`        | provider-specific                                                               | Pi model for the runner path; default `deepseek-v4.1-flash-abliterated-value` for Coralbricks, `accounts/fireworks/models/deepseek-v4p1-flash` for Fireworks. |
| `TRIAL_RUNNER_PATH`            | `1`                                                                             | Set `0` or pass `--skip-runner-path` to leave it out.                                                                                                         |
| `TRIAL_SECRETS`                | `ANTHROPIC_API_KEY,FIREWORKS_API_KEY`                                           | Or `all`; passed to create `--secrets`.                                                                                                                       |
| `TRIAL_ALLOW_DOMAINS`          | documented default list                                                         | Space/newline-separated allowlist; <=100 domains.                                                                                                             |
| `TRIAL_ALLOW_CIDRS`            | empty                                                                           | Optional allow CIDRs; <=50.                                                                                                                                   |
| `TRIAL_ALLOWED_URLS`           | `https://api.anthropic.com https://api.fireworks.ai https://registry.npmjs.org` | Must return an HTTP response from inside.                                                                                                                     |
| `TRIAL_BLOCKED_URLS`           | `https://example.com https://www.google.com`                                    | Must fail to resolve/connect from inside.                                                                                                                     |
| `TRIAL_CLAUDE_MODEL`           | `claude-opus-5-6`                                                               | Claude Code `--model`.                                                                                                                                        |
| `TRIAL_CLAUDE_MAX_BUDGET_USD`  | `5`                                                                             | Claude Code `--max-budget-usd`.                                                                                                                               |
| `TRIAL_PI_MODEL`               | `fireworks/accounts/fireworks/models/deepseek-v4p1-flash`                       | Pi `--model` for the full trial harness (not the runner path).                                                                                                |
| `TRIAL_PI_PACKAGE`             | `@earendil-works/pi-coding-agent`                                               | npm package installed if `pi` absent.                                                                                                                         |
| `TRIAL_ANTHROPIC_KEY_SHA256`   | unset                                                                           | Optional local real-key SHA-256; never sent to machine.                                                                                                       |
| `TRIAL_FIREWORKS_KEY_SHA256`   | unset                                                                           | Optional local real-key SHA-256; never sent to machine.                                                                                                       |
| `TRIAL_RUN_STILL_TESTS`        | `0`                                                                             | Set `1` or pass `--with-still-tests`.                                                                                                                         |
| `TRIAL_LONG_JOB_TEST`          | `0`                                                                             | Set `1` or pass `--long-job-test`.                                                                                                                            |
| `TRIAL_LONG_JOB_SECONDS`       | `620`                                                                           | Must be >600 for the long-job test.                                                                                                                           |
| `TRIAL_JOB_MAX_WAIT_SECONDS`   | `4500`                                                                          | Per-agent background wait cap (75 min).                                                                                                                       |
| `TRIAL_STILL_MAX_WAIT_SECONDS` | `7200`                                                                          | Wait cap for optional Still tests.                                                                                                                            |
| `TRIAL_POLL_SLICE`             | `60s`                                                                           | `jobs wait --timeout` slice; logs are re-read each slice.                                                                                                     |
| `TRIAL_EVIDENCE_ROOT`          | `ops/instabox/evidence`                                                         | Default evidence root.                                                                                                                                        |

If `TRIAL_ANTHROPIC_KEY_SHA256`/`TRIAL_FIREWORKS_KEY_SHA256` are unset and
local `ANTHROPIC_API_KEY`/`FIREWORKS_API_KEY` env vars are present, the
harness hashes them locally and compares with the placeholder hash printed
inside the machine. The real keys are never passed to the machine. If neither
the local keys nor the hash variables are supplied, only the `ibsec_`
placeholder/prefix check runs; set the hash variables for the stronger check.

## Exact commands

Local, non-live validation (safe now, no InstaBox calls):

```sh
sh ops/instabox/check.sh
sh ops/instabox/trial.sh --dry-run
sh ops/instabox/trial.sh --dry-run --long-job-test --with-still-tests
```

Real run later, after the live environment and Org Secrets exist:

```sh
# 1. Export placeholders' real values locally, never commit them.
export INSTABOX_API_KEY='ibk_REPLACE_ME'
# Optional: export ANTHROPIC_API_KEY=... FIREWORKS_API_KEY=... for local hash comparison only.

# 2. Create Org Secrets as workspace owner/admin (values from stdin, no echo).
printf '%s' "$ANTHROPIC_API_KEY" | instabox secrets set ANTHROPIC_API_KEY --ai anthropic
printf '%s' "$FIREWORKS_API_KEY" | instabox secrets set FIREWORKS_API_KEY --host api.fireworks.ai
instabox secrets ls --json

printf '%s' "$ANTHROPIC_API_KEY" | instabox secrets set CALVIN_KEY --ai anthropic

# 3. Only the path Still's server takes: one machine, one small Claude run.
sh ops/instabox/trial.sh --runner-path-only

# Pi path without Anthropic (needs Org Secret CORALBRICKS_KEY allowed for
# inference.coralbricks.ai; run directly so trial.sh's Claude secret checks are skipped):
TRIAL_RUNNER_TOOL=pi TRIAL_PI_PROVIDER=coralbricks \
  TRIAL_RUNNER_PI_MODEL=deepseek-v4.1-flash-abliterated-value \
  TRIAL_RUNNER_SECRET=CORALBRICKS_KEY \
  python3 ops/instabox/runner-path.py --tool pi

# Any other provider for Pi, with the prices from its price list (dollars per million tokens).
# The Org Secret must be allowed for the host of the base URL:
TRIAL_RUNNER_SECRET=EXAMPLE_KEY python3 ops/instabox/runner-path.py --tool pi \
  --base-url https://ai.example.com/v1 --protocol openai-completions \
  --model example-model --input-price 0.5 --output-price 2

# 4. Core M15 run: the runner path first, then the CLI trial (both agents, secret + network checks, changed files out).
sh ops/instabox/trial.sh

# Optional: also prove a >10-minute background job.
sh ops/instabox/trial.sh --long-job-test

# Optional heavy check: Still's tests incl. PostgreSQL + Playwright in the machine.
sh ops/instabox/trial.sh --with-still-tests

# Optional: delete the trial machine automatically at the end (explicit opt-in).
sh ops/instabox/trial.sh --delete-at-end

# Or delete a machine later by name/id (explicit destructive command).
sh ops/instabox/trial.sh --cleanup "$MACHINE_ID"
# Equivalent direct CLI: instabox rm "$MACHINE_ID" --yes
```

The Pi runner path (`runner-path.py`) passes `MAX_USD` to the remote script, but Pi has no built-in spending cap, so that script does not enforce the budget. Still's server runner does enforce the cost limit for Pi by adding up the per-answer cost Pi reports. Set a provider spending limit for trial runs.

The harness never deletes a machine by default. It prints the machine ID,
its `deleteAt` time and the exact cleanup command. `--delete-at-end` deletes
even if a later step fails; without it, the machine stays for inspection until
the server's automatic delete time (`TRIAL_DELETE_AFTER`, default 4h).

## What the harness does

0. **Runner path** (`runner-path.py`, unless `--skip-runner-path`). The CLI
   steps below use InstaBox's background jobs, but Still's server does not: it
   calls REST and starts the agent with `setsid` from a normal `exec`. This step
   creates a machine with the same request as the server, runs the server's own
   scripts from `server/internal/agents/runner/scripts`, and checks that:
   - the agent keeps running after the `exec` that started it has returned;
   - `CALVIN_KEY` arrives as an `ibsec_...` placeholder and works from it;
   - the fix can be collected and passes the fixture's tests;
   - `registry.npmjs.org` is reachable, while `github.com`,
     `storage.googleapis.com` and `example.com` are not;
   - the API key can delete the machine.

   It runs first and deletes its machine at the end, because InstaBox's Free
   plan allows one machine in any state. The allowlist is
   `scripts/domains.txt`. It limits where code can go but does not rule leaks
   out: some package sites accept uploads.

1. **Create** via `instabox create` with:
   `--template agent-browser --vcpus 4 --mem-mib 8192 --delete-after 4h`,
   metadata `session=<label>`, `trial=m15`, `managed-by=still-ops`,
   `--no-vault --secrets <names>`, and repeated `--allow-domain` flags.
   The CLI maps these to the REST create fields `templateId`, `vcpus`,
   `memMiB`, `deleteAfterSeconds`, `metadata`, `vault`, `secrets`,
   `networkPolicy`.
2. **Copy in** the fixture twice (separate Claude and Pi repos), `TICKET.md`,
   and `remote/` scripts with `instabox push --all` (the new files are
   untracked in Still's git work tree, and without `--all` push sends only
   tracked files). Ticket and scripts are outside the repo copies.
3. **Hidden-key check**: `instabox secrets push`, `secrets show --json`, then
   inside the machine verify each secret env var is unset?/not real: it must
   exist, start with `ibsec_`, and its SHA-256 must not equal the local real
   key hash. `/run/instabox/secrets/env` mode is recorded.
4. **Network check**: inside the machine, `curl` allowed URLs must get an HTTP
   response; blocked URLs must fail. `instabox network <id> --json` is saved.
5. **Install Pi** if the template does not already provide `pi`.
6. **Run Claude Code** with the documented headless command:
   `claude -p --model ... --output-format stream-json --verbose
--max-budget-usd ... --permission-mode bypassPermissions <ticket>`, started
   with `instabox exec --background`; the harness loops on
   `instabox jobs wait --timeout 60s` and refreshes `instabox jobs logs` each
   slice, so the job is not bounded by the 600-second single-exec limit.
7. **Verify** the fix with the repo's `node --test` and an independent hidden
   check, then `instabox pull` the repo out and write `changes.diff`.
8. **Run Pi** the same background way with
   `pi --mode json --model <PI_MODEL> <ticket>`; verify, pull, diff.
9. **Optional long job**: starts a background `sleep 620; echo long-job-ok`
   and waits via the same `jobs wait`/`jobs logs` loop to prove >10-minute
   background jobs work.
10. **Optional Still tests**: pushes the Still working tree to
    `/data/home/still` with `instabox push --all`. In a git repo that sends
    tracked files as they are on disk, uncommitted changes included, plus
    untracked files. InstaBox's docs do not say whether single ignored files,
    such as `.env`, stay behind, so move real keys out of the work tree
    first. Then it runs `npm ci`, Playwright Chromium install, `make test`,
    and `sh ci/verify-stack.sh` (PostgreSQL, Valkey, rustfs, fake AI,
    Playwright) as one background job on 4 CPU / 8 GB.
11. **Record** `instabox get --json`, `instabox usage --json`, and (with
    `INSTABOX_API_KEY`) `GET /v1/machines/{id}/usage` plus `GET /v1/usage`.
    Computes an estimated runtime/storage/egress cost from the usage fields.

## Evidence to keep

Under `ops/instabox/evidence/<session>/` (or `--evidence DIR`):

- `summary.txt` — session, machine name/ID, `deleteAt`, step exit codes,
  duration, usage fields, estimated cost, account cost, cleanup status.
- `create.json`, `machine.json`, `machine-final.json` — machine spec/labels.
- `secrets-push.json`, `secrets-show.json`, `secrets-check.txt` — hidden-key
  evidence (placeholders, prefix, hash, env file mode).
- `network-check.txt`, `network-policy.json` — allowed/blocked results and the
  applied policy.
- `pi-install.log`, `claude-job.json`, `claude.log`, `claude-verify.txt`,
  `claude-test.txt`, `claude/repo/`, `claude/changes.diff`.
- `pi-job.json`, `pi.log`, `pi-verify.txt`, `pi-test.txt`, `pi/repo/`,
  `pi/changes.diff`.
- `jobs-claude.json`, `jobs-pi.json`.
- Optional: `long-job.json`, `long-job.log`, `still-job.json`,
  `still-tests.log`.
- `usage-account.json`, `usage-api.json`, `machine-usage.json`.

Do not commit real keys or logs containing sensitive data; the evidence
directory is git-ignored.

## Expected cost formula

InstaBox pricing docs (USD, billed by the second while running; free sandbox
runtime is never billed):

```text
runtime_cost = running_seconds / 3600 * (vcpus * $0.004 + mem_GiB * $0.00225)
             = vcpu_seconds / 3600 * $0.004 + mem_GiB_seconds / 3600 * $0.00225
storage_cost = disk_GiB_seconds / 3600 * $0.00011   # paid plans beyond included disk; Free disk included
egress_cost  = egress_GiB * $0.02                  # paid plans beyond included monthly egress
```

For **4 vCPU / 8 GiB**: `4 * 0.004 + 8 * 0.00225 = $0.034/hour`
(about `$0.00000944/second`, `$0.000567/minute`). 100 one-hour jobs are about
`$3.40` in runtime, plus storage/egress and any plan fee (Pro is `$20/month`
with `$20` monthly credits; Free is `$0` with 1 machine, 4/8 GiB, 20 GiB disk
and 100 GiB egress/month). AI model usage is billed separately and is likely
larger; Claude has `--max-budget-usd`, Pi does not have a documented spending
cap, so set a Fireworks monthly limit and watch usage.

`GET /v1/usage` cost is rated hourly and can lag by up to an hour; a deleted
machine's `GET /v1/machines/{id}/usage` remains readable by ID. The harness
records both raw usage and the formula estimate.

## Cleanup / delete behavior

- Every created machine has `deleteAfterSeconds` set at create
  (`TRIAL_DELETE_AFTER`, default 4h, range 60s..24h), so the server deletes it
  even if this script dies.
- The harness does **not** delete by default. On exit it prints the machine ID
  and `sh ops/instabox/trial.sh --cleanup <id>` (or `instabox rm <id> --yes`).
- `--delete-at-end` is the explicit opt-in to delete the trial machine when the
  run finishes (including after a failed step, if the machine was created).
- `--cleanup MACHINE` deletes that machine immediately and exits; it uses the
  CLI's `instabox rm ... --yes`, which sends the API's required
  `X-Confirm-Delete` header.
- No snapshots are created; deleting the machine removes its files. Usage
  remains readable by machine ID. No other machines are touched.

## M15 "Done when" checklist

- [ ] Both Claude Code and Pi finish the tiny fix (`node --test` and the
      independent `verify-fixture.mjs` pass for both; changed files pulled out).
- [ ] The AI keys stay hidden: inside the machine both env vars are `ibsec_`
      placeholders, hash comparison does not match the real keys, and
      `secrets show` reports proxy delivery. Record whether Org Secrets/hidden
      key support was enabled for the account.
- [ ] Blocked sites stay blocked (`example.com`, `google.com` fail from inside)
      while allowed provider/package hosts work.
- [ ] We know the real cost per job: duration, machine usage fields, account
      cost, and the formula estimate are recorded in `summary.txt`/evidence.
- [ ] A job longer than 10 minutes works via `exec --background` + `jobs`
      (`--long-job-test` 620s, and both agent runs use the same path).
- [ ] Optional: Still's own tests, including PostgreSQL and Playwright, pass
      on 4 CPU / 8 GB inside the machine (`--with-still-tests`).
- [ ] Machine has session metadata and an auto-delete time, and cleanup is
      offered (or explicitly executed with `--cleanup`/`--delete-at-end`).
