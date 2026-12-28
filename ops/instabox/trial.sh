#!/bin/sh
# M15 InstaBox trial harness. No live calls happen with --dry-run.
# Uses the documented InstaBox CLI: create, exec --background, jobs, push/pull,
# secrets, network, get, usage, rm.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd)

die() {
  echo "trial: $*" >&2
  exit 1
}

quote_arg() {
  qa=$1
  case "$qa" in
    ''|*[!A-Za-z0-9_./:=@%+,-]*)
      printf "'%s'" "$(printf '%s' "$qa" | sed "s/'/'\\\\''/g")"
      ;;
    *)
      printf '%s' "$qa"
      ;;
  esac
}

print_cmd() {
  printf '  '
  for pc_arg in "$@"; do
    printf '%s ' "$(quote_arg "$pc_arg")"
  done
  printf '\n'
}

usage() {
  cat <<'EOF'
Usage: ops/instabox/trial.sh [options]

  --dry-run             Validate config and render steps; make no InstaBox calls.
  --long-job-test       Run a background job >10 minutes to prove no 600s exec cap.
  --with-still-tests    Also push Still and run make test + ci/verify-stack.sh
                        (PostgreSQL, object store, Playwright) inside the machine.
  --skip-runner-path    Do not run Still's own runner scripts first (runner-path.py).
  --runner-path-only    Run only those. Needs INSTABOX_API_KEY and python3, not the CLI.
  --delete-at-end       Explicitly delete the trial machine when the run ends.
  --cleanup MACHINE     Delete MACHINE (name or id) with instabox rm --yes and exit.
  --evidence DIR        Write evidence to DIR instead of ops/instabox/evidence/<session>.
  -h, --help            Show this help.

Environment variables are documented in ops/instabox/README.md and env.example.
The runner path uses its own machine and always deletes it. Without
--delete-at-end or --cleanup the main machine is left running and a cleanup
command is printed; every machine also gets an auto-delete time at create.
EOF
}

parse_duration_seconds() {
  pd_dur=$1
  if [ "$pd_dur" = 0 ]; then
    printf '0\n'
    return 0
  fi
  case "$pd_dur" in
    *s) pd_num=${pd_dur%s}; pd_mult=1 ;;
    *m) pd_num=${pd_dur%m}; pd_mult=60 ;;
    *h) pd_num=${pd_dur%h}; pd_mult=3600 ;;
    *d) pd_num=${pd_dur%d}; pd_mult=86400 ;;
    *) return 1 ;;
  esac
  case "$pd_num" in
    ''|*[!0-9]*) return 1 ;;
  esac
  printf '%s\n' $((pd_num * pd_mult))
}

hash_string() {
  hs_value=$1
  if command -v sha256sum >/dev/null 2>&1; then
    printf '%s' "$hs_value" | sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    printf '%s' "$hs_value" | shasum -a 256 | awk '{print $1}'
  else
    return 1
  fi
}

json_path() {
  jp_file=$1
  jp_key=$2
  [ -s "$jp_file" ] || return 0
  if command -v jq >/dev/null 2>&1; then
    jq -r ".${jp_key} // empty" "$jp_file" 2>/dev/null || true
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "$jp_file" "$jp_key" <<'PY'
import json
import sys

try:
    data = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
cur = data
for part in sys.argv[2].split('.'):
    if not part:
        continue
    try:
        if isinstance(cur, list):
            cur = cur[int(part)]
        elif isinstance(cur, dict):
            cur = cur.get(part)
        else:
            cur = None
    except Exception:
        cur = None
    if cur is None:
        break
if cur is not None:
    if isinstance(cur, bool):
        print('true' if cur else 'false')
    elif isinstance(cur, (dict, list)):
        print(json.dumps(cur))
    else:
        print(cur)
PY
  else
    return 1
  fi
}

INSTABOX_BIN=${INSTABOX_BIN:-instabox}
DRY_RUN=0
WITH_STILL_TESTS=${TRIAL_RUN_STILL_TESTS:-0}
LONG_JOB_TEST=${TRIAL_LONG_JOB_TEST:-0}
DELETE_AT_END=0
RUNNER_PATH=${TRIAL_RUNNER_PATH:-1}
MAIN_TRIAL=1
CLEANUP_TARGET=""
EVIDENCE_DIR_OVERRIDE=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --with-still-tests)
      WITH_STILL_TESTS=1
      shift
      ;;
    --skip-still-tests)
      WITH_STILL_TESTS=0
      shift
      ;;
    --long-job-test)
      LONG_JOB_TEST=1
      shift
      ;;
    --skip-runner-path)
      RUNNER_PATH=0
      shift
      ;;
    --runner-path-only)
      RUNNER_PATH=1
      MAIN_TRIAL=0
      shift
      ;;
    --delete-at-end)
      DELETE_AT_END=1
      shift
      ;;
    --cleanup)
      [ "$#" -ge 2 ] || die '--cleanup needs a machine name or id'
      CLEANUP_TARGET=$2
      shift 2
      ;;
    --evidence)
      [ "$#" -ge 2 ] || die '--evidence needs a directory'
      EVIDENCE_DIR_OVERRIDE=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "unknown argument: $1 (try --help)"
      ;;
  esac
done

if [ -n "$CLEANUP_TARGET" ]; then
  if [ "$DRY_RUN" = 1 ]; then
    print_cmd "$INSTABOX_BIN" rm "$CLEANUP_TARGET" --yes
    exit 0
  fi
  command -v "$INSTABOX_BIN" >/dev/null 2>&1 ||
    die "instabox CLI not found (set INSTABOX_BIN or install it)"
  echo "Deleting machine $CLEANUP_TARGET (explicit --cleanup) ..."
  "$INSTABOX_BIN" rm "$CLEANUP_TARGET" --yes
  exit 0
fi

TRIAL_TEMPLATE=${TRIAL_TEMPLATE:-agent-browser}
TRIAL_VCPUS=${TRIAL_VCPUS:-4}
TRIAL_MEM_MIB=${TRIAL_MEM_MIB:-8192}
TRIAL_DELETE_AFTER=${TRIAL_DELETE_AFTER:-4h}
TRIAL_AUTO_SUSPEND=${TRIAL_AUTO_SUSPEND:-}
TRIAL_ANTHROPIC_SECRET=${TRIAL_ANTHROPIC_SECRET:-ANTHROPIC_API_KEY}
TRIAL_FIREWORKS_SECRET=${TRIAL_FIREWORKS_SECRET:-FIREWORKS_API_KEY}
TRIAL_RUNNER_SECRET=${TRIAL_RUNNER_SECRET:-CALVIN_KEY}
TRIAL_SECRETS=${TRIAL_SECRETS:-}
TRIAL_ALLOW_CIDRS=${TRIAL_ALLOW_CIDRS:-}
TRIAL_ALLOWED_URLS=${TRIAL_ALLOWED_URLS:-"https://api.anthropic.com https://api.fireworks.ai https://registry.npmjs.org"}
TRIAL_BLOCKED_URLS=${TRIAL_BLOCKED_URLS:-"https://example.com https://www.google.com"}
TRIAL_CLAUDE_MODEL=${TRIAL_CLAUDE_MODEL:-claude-opus-5-6}
TRIAL_CLAUDE_MAX_BUDGET_USD=${TRIAL_CLAUDE_MAX_BUDGET_USD:-5}
TRIAL_PI_MODEL=${TRIAL_PI_MODEL:-fireworks/accounts/fireworks/models/deepseek-v4p1-flash}
TRIAL_PI_PACKAGE=${TRIAL_PI_PACKAGE:-@earendil-works/pi-coding-agent}
TRIAL_LONG_JOB_SECONDS=${TRIAL_LONG_JOB_SECONDS:-620}
TRIAL_JOB_MAX_WAIT_SECONDS=${TRIAL_JOB_MAX_WAIT_SECONDS:-4500}
TRIAL_STILL_MAX_WAIT_SECONDS=${TRIAL_STILL_MAX_WAIT_SECONDS:-7200}
TRIAL_POLL_SLICE=${TRIAL_POLL_SLICE:-60s}
TRIAL_EVIDENCE_ROOT=${TRIAL_EVIDENCE_ROOT:-$script_dir/evidence}
TRIAL_SESSION_LABEL=${TRIAL_SESSION_LABEL:-}

if [ -z "${TRIAL_ALLOW_DOMAINS+x}" ]; then
  TRIAL_ALLOW_DOMAINS=$(cat <<'EOF'
api.anthropic.com
api.fireworks.ai
registry.npmjs.org
pi.dev
github.com
codeload.github.com
raw.githubusercontent.com
proxy.golang.org
sum.golang.org
storage.googleapis.com
go.dev
dl.google.com
deb.debian.org
security.debian.org
registry-1.docker.io
auth.docker.io
registry.hub.docker.com
production.cloudflare.docker.com
cdn.playwright.dev
playwright.azureedge.net
playwright.download.prss.microsoft.com
EOF
)
fi

if [ -z "$TRIAL_SESSION_LABEL" ]; then
  TRIAL_SESSION_LABEL="still-m15-$(date -u +%Y%m%dT%H%M%SZ)-$$"
fi
SESSION_ID=$TRIAL_SESSION_LABEL
MACHINE_NAME="still-m15-$(date -u +%Y%m%d%H%M%S)-$$"

printf '%s' "$SESSION_ID" | grep -Eq '^[A-Za-z0-9_.:-]+$' ||
  die "TRIAL_SESSION_LABEL must match [A-Za-z0-9_.:-]+"
[ "${#SESSION_ID}" -le 512 ] ||
  die "TRIAL_SESSION_LABEL must be at most 512 characters"
printf '%s' "$MACHINE_NAME" | grep -Eq '^[a-z0-9][a-z0-9-]{0,62}$' ||
  die "generated machine name is invalid: $MACHINE_NAME"

DELETE_AFTER_SECONDS=$(parse_duration_seconds "$TRIAL_DELETE_AFTER") ||
  die "TRIAL_DELETE_AFTER must be a duration like 4h, 90m or 3600s"
[ "$DELETE_AFTER_SECONDS" -ge 60 ] && [ "$DELETE_AFTER_SECONDS" -le 86400 ] ||
  die "TRIAL_DELETE_AFTER must be between 60s and 24h (InstaBox deleteAfterSeconds 60..86400)"

case "$TRIAL_VCPUS" in ''|*[!0-9]*) die 'TRIAL_VCPUS must be a positive integer' ;; esac
case "$TRIAL_MEM_MIB" in ''|*[!0-9]*) die 'TRIAL_MEM_MIB must be a positive integer' ;; esac
[ "$TRIAL_VCPUS" -ge 1 ] || die 'TRIAL_VCPUS must be >= 1'
[ "$TRIAL_MEM_MIB" -ge 1 ] || die 'TRIAL_MEM_MIB must be >= 1'

case "$TRIAL_TEMPLATE" in ''|*[!A-Za-z0-9@._-]*) die 'TRIAL_TEMPLATE is invalid' ;; esac
printf '%s' "$TRIAL_CLAUDE_MAX_BUDGET_USD" | grep -Eq '^[0-9]+(\.[0-9]+)?$' ||
  die 'TRIAL_CLAUDE_MAX_BUDGET_USD must be a number'
case "$TRIAL_JOB_MAX_WAIT_SECONDS" in ''|*[!0-9]*) die 'TRIAL_JOB_MAX_WAIT_SECONDS must be an integer' ;; esac
case "$TRIAL_STILL_MAX_WAIT_SECONDS" in ''|*[!0-9]*) die 'TRIAL_STILL_MAX_WAIT_SECONDS must be an integer' ;; esac
case "$TRIAL_LONG_JOB_SECONDS" in ''|*[!0-9]*) die 'TRIAL_LONG_JOB_SECONDS must be an integer' ;; esac
[ "$TRIAL_JOB_MAX_WAIT_SECONDS" -gt 0 ] || die 'TRIAL_JOB_MAX_WAIT_SECONDS must be > 0'
[ "$TRIAL_STILL_MAX_WAIT_SECONDS" -gt 0 ] || die 'TRIAL_STILL_MAX_WAIT_SECONDS must be > 0'
if [ "$LONG_JOB_TEST" = 1 ]; then
  [ "$TRIAL_LONG_JOB_SECONDS" -gt 600 ] ||
    die 'TRIAL_LONG_JOB_SECONDS must be > 600 for --long-job-test'
fi
POLL_SLICE_SECONDS=$(parse_duration_seconds "$TRIAL_POLL_SLICE") ||
  die 'TRIAL_POLL_SLICE must be a duration like 60s'
[ "$POLL_SLICE_SECONDS" -gt 0 ] || die 'TRIAL_POLL_SLICE must be > 0'

if [ -n "$TRIAL_AUTO_SUSPEND" ]; then
  AUTO_SUSPEND_SECONDS=$(parse_duration_seconds "$TRIAL_AUTO_SUSPEND") ||
    die 'TRIAL_AUTO_SUSPEND must be a duration like 30m or 0'
fi

# Allowlist validation.
domain_count=0
for d in $TRIAL_ALLOW_DOMAINS; do
  printf '%s' "$d" |
    grep -Eq '^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$' ||
    die "invalid allow domain: $d"
  domain_count=$((domain_count + 1))
done
[ "$domain_count" -ge 1 ] || die 'TRIAL_ALLOW_DOMAINS must contain at least one domain'
[ "$domain_count" -le 100 ] || die 'InstaBox allows at most 100 domains per network policy'

cidr_count=0
for c in $TRIAL_ALLOW_CIDRS; do
  printf '%s' "$c" | grep -Eq '^[0-9a-fA-F:.]+(/[0-9]{1,3})?$' ||
    die "invalid allow CIDR: $c"
  cidr_count=$((cidr_count + 1))
done
[ "$cidr_count" -le 50 ] || die 'InstaBox allows at most 50 CIDRs per network policy'

[ -n "$TRIAL_ALLOWED_URLS" ] || die 'TRIAL_ALLOWED_URLS must not be empty'
[ -n "$TRIAL_BLOCKED_URLS" ] || die 'TRIAL_BLOCKED_URLS must not be empty'
for u in $TRIAL_ALLOWED_URLS; do
  case "$u" in https://*) ;; *) die "allowed URL must start with https://: $u" ;; esac
done
for u in $TRIAL_BLOCKED_URLS; do
  case "$u" in https://*) ;; *) die "blocked URL must start with https://: $u" ;; esac
  bh=$(printf '%s' "$u" | sed 's#^https://##; s#/.*$##; s#:.*$##')
  for ad in $TRIAL_ALLOW_DOMAINS; do
    case "$ad" in
      "$bh") die "blocked URL host $bh is also in TRIAL_ALLOW_DOMAINS" ;;
      \*.*)
        suffix=${ad#\*.}
        case "$bh" in
          *."$suffix") die "blocked URL host $bh matches allow domain $ad" ;;
        esac
        ;;
    esac
  done
done

# Secrets validation.
case "$TRIAL_SECRETS" in
  '') SECRETS="$TRIAL_ANTHROPIC_SECRET,$TRIAL_FIREWORKS_SECRET" ;;
  *) SECRETS=$TRIAL_SECRETS ;;
esac

validate_secret_name() {
  printf '%s' "$1" | grep -Eq '^[A-Za-z_][A-Za-z0-9_]{0,127}$' ||
    die "invalid secret/environment variable name: $1"
}
validate_secret_name "$TRIAL_ANTHROPIC_SECRET"
validate_secret_name "$TRIAL_FIREWORKS_SECRET"
validate_secret_name "$TRIAL_RUNNER_SECRET"
if [ "$SECRETS" != all ]; then
  for s in $(printf '%s' "$SECRETS" | tr ',' ' '); do
    validate_secret_name "$s"
  done
  case ",$SECRETS," in
    *",$TRIAL_ANTHROPIC_SECRET,"*) ;;
    *) die "TRIAL_SECRETS must include $TRIAL_ANTHROPIC_SECRET" ;;
  esac
  case ",$SECRETS," in
    *",$TRIAL_FIREWORKS_SECRET,"*) ;;
    *) die "TRIAL_SECRETS must include $TRIAL_FIREWORKS_SECRET" ;;
  esac
fi

for f in \
  "$script_dir/runner-path.py" \
  "$script_dir/TICKET.md" \
  "$script_dir/fixture/package.json" \
  "$script_dir/fixture/src/calc.mjs" \
  "$script_dir/fixture/test/calc.test.mjs" \
  "$script_dir/remote/run-claude.sh" \
  "$script_dir/remote/run-pi.sh" \
  "$script_dir/remote/install-pi.sh" \
  "$script_dir/remote/check-secrets.sh" \
  "$script_dir/remote/check-network.sh" \
  "$script_dir/remote/verify-fixture.mjs" \
  "$script_dir/remote/run-still-tests.sh"; do
  [ -f "$f" ] || die "missing required file: $f"
done

if [ -n "$EVIDENCE_DIR_OVERRIDE" ]; then
  EVIDENCE_DIR=$EVIDENCE_DIR_OVERRIDE
else
  EVIDENCE_DIR="$TRIAL_EVIDENCE_ROOT/$SESSION_ID"
fi
[ -n "$EVIDENCE_DIR" ] || die 'evidence directory must not be empty'

runner_path() {
  TRIAL_RUNNER_SECRET=$TRIAL_RUNNER_SECRET TRIAL_CLAUDE_MODEL=$TRIAL_CLAUDE_MODEL \
    TRIAL_CLAUDE_MAX_BUDGET_USD=$TRIAL_CLAUDE_MAX_BUDGET_USD \
    python3 -I "$script_dir/runner-path.py" --label "$SESSION_ID" --evidence "$EVIDENCE_DIR/runner-path" "$@"
}

render_dry_run() {
  echo 'M15 InstaBox trial (dry run; no InstaBox or network calls)'
  echo "  session=$SESSION_ID"
  echo "  machine_name=$MACHINE_NAME"
  echo "  template=$TRIAL_TEMPLATE"
  echo "  spec=${TRIAL_VCPUS} vCPU / ${TRIAL_MEM_MIB} MiB"
  echo "  delete_after=$TRIAL_DELETE_AFTER (${DELETE_AFTER_SECONDS}s)"
  if [ -n "$TRIAL_AUTO_SUSPEND" ]; then
    echo "  auto_suspend=$TRIAL_AUTO_SUSPEND (${AUTO_SUSPEND_SECONDS}s)"
  else
    echo '  auto_suspend=plan default (30m on Free)'
  fi
  echo "  metadata=session=$SESSION_ID,trial=m15,managed-by=still-ops"
  echo "  secrets=$SECRETS (vault disabled)"
  echo "  allow_domains ($domain_count): $(printf '%s' "$TRIAL_ALLOW_DOMAINS" | tr '\n' ' ')"
  echo "  allow_cidrs ($cidr_count): ${TRIAL_ALLOW_CIDRS:-none}"
  echo "  allowed_urls=$TRIAL_ALLOWED_URLS"
  echo "  blocked_urls=$TRIAL_BLOCKED_URLS"
  echo "  claude_model=$TRIAL_CLAUDE_MODEL budget_usd=$TRIAL_CLAUDE_MAX_BUDGET_USD"
  echo "  pi_model=$TRIAL_PI_MODEL package=$TRIAL_PI_PACKAGE"
  echo "  still_tests=$WITH_STILL_TESTS long_job_test=$LONG_JOB_TEST (${TRIAL_LONG_JOB_SECONDS}s)"
  echo "  delete_at_end=$DELETE_AT_END"
  echo "  evidence_dir=$EVIDENCE_DIR"
  echo '  cost_formula=runtime_seconds/3600 * (vcpus*0.004 + memGiB*0.00225) + diskGiBHours*0.00011 + egressGiB*0.02'
  echo
  echo 'Steps:'
  if [ "$RUNNER_PATH" = 1 ]; then
    echo "0) Still's own runner path on its own machine, through REST:"
    if command -v python3 >/dev/null 2>&1; then
      runner_path --dry-run
    else
      echo '  python3 not found; a real run needs it or --skip-runner-path'
    fi
  fi
  [ "$MAIN_TRIAL" = 1 ] || return 0
  echo '1) create machine (session label + auto-delete):'
  set -- create \
    --name "$MACHINE_NAME" \
    --template "$TRIAL_TEMPLATE" \
    --vcpus "$TRIAL_VCPUS" \
    --mem-mib "$TRIAL_MEM_MIB" \
    --meta "session=$SESSION_ID" \
    --meta 'trial=m15' \
    --meta 'managed-by=still-ops' \
    --delete-after "$TRIAL_DELETE_AFTER" \
    --no-vault \
    --secrets "$SECRETS" \
    --json
  if [ -n "$TRIAL_AUTO_SUSPEND" ]; then
    set -- "$@" --auto-suspend "$TRIAL_AUTO_SUSPEND"
  fi
  for d in $TRIAL_ALLOW_DOMAINS; do
    set -- "$@" --allow-domain "$d"
  done
  for c in $TRIAL_ALLOW_CIDRS; do
    set -- "$@" --allow-cidr "$c"
  done
  print_cmd "$INSTABOX_BIN" "$@"
  echo '2) copy fixture, ticket and helper scripts in:'
  print_cmd "$INSTABOX_BIN" get "$MACHINE_NAME" --json
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' -- mkdir -p /data/home/trial/claude/repo /data/home/trial/pi/repo /data/home/trial/scripts
  print_cmd "$INSTABOX_BIN" push '<machine-id>' "$script_dir/fixture/" /data/home/trial/claude/repo --all
  print_cmd "$INSTABOX_BIN" push '<machine-id>' "$script_dir/fixture/" /data/home/trial/pi/repo --all
  print_cmd "$INSTABOX_BIN" push '<machine-id>' "$script_dir/TICKET.md" /data/home/trial/ticket.md
  print_cmd "$INSTABOX_BIN" push '<machine-id>' "$script_dir/remote/" /data/home/trial/scripts --all
  echo '3) hidden AI key and network policy checks:'
  print_cmd "$INSTABOX_BIN" secrets push '<machine-id>'
  print_cmd "$INSTABOX_BIN" secrets show '<machine-id>' --json
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' -- bash /data/home/trial/scripts/check-secrets.sh "$TRIAL_ANTHROPIC_SECRET" "$TRIAL_FIREWORKS_SECRET"
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' -- bash /data/home/trial/scripts/check-network.sh $TRIAL_ALLOWED_URLS --blocked $TRIAL_BLOCKED_URLS
  echo '4) install Pi if missing:'
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' --env "PI_PACKAGE=$TRIAL_PI_PACKAGE" --timeout 300 -- bash /data/home/trial/scripts/install-pi.sh
  echo '5) run Claude Code in the background and read its job log:'
  print_cmd "$INSTABOX_BIN" exec --background '<machine-id>' --cwd /data/home/trial/claude/repo \
    --env 'REPO=/data/home/trial/claude/repo' \
    --env 'TICKET_FILE=/data/home/trial/ticket.md' \
    --env "CLAUDE_MODEL=$TRIAL_CLAUDE_MODEL" \
    --env "CLAUDE_MAX_BUDGET_USD=$TRIAL_CLAUDE_MAX_BUDGET_USD" \
    --json -- bash /data/home/trial/scripts/run-claude.sh
  print_cmd "$INSTABOX_BIN" jobs wait '<machine-id>' '<job-id>' --timeout "$TRIAL_POLL_SLICE"
  print_cmd "$INSTABOX_BIN" jobs logs '<machine-id>' '<job-id>'
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' --cwd /data/home/trial/claude/repo -- node /data/home/trial/scripts/verify-fixture.mjs
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' --cwd /data/home/trial/claude/repo -- node --test
  print_cmd "$INSTABOX_BIN" pull '<machine-id>' /data/home/trial/claude/repo "$EVIDENCE_DIR/claude"
  echo '6) run Pi in the background and read its job log:'
  print_cmd "$INSTABOX_BIN" exec --background '<machine-id>' --cwd /data/home/trial/pi/repo \
    --env 'REPO=/data/home/trial/pi/repo' \
    --env 'TICKET_FILE=/data/home/trial/ticket.md' \
    --env "PI_MODEL=$TRIAL_PI_MODEL" \
    --json -- bash /data/home/trial/scripts/run-pi.sh
  print_cmd "$INSTABOX_BIN" jobs wait '<machine-id>' '<job-id>' --timeout "$TRIAL_POLL_SLICE"
  print_cmd "$INSTABOX_BIN" jobs logs '<machine-id>' '<job-id>'
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' --cwd /data/home/trial/pi/repo -- node /data/home/trial/scripts/verify-fixture.mjs
  print_cmd "$INSTABOX_BIN" exec '<machine-id>' --cwd /data/home/trial/pi/repo -- node --test
  print_cmd "$INSTABOX_BIN" pull '<machine-id>' /data/home/trial/pi/repo "$EVIDENCE_DIR/pi"
  if [ "$LONG_JOB_TEST" = 1 ]; then
    echo '7) optional >10-minute background job test:'
    print_cmd "$INSTABOX_BIN" exec --background '<machine-id>' --cwd /data/home --json -- sh -c "sleep $TRIAL_LONG_JOB_SECONDS; echo long-job-ok"
    print_cmd "$INSTABOX_BIN" jobs wait '<machine-id>' '<job-id>' --timeout "$TRIAL_POLL_SLICE"
  fi
  if [ "$WITH_STILL_TESTS" = 1 ]; then
    echo '8) optional Still tests inside machine (PostgreSQL + Playwright):'
    print_cmd "$INSTABOX_BIN" exec '<machine-id>' -- mkdir -p /data/home/still
    print_cmd "$INSTABOX_BIN" push '<machine-id>' "$repo_root/" /data/home/still --all
    print_cmd "$INSTABOX_BIN" exec --background '<machine-id>' --cwd /data/home/still --json -- bash /data/home/trial/scripts/run-still-tests.sh
    print_cmd "$INSTABOX_BIN" jobs wait '<machine-id>' '<job-id>' --timeout "$TRIAL_POLL_SLICE"
  fi
  echo '9) record machine, duration and usage/cost:'
  print_cmd "$INSTABOX_BIN" get '<machine-id>' --json
  print_cmd "$INSTABOX_BIN" usage --json
  print_cmd curl -sS -H 'X-API-Key: <INSTABOX_API_KEY>' "${INSTABOX_API_URL:-https://api.instabox.sh}/v1/machines/<machine-id>/usage"
  echo '10) cleanup (explicit only):'
  if [ "$DELETE_AT_END" = 1 ]; then
    print_cmd "$INSTABOX_BIN" rm '<machine-id>' --yes
  else
    echo "  # machine is left running; auto-delete at deleteAt (${DELETE_AFTER_SECONDS}s from create)"
    print_cmd "$INSTABOX_BIN" rm '<machine-id>' --yes
  fi
}

if [ "$DRY_RUN" = 1 ]; then
  render_dry_run
  exit 0
fi

# Real-run prerequisites.
if [ "$RUNNER_PATH" = 1 ]; then
  command -v python3 >/dev/null 2>&1 || die 'the runner path needs python3 (or pass --skip-runner-path)'
  [ -n "${INSTABOX_API_KEY:-}" ] || die 'the runner path needs INSTABOX_API_KEY (or pass --skip-runner-path)'
fi
if [ "$MAIN_TRIAL" = 0 ]; then
  runner_path
  exit 0
fi
command -v "$INSTABOX_BIN" >/dev/null 2>&1 ||
  die "instabox CLI not found (install with npx instabox@latest or set INSTABOX_BIN)"
if [ -z "${INSTABOX_API_KEY:-}" ] &&
  [ ! -f "${XDG_CONFIG_HOME:-${HOME:-}/.config}/instabox/credentials.json" ]; then
  die 'Set INSTABOX_API_KEY or sign in with the InstaBox CLI first'
fi
command -v curl >/dev/null 2>&1 || die 'curl is required'
if ! command -v jq >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
  die 'jq or python3 is required to read JSON output'
fi

mkdir -p "$EVIDENCE_DIR"
SUMMARY="$EVIDENCE_DIR/summary.txt"
START_EPOCH=$(date +%s)
MACHINE_ID=""
# 1 while a create request may have made a machine whose ID is not known.
CREATE_OPEN=0
DELETE_AT="unknown"
FAILURES=""

{
  echo 'M15 InstaBox trial'
  echo "session=$SESSION_ID"
  echo "machine_name=$MACHINE_NAME"
  echo "template=$TRIAL_TEMPLATE"
  echo "spec=${TRIAL_VCPUS}vcpu/${TRIAL_MEM_MIB}MiB"
  echo "delete_after=$TRIAL_DELETE_AFTER (${DELETE_AFTER_SECONDS}s)"
  echo "secrets=$SECRETS"
  echo "started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "evidence_dir=$EVIDENCE_DIR"
} > "$SUMMARY"

finalize() {
  final_rc=$?
  trap - EXIT HUP INT TERM
  set +e
  if [ "${DRY_RUN:-0}" = 0 ]; then
    end_epoch=$(date +%s)
    duration=$((end_epoch - ${START_EPOCH:-$end_epoch}))
    if [ -n "${SUMMARY:-}" ] && [ -d "${EVIDENCE_DIR:-}" ]; then
      {
        echo "finished_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        echo "duration_seconds=$duration"
        echo "exit_code=$final_rc"
        if [ -n "${MACHINE_ID:-}" ]; then
          echo "machine_id=$MACHINE_ID"
        fi
      } >> "$SUMMARY"
    fi
    if [ -n "${MACHINE_ID:-}" ]; then
      if [ "${DELETE_AT_END:-0}" = 1 ]; then
        echo "Deleting machine $MACHINE_ID (explicit --delete-at-end) ..."
        if "$INSTABOX_BIN" rm "$MACHINE_ID" --yes; then
          echo "Deleted machine $MACHINE_ID"
          [ -n "${SUMMARY:-}" ] && echo "cleanup=deleted machine_id=$MACHINE_ID" >> "$SUMMARY"
        else
          echo "Cleanup failed; delete manually: $INSTABOX_BIN rm $MACHINE_ID --yes" >&2
          [ -n "${SUMMARY:-}" ] && echo "cleanup=failed machine_id=$MACHINE_ID" >> "$SUMMARY"
          if [ "$final_rc" -eq 0 ]; then
            final_rc=1
          fi
        fi
      else
        echo "Machine left for inspection: $MACHINE_ID (auto-delete deleteAt=$DELETE_AT)" >&2
        echo "Delete now: $0 --cleanup $MACHINE_ID" >&2
        [ -n "${SUMMARY:-}" ] &&
          echo "cleanup=offered machine_id=$MACHINE_ID delete_at=$DELETE_AT" >> "$SUMMARY"
      fi
    elif [ "${CREATE_OPEN:-0}" = 1 ]; then
      {
        echo "InstaBox may have created machine $MACHINE_NAME, and it can take the only place of a Free plan."
        echo "Look for it in the InstaBox dashboard (metadata session=$SESSION_ID, trial=m15) or run: $INSTABOX_BIN get $MACHINE_NAME --json"
        echo "Delete it with: $INSTABOX_BIN rm ID --yes"
        echo "Otherwise it deletes itself $TRIAL_DELETE_AFTER after it was created."
      } >&2
      [ -n "${SUMMARY:-}" ] && echo "cleanup=unknown machine_name=$MACHINE_NAME" >> "$SUMMARY"
    fi
  fi
  exit "$final_rc"
}

# These codes prove that InstaBox refused to create a machine. Others, such as
# rate_limited or missing_scope, can also come from the CLI's later look at a
# machine that is already being created.
create_refused() {
  grep -Eqw 'bad_request|unknown_field|feature_disabled|quota_exceeded|concurrency_limit|no_capacity|credit_exhausted|invalid_key|revoked_key' \
    "$EVIDENCE_DIR/create.json" "$EVIDENCE_DIR/create-error.txt"
}

trap finalize EXIT
trap 'exit 130' HUP INT TERM

wait_job() {
  wj_job=$1
  wj_log=$2
  wj_label=$3
  wj_max=$4
  wj_start=$(date +%s)
  wj_deadline=$((wj_start + wj_max))
  wj_rc=0
  while :; do
    if "$INSTABOX_BIN" jobs wait "$MACHINE_ID" "$wj_job" --timeout "$TRIAL_POLL_SLICE" >/dev/null 2>&1; then
      wj_rc=0
    else
      wj_rc=$?
    fi
    "$INSTABOX_BIN" jobs logs "$MACHINE_ID" "$wj_job" > "$wj_log" 2>&1 || true
    # 124 means the wait slice timed out; 75 means the machine did not answer.
    # Both leave the job running, so keep waiting within the outer deadline.
    if [ "$wj_rc" -ne 124 ] && [ "$wj_rc" -ne 75 ]; then
      break
    fi
    wj_now=$(date +%s)
    if [ "$wj_now" -ge "$wj_deadline" ]; then
      echo "Timed out waiting for $wj_label after ${wj_max}s; killing job $wj_job" >&2
      "$INSTABOX_BIN" jobs kill "$MACHINE_ID" "$wj_job" >/dev/null 2>&1 || true
      wj_rc=124
      break
    fi
    echo "[$wj_label] still running after $((wj_now - wj_start))s; log snapshot: $wj_log" >&2
  done
  "$INSTABOX_BIN" jobs logs "$MACHINE_ID" "$wj_job" > "$wj_log" 2>&1 || true
  return "$wj_rc"
}

if [ "$RUNNER_PATH" = 1 ]; then
  # First, and with its machine deleted again: the Free plan allows only one.
  echo "Running Still's own runner path ..."
  if runner_path; then
    echo 'runner_path=passed' >> "$SUMMARY"
  else
    echo 'runner_path=failed' >> "$SUMMARY"
    FAILURES="${FAILURES}runner-path "
  fi
fi

echo "Creating machine $MACHINE_NAME (${TRIAL_VCPUS} vCPU / ${TRIAL_MEM_MIB} MiB, delete-after $TRIAL_DELETE_AFTER) ..."
set -- create \
  --name "$MACHINE_NAME" \
  --template "$TRIAL_TEMPLATE" \
  --vcpus "$TRIAL_VCPUS" \
  --mem-mib "$TRIAL_MEM_MIB" \
  --meta "session=$SESSION_ID" \
  --meta 'trial=m15' \
  --meta 'managed-by=still-ops' \
  --delete-after "$TRIAL_DELETE_AFTER" \
  --no-vault \
  --secrets "$SECRETS" \
  --json
if [ -n "$TRIAL_AUTO_SUSPEND" ]; then
  set -- "$@" --auto-suspend "$TRIAL_AUTO_SUSPEND"
fi
for d in $TRIAL_ALLOW_DOMAINS; do
  set -- "$@" --allow-domain "$d"
done
for c in $TRIAL_ALLOW_CIDRS; do
  set -- "$@" --allow-cidr "$c"
done
CREATE_OPEN=1
create_rc=0
"$INSTABOX_BIN" "$@" > "$EVIDENCE_DIR/create.json" 2> "$EVIDENCE_DIR/create-error.txt" || create_rc=$?
cat "$EVIDENCE_DIR/create-error.txt" >&2
if [ "$create_rc" -ne 0 ]; then
  # A machine named by the answer still needs cleanup, even if the CLI also
  # printed a refusal code.
  MACHINE_ID=$(json_path "$EVIDENCE_DIR/create.json" 'machineId' || true)
  if [ -z "$MACHINE_ID" ] && create_refused; then
    CREATE_OPEN=0
  fi
  echo "trial: instabox create failed with exit code $create_rc" >&2
  exit "$create_rc"
fi

MACHINE_ID=$(json_path "$EVIDENCE_DIR/create.json" 'machineId' || true)
if [ -z "$MACHINE_ID" ]; then
  MACHINE_ID=$(json_path "$EVIDENCE_DIR/create.json" 'id' || true)
fi
if ! "$INSTABOX_BIN" get "$MACHINE_NAME" --json > "$EVIDENCE_DIR/machine.json" 2>&1; then
  if [ -n "$MACHINE_ID" ]; then
    "$INSTABOX_BIN" get "$MACHINE_ID" --json > "$EVIDENCE_DIR/machine.json" 2>&1 || true
  fi
fi
if [ -z "$MACHINE_ID" ]; then
  MACHINE_ID=$(json_path "$EVIDENCE_DIR/machine.json" 'id' || true)
fi
[ -n "$MACHINE_ID" ] || die "could not determine machine id; inspect $EVIDENCE_DIR"
DELETE_AT=$(json_path "$EVIDENCE_DIR/machine.json" 'deleteAt' || true)
[ -n "$DELETE_AT" ] || DELETE_AT=unknown
echo "machine_id=$MACHINE_ID" >> "$SUMMARY"
echo "delete_at=$DELETE_AT" >> "$SUMMARY"
echo "Machine id: $MACHINE_ID (deleteAt=$DELETE_AT)"

echo 'Copying fixture, ticket and helper scripts into the machine ...'
"$INSTABOX_BIN" exec "$MACHINE_ID" -- mkdir -p \
  /data/home/trial/claude/repo \
  /data/home/trial/pi/repo \
  /data/home/trial/scripts
# --all includes untracked files in this git work tree (fixture and remote are new).
"$INSTABOX_BIN" push "$MACHINE_ID" "$script_dir/fixture/" /data/home/trial/claude/repo --all
"$INSTABOX_BIN" push "$MACHINE_ID" "$script_dir/fixture/" /data/home/trial/pi/repo --all
"$INSTABOX_BIN" push "$MACHINE_ID" "$script_dir/TICKET.md" /data/home/trial/ticket.md
"$INSTABOX_BIN" push "$MACHINE_ID" "$script_dir/remote/" /data/home/trial/scripts --all

echo 'Checking hidden AI key placeholders and proxy delivery ...'
"$INSTABOX_BIN" secrets push "$MACHINE_ID" > "$EVIDENCE_DIR/secrets-push.json" 2>&1 || true
if ! "$INSTABOX_BIN" secrets show "$MACHINE_ID" --json > "$EVIDENCE_DIR/secrets-show.json" 2>&1; then
  "$INSTABOX_BIN" secrets show "$MACHINE_ID" > "$EVIDENCE_DIR/secrets-show.json" 2>&1 || true
fi

secret_ok=0
secret_attempt=1
while [ "$secret_attempt" -le 4 ]; do
  set +e
  "$INSTABOX_BIN" exec "$MACHINE_ID" -- bash /data/home/trial/scripts/check-secrets.sh \
    "$TRIAL_ANTHROPIC_SECRET" "$TRIAL_FIREWORKS_SECRET" \
    > "$EVIDENCE_DIR/secrets-check.txt" 2>&1
  secret_rc=$?
  set -e
  if [ "$secret_rc" -eq 0 ]; then
    secret_ok=1
    break
  fi
  echo "Secret check not ready (attempt $secret_attempt/4):" >&2
  cat "$EVIDENCE_DIR/secrets-check.txt" >&2 || true
  [ "$secret_attempt" -lt 4 ] || break
  "$INSTABOX_BIN" secrets push "$MACHINE_ID" >/dev/null 2>&1 || true
  sleep 3
  secret_attempt=$((secret_attempt + 1))
done
[ "$secret_ok" -eq 1 ] ||
  die "hidden-key check failed (see $EVIDENCE_DIR/secrets-check.txt)"

local_a_hash=""
if [ -n "${TRIAL_ANTHROPIC_KEY_SHA256:-}" ]; then
  local_a_hash=$TRIAL_ANTHROPIC_KEY_SHA256
elif [ -n "${ANTHROPIC_API_KEY:-}" ]; then
  local_a_hash=$(hash_string "$ANTHROPIC_API_KEY" 2>/dev/null || true)
fi
local_f_hash=""
if [ -n "${TRIAL_FIREWORKS_KEY_SHA256:-}" ]; then
  local_f_hash=$TRIAL_FIREWORKS_KEY_SHA256
elif [ -n "${FIREWORKS_API_KEY:-}" ]; then
  local_f_hash=$(hash_string "$FIREWORKS_API_KEY" 2>/dev/null || true)
fi

remote_a_hash=$(sed -n "s/^OK $TRIAL_ANTHROPIC_SECRET .*sha256=\([0-9a-f][0-9a-f]*\).*/\1/p" \
  "$EVIDENCE_DIR/secrets-check.txt" | head -n 1)
remote_f_hash=$(sed -n "s/^OK $TRIAL_FIREWORKS_SECRET .*sha256=\([0-9a-f][0-9a-f]*\).*/\1/p" \
  "$EVIDENCE_DIR/secrets-check.txt" | head -n 1)
printf '%s' "$remote_a_hash" | grep -Eq '^[0-9a-f]{64}$' ||
  die "could not read placeholder hash for $TRIAL_ANTHROPIC_SECRET"
printf '%s' "$remote_f_hash" | grep -Eq '^[0-9a-f]{64}$' ||
  die "could not read placeholder hash for $TRIAL_FIREWORKS_SECRET"
if [ -n "$local_a_hash" ] && [ "$local_a_hash" = "$remote_a_hash" ]; then
  die "FAIL $TRIAL_ANTHROPIC_SECRET inside machine matches the real key hash"
fi
if [ -n "$local_f_hash" ] && [ "$local_f_hash" = "$remote_f_hash" ]; then
  die "FAIL $TRIAL_FIREWORKS_SECRET inside machine matches the real key hash"
fi
secrets_proxy_state=$(json_path "$EVIDENCE_DIR/secrets-show.json" 'proxy.state' || true)
if [ -n "$local_a_hash" ] || [ -n "$local_f_hash" ]; then
  hash_compare_state=checked
else
  hash_compare_state=not_configured
fi
echo "secrets_check=passed" >> "$SUMMARY"
echo "secrets_proxy_state=${secrets_proxy_state:-unknown}" >> "$SUMMARY"
echo "secrets_hash_compare=$hash_compare_state" >> "$SUMMARY"
echo 'Hidden-key placeholder check passed.'

echo 'Checking outbound network allowlist ...'
set +e
"$INSTABOX_BIN" exec "$MACHINE_ID" -- bash /data/home/trial/scripts/check-network.sh \
  $TRIAL_ALLOWED_URLS --blocked $TRIAL_BLOCKED_URLS \
  > "$EVIDENCE_DIR/network-check.txt" 2>&1
network_rc=$?
set -e
cat "$EVIDENCE_DIR/network-check.txt"
[ "$network_rc" -eq 0 ] ||
  die "network policy check failed (see $EVIDENCE_DIR/network-check.txt)"
echo 'network_check=passed' >> "$SUMMARY"
if ! "$INSTABOX_BIN" network "$MACHINE_ID" --json > "$EVIDENCE_DIR/network-policy.json" 2>&1; then
  "$INSTABOX_BIN" network "$MACHINE_ID" > "$EVIDENCE_DIR/network-policy.json" 2>&1 || true
fi

echo "Installing Pi ($TRIAL_PI_PACKAGE) ..."
if ! "$INSTABOX_BIN" exec "$MACHINE_ID" \
  --env "PI_PACKAGE=$TRIAL_PI_PACKAGE" --timeout 300 -- \
  bash /data/home/trial/scripts/install-pi.sh \
  > "$EVIDENCE_DIR/pi-install.log" 2>&1; then
  cat "$EVIDENCE_DIR/pi-install.log" >&2
  die "Pi installation failed (see $EVIDENCE_DIR/pi-install.log)"
fi

# Claude Code
echo 'Starting Claude Code in the background ...'
"$INSTABOX_BIN" exec --background "$MACHINE_ID" \
  --cwd /data/home/trial/claude/repo \
  --env 'REPO=/data/home/trial/claude/repo' \
  --env 'TICKET_FILE=/data/home/trial/ticket.md' \
  --env "CLAUDE_MODEL=$TRIAL_CLAUDE_MODEL" \
  --env "CLAUDE_MAX_BUDGET_USD=$TRIAL_CLAUDE_MAX_BUDGET_USD" \
  --json -- bash /data/home/trial/scripts/run-claude.sh \
  > "$EVIDENCE_DIR/claude-job.json"
claude_job=$(json_path "$EVIDENCE_DIR/claude-job.json" 'jobId' || true)
if [ -z "$claude_job" ]; then
  claude_job=$(tr -d '\r\n' < "$EVIDENCE_DIR/claude-job.json" 2>/dev/null || true)
fi
[ -n "$claude_job" ] || die "could not start Claude background job (see $EVIDENCE_DIR/claude-job.json)"
echo "claude_job=$claude_job" >> "$SUMMARY"
if wait_job "$claude_job" "$EVIDENCE_DIR/claude.log" claude "$TRIAL_JOB_MAX_WAIT_SECONDS"; then
  claude_rc=0
else
  claude_rc=$?
fi
claude_verify_rc=0
"$INSTABOX_BIN" exec "$MACHINE_ID" --cwd /data/home/trial/claude/repo -- \
  node /data/home/trial/scripts/verify-fixture.mjs \
  > "$EVIDENCE_DIR/claude-verify.txt" 2>&1 || claude_verify_rc=$?
claude_test_rc=0
"$INSTABOX_BIN" exec "$MACHINE_ID" --cwd /data/home/trial/claude/repo -- \
  node --test > "$EVIDENCE_DIR/claude-test.txt" 2>&1 || claude_test_rc=$?
if [ "$claude_rc" -ne 0 ] || [ "$claude_verify_rc" -ne 0 ] || [ "$claude_test_rc" -ne 0 ]; then
  echo "Claude check failed: agent=$claude_rc verify=$claude_verify_rc test=$claude_test_rc" >&2
  FAILURES="${FAILURES}claude "
fi
echo "claude_agent_exit=$claude_rc claude_verify_exit=$claude_verify_rc claude_test_exit=$claude_test_rc" >> "$SUMMARY"
mkdir -p "$EVIDENCE_DIR/claude"
if "$INSTABOX_BIN" pull "$MACHINE_ID" /data/home/trial/claude/repo "$EVIDENCE_DIR/claude" \
  > "$EVIDENCE_DIR/claude-pull.log" 2>&1; then
  claude_repo_dir="$EVIDENCE_DIR/claude/repo"
  if [ ! -d "$claude_repo_dir" ] && [ -d "$EVIDENCE_DIR/claude/src" ]; then
    claude_repo_dir="$EVIDENCE_DIR/claude"
  fi
  if [ -d "$claude_repo_dir" ]; then
    diff -ru "$script_dir/fixture" "$claude_repo_dir" \
      > "$EVIDENCE_DIR/claude/changes.diff" 2>&1 || true
  fi
else
  echo "Could not pull Claude repo (see $EVIDENCE_DIR/claude-pull.log)" >&2
  FAILURES="${FAILURES}claude-pull "
fi
"$INSTABOX_BIN" jobs ls "$MACHINE_ID" --json > "$EVIDENCE_DIR/jobs-claude.json" 2>&1 || true

# Pi
echo 'Starting Pi in the background ...'
"$INSTABOX_BIN" exec --background "$MACHINE_ID" \
  --cwd /data/home/trial/pi/repo \
  --env 'REPO=/data/home/trial/pi/repo' \
  --env 'TICKET_FILE=/data/home/trial/ticket.md' \
  --env "PI_MODEL=$TRIAL_PI_MODEL" \
  --json -- bash /data/home/trial/scripts/run-pi.sh \
  > "$EVIDENCE_DIR/pi-job.json"
pi_job=$(json_path "$EVIDENCE_DIR/pi-job.json" 'jobId' || true)
if [ -z "$pi_job" ]; then
  pi_job=$(tr -d '\r\n' < "$EVIDENCE_DIR/pi-job.json" 2>/dev/null || true)
fi
[ -n "$pi_job" ] || die "could not start Pi background job (see $EVIDENCE_DIR/pi-job.json)"
echo "pi_job=$pi_job" >> "$SUMMARY"
if wait_job "$pi_job" "$EVIDENCE_DIR/pi.log" pi "$TRIAL_JOB_MAX_WAIT_SECONDS"; then
  pi_rc=0
else
  pi_rc=$?
fi
pi_verify_rc=0
"$INSTABOX_BIN" exec "$MACHINE_ID" --cwd /data/home/trial/pi/repo -- \
  node /data/home/trial/scripts/verify-fixture.mjs \
  > "$EVIDENCE_DIR/pi-verify.txt" 2>&1 || pi_verify_rc=$?
pi_test_rc=0
"$INSTABOX_BIN" exec "$MACHINE_ID" --cwd /data/home/trial/pi/repo -- \
  node --test > "$EVIDENCE_DIR/pi-test.txt" 2>&1 || pi_test_rc=$?
if [ "$pi_rc" -ne 0 ] || [ "$pi_verify_rc" -ne 0 ] || [ "$pi_test_rc" -ne 0 ]; then
  echo "Pi check failed: agent=$pi_rc verify=$pi_verify_rc test=$pi_test_rc" >&2
  FAILURES="${FAILURES}pi "
fi
echo "pi_agent_exit=$pi_rc pi_verify_exit=$pi_verify_rc pi_test_exit=$pi_test_rc" >> "$SUMMARY"
mkdir -p "$EVIDENCE_DIR/pi"
if "$INSTABOX_BIN" pull "$MACHINE_ID" /data/home/trial/pi/repo "$EVIDENCE_DIR/pi" \
  > "$EVIDENCE_DIR/pi-pull.log" 2>&1; then
  pi_repo_dir="$EVIDENCE_DIR/pi/repo"
  if [ ! -d "$pi_repo_dir" ] && [ -d "$EVIDENCE_DIR/pi/src" ]; then
    pi_repo_dir="$EVIDENCE_DIR/pi"
  fi
  if [ -d "$pi_repo_dir" ]; then
    diff -ru "$script_dir/fixture" "$pi_repo_dir" \
      > "$EVIDENCE_DIR/pi/changes.diff" 2>&1 || true
  fi
else
  echo "Could not pull Pi repo (see $EVIDENCE_DIR/pi-pull.log)" >&2
  FAILURES="${FAILURES}pi-pull "
fi
"$INSTABOX_BIN" jobs ls "$MACHINE_ID" --json > "$EVIDENCE_DIR/jobs-pi.json" 2>&1 || true

if [ "$LONG_JOB_TEST" = 1 ]; then
  echo "Running long background job test (${TRIAL_LONG_JOB_SECONDS}s) ..."
  long_start=$(date +%s)
  "$INSTABOX_BIN" exec --background "$MACHINE_ID" --cwd /data/home --json -- \
    sh -c "sleep $TRIAL_LONG_JOB_SECONDS; echo long-job-ok" \
    > "$EVIDENCE_DIR/long-job.json"
  long_job=$(json_path "$EVIDENCE_DIR/long-job.json" 'jobId' || true)
  if [ -z "$long_job" ]; then
    long_job=$(tr -d '\r\n' < "$EVIDENCE_DIR/long-job.json" 2>/dev/null || true)
  fi
  [ -n "$long_job" ] || die "could not start long-job test (see $EVIDENCE_DIR/long-job.json)"
  if wait_job "$long_job" "$EVIDENCE_DIR/long-job.log" long-job "$((TRIAL_LONG_JOB_SECONDS + 900))"; then
    long_rc=0
  else
    long_rc=$?
  fi
  long_end=$(date +%s)
  long_duration=$((long_end - long_start))
  echo "long_job_exit=$long_rc duration_seconds=$long_duration" >> "$SUMMARY"
  if [ "$long_rc" -ne 0 ] || ! grep -q 'long-job-ok' "$EVIDENCE_DIR/long-job.log"; then
    FAILURES="${FAILURES}long-job "
  fi
fi

if [ "$WITH_STILL_TESTS" = 1 ]; then
  echo 'Pushing Still repo and running its tests inside the machine ...'
  "$INSTABOX_BIN" exec "$MACHINE_ID" -- mkdir -p /data/home/still
  "$INSTABOX_BIN" push "$MACHINE_ID" "$repo_root/" /data/home/still --all
  "$INSTABOX_BIN" exec --background "$MACHINE_ID" --cwd /data/home/still --json -- \
    bash /data/home/trial/scripts/run-still-tests.sh \
    > "$EVIDENCE_DIR/still-job.json"
  still_job=$(json_path "$EVIDENCE_DIR/still-job.json" 'jobId' || true)
  if [ -z "$still_job" ]; then
    still_job=$(tr -d '\r\n' < "$EVIDENCE_DIR/still-job.json" 2>/dev/null || true)
  fi
  [ -n "$still_job" ] || die "could not start Still tests (see $EVIDENCE_DIR/still-job.json)"
  if wait_job "$still_job" "$EVIDENCE_DIR/still-tests.log" still-tests "$TRIAL_STILL_MAX_WAIT_SECONDS"; then
    still_rc=0
  else
    still_rc=$?
  fi
  echo "still_tests_exit=$still_rc" >> "$SUMMARY"
  if [ "$still_rc" -ne 0 ]; then
    FAILURES="${FAILURES}still-tests "
  fi
fi

echo 'Recording machine state, duration and usage/cost ...'
"$INSTABOX_BIN" get "$MACHINE_ID" --json > "$EVIDENCE_DIR/machine-final.json" 2>&1 || true
"$INSTABOX_BIN" usage --json > "$EVIDENCE_DIR/usage-account.json" 2>&1 || true
if [ -n "${INSTABOX_API_KEY:-}" ]; then
  api_url=${INSTABOX_API_URL:-https://api.instabox.sh}
  api_url=${api_url%/}
  hdr="$EVIDENCE_DIR/.api-header"
  (umask 077; printf 'X-API-Key: %s\n' "$INSTABOX_API_KEY" > "$hdr")
  curl -sS --max-time 30 -H "@$hdr" \
    "$api_url/v1/machines/$MACHINE_ID/usage" \
    -o "$EVIDENCE_DIR/machine-usage.json" || true
  curl -sS --max-time 30 -H "@$hdr" \
    "$api_url/v1/usage" \
    -o "$EVIDENCE_DIR/usage-api.json" || true
  rm -f "$hdr"
fi
if [ -s "$EVIDENCE_DIR/machine-usage.json" ]; then
  mu_running=$(json_path "$EVIDENCE_DIR/machine-usage.json" 'runningSeconds' || true)
  mu_vcpu=$(json_path "$EVIDENCE_DIR/machine-usage.json" 'vcpuSeconds' || true)
  mu_mem=$(json_path "$EVIDENCE_DIR/machine-usage.json" 'memGiBSeconds' || true)
  mu_disk=$(json_path "$EVIDENCE_DIR/machine-usage.json" 'diskGiBSeconds' || true)
  mu_egress=$(json_path "$EVIDENCE_DIR/machine-usage.json" 'egressBytes' || true)
  if [ -n "$mu_running" ] && [ -n "$mu_vcpu" ] && [ -n "$mu_mem" ]; then
    estimate=$(awk -v vc="$mu_vcpu" -v mem="$mu_mem" -v disk="${mu_disk:-0}" -v eg="${mu_egress:-0}" \
      'BEGIN { printf "runtime_usd=%.6f storage_usd_gross=%.6f egress_usd_gross=%.6f", (vc*0.004 + mem*0.00225)/3600, disk*0.00011/3600, eg/1073741824*0.02 }')
    echo "machine_usage runningSeconds=$mu_running vcpuSeconds=$mu_vcpu memGiBSeconds=$mu_mem diskGiBSeconds=${mu_disk:-0} egressBytes=${mu_egress:-0}" >> "$SUMMARY"
    echo "estimated_cost $estimate" >> "$SUMMARY"
  fi
fi
if [ -s "$EVIDENCE_DIR/usage-account.json" ]; then
  acct_cost=$(json_path "$EVIDENCE_DIR/usage-account.json" 'cost.costUSD' || true)
  if [ -n "$acct_cost" ]; then
    echo "account_costUSD_month_to_date=$acct_cost" >> "$SUMMARY"
  fi
fi

if [ -n "$FAILURES" ]; then
  echo "Trial finished with failures: $FAILURES" >&2
  echo "failures=$FAILURES" >> "$SUMMARY"
  exit 1
fi
echo 'failures=none' >> "$SUMMARY"
echo "Trial passed. Evidence: $EVIDENCE_DIR"
