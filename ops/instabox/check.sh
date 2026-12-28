#!/bin/sh
# Local, non-live checks for the M15 harness. No InstaBox or API calls.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

fail() {
  echo "check: $*" >&2
  exit 1
}

echo '1. shell syntax checks'
for f in "$script_dir"/*.sh "$script_dir"/remote/*.sh; do
  sh -n "$f"
done

echo '2. dry-run renders the default plan without InstaBox'
out=$(sh "$script_dir/trial.sh" --dry-run)
printf '%s\n' "$out" | grep -q 'M15 InstaBox trial (dry run' ||
  fail 'dry-run header missing'
printf '%s\n' "$out" | grep -q 'instabox create' ||
  fail 'create command missing from dry-run'
printf '%s\n' "$out" | grep -q -- '--delete-after' ||
  fail 'auto-delete flag missing from dry-run'
printf '%s\n' "$out" | grep -q -- '--allow-domain' ||
  fail 'network policy flag missing from dry-run'
printf '%s\n' "$out" | grep -q 'exec --background' ||
  fail 'background agent command missing from dry-run'
if command -v python3 >/dev/null 2>&1; then
  printf '%s\n' "$out" | grep -q '"secrets": \["CALVIN_KEY"\]' ||
    fail 'runner path missing from dry-run'
  printf '%s\n' "$out" | grep 'POST /v1/machines' | grep -q '"api.anthropic.com"' ||
    fail 'runner path has no allowlist'
  if printf '%s\n' "$out" | grep 'POST /v1/machines' | grep -Eq 'github|googleapis'; then
    fail 'runner path allows a host that the runner leaves out'
  fi
  only=$(sh "$script_dir/trial.sh" --dry-run --runner-path-only)
  printf '%s\n' "$only" | grep -q 'exec launch.sh' || fail 'runner path steps missing'
  if printf '%s\n' "$only" | grep -q 'instabox create'; then
    fail '--runner-path-only also runs the main trial'
  fi
  if sh "$script_dir/trial.sh" --dry-run --skip-runner-path | grep -q 'launch.sh'; then
    fail '--skip-runner-path still runs the runner path'
  fi
  if INSTABOX_API_KEY='' sh "$script_dir/trial.sh" --runner-path-only >/dev/null 2>&1; then
    fail 'the runner path started without an API key'
  fi
fi
printf '%s\n' "$out" | grep -q 'check-secrets.sh' ||
  fail 'hidden-key check missing from dry-run'
printf '%s\n' "$out" | grep -q 'check-network.sh' ||
  fail 'network check missing from dry-run'
printf '%s\n' "$out" | grep -q 'verify-fixture.mjs' ||
  fail 'fixture verification missing from dry-run'

echo '3. dry-run renders optional flags and cleanup'
out2=$(sh "$script_dir/trial.sh" --dry-run --long-job-test --with-still-tests)
printf '%s\n' "$out2" | grep -q 'long-job-ok' ||
  fail 'long-job test missing from dry-run'
printf '%s\n' "$out2" | grep -q 'run-still-tests.sh' ||
  fail 'Still tests missing from dry-run'
printf '%s\n' "$out2" | grep -q 'push .*/data/home/still --all' ||
  fail 'the dry-run push of Still differs from the real one'
cleanup_out=$(sh "$script_dir/trial.sh" --dry-run --cleanup m_example)
printf '%s\n' "$cleanup_out" | grep -q 'rm m_example --yes' ||
  fail 'cleanup dry-run missing rm command'

echo '4. invalid configuration is rejected in dry-run'
if TRIAL_DELETE_AFTER=1s sh "$script_dir/trial.sh" --dry-run >/dev/null 2>&1; then
  fail 'delete-after below 60s was accepted'
fi
if TRIAL_ALLOWED_URLS=http://example.com sh "$script_dir/trial.sh" --dry-run >/dev/null 2>&1; then
  fail 'non-https allowed URL was accepted'
fi
if TRIAL_BLOCKED_URLS=https://api.anthropic.com sh "$script_dir/trial.sh" --dry-run >/dev/null 2>&1; then
  fail 'blocked URL overlapping allowlist was accepted'
fi
if TRIAL_RUNNER_SECRET=calvin-key sh "$script_dir/trial.sh" --dry-run >/dev/null 2>&1; then
  fail 'a secret name with a hyphen was accepted'
fi
if TRIAL_LONG_JOB_SECONDS=600 sh "$script_dir/trial.sh" --dry-run --long-job-test >/dev/null 2>&1; then
  fail 'long job of 600s was accepted for >10-minute test'
fi

echo '5. the runner path says when a machine may be left behind'
if command -v python3 >/dev/null 2>&1; then
  python3 - "$script_dir/runner-path.py" <<'EOF' || fail 'the runner path is wrong about a machine that may be left behind'
# A local stand-in for InstaBox that only answers the create request.
import http.server
import os
import subprocess
import sys
import tempfile
import threading

KEY = "synthetic-key"


class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        status, body = self.server.reply
        if status:
            self.send_response(status)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        self.close_connection = True

    def log_message(self, *args):
        pass


def error(code):
    return b'{"error":{"code":"%s"}}' % code


server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
threading.Thread(target=server.serve_forever, daemon=True).start()
env = {**os.environ, "INSTABOX_API_KEY": KEY, "INSTABOX_API_URL": f"http://127.0.0.1:{server.server_port}", "NO_PROXY": "127.0.0.1"}
for name, reply, left in (
    ("no answer", (0, b""), True),
    ("server error", (502, b"bad gateway"), True),
    ("timeout", (408, error(b"timeout")), True),
    ("unreadable answer", (202, b"{"), True),
    ("no machine ID", (202, b'{"state":"succeeded"}'), True),
    ("bad request", (400, error(b"bad_request")), False),
    ("plan is full", (429, error(b"quota_exceeded")), False),
    ("no capacity", (503, error(b"no_capacity")), False),
):
    server.reply = reply
    with tempfile.TemporaryDirectory() as evidence:
        run = subprocess.run([sys.executable, sys.argv[1], "--evidence", evidence, "--label", "check"], env=env, capture_output=True, text=True, timeout=30)
        with open(evidence + "/summary.txt", encoding="utf-8") as file:
            summary = file.read()
    out = run.stdout + run.stderr
    hint = "instabox rm ID --yes" in out and "session=check" in out and "machine=unknown" in summary
    if run.returncode != 1 or hint != left or ("machine=unknown" in out) != left or KEY in out + summary or "Traceback" in out:
        sys.exit(f"{name}: {out}")
EOF
else
  echo '   python3 not found; skipping'
fi

echo '6. the main trial says when a machine may be left behind'
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
# A local stand-in for the InstaBox CLI. It never makes a machine.
cat > "$tmp/instabox" <<'EOF'
#!/bin/sh
[ "$1" = create ] || exit 1
case "$FAKE_CREATE" in
  silent) exit 1 ;;
  server) echo 'error: HTTP 502 bad gateway' >&2; exit 1 ;;
  limited) echo 'error: rate_limited' >&2; exit 1 ;;
  unreadable) echo '{' ;;
  no-id) echo '{"state":"succeeded"}' ;;
  stopped) kill -TERM "$PPID"; exit 1 ;;
  known) echo '{"machineId":"m_known"}'; exit 1 ;;
  known-refused) echo '{"machineId":"m_named","state":"failed","error":{"code":"no_capacity"}}'; echo 'quota_exceeded' >&2; exit 1 ;;
  refused) echo '{"error":{"code":"quota_exceeded"}}'; exit 1 ;;
  invalid) echo 'error: bad_request' >&2; exit 1 ;;
esac
EOF
chmod +x "$tmp/instabox"
for reply in silent server limited unreadable no-id stopped known known-refused refused invalid; do
  if FAKE_CREATE=$reply INSTABOX_BIN="$tmp/instabox" INSTABOX_API_KEY=synthetic-key TRIAL_DELETE_AFTER=2h \
    sh "$script_dir/trial.sh" --skip-runner-path --evidence "$tmp/$reply" > "$tmp/out" 2>&1; then
    fail "the trial passed without a machine ($reply)"
  fi
  hint=no
  if grep -q 'rm ID --yes' "$tmp/out" && grep -q 'deletes itself 2h after' "$tmp/out" &&
    grep -q '^cleanup=unknown' "$tmp/$reply/summary.txt"; then
    hint=yes
  fi
  case "$reply" in
    known|known-refused|refused|invalid) want=no ;;
    *) want=yes ;;
  esac
  if [ "$hint" != "$want" ] || { [ "$want" = no ] && grep -q 'may have created' "$tmp/out"; }; then
    cat "$tmp/out" >&2
    fail "the hint about a machine that may be left behind is wrong ($reply)"
  fi
  if grep -rq synthetic-key "$tmp/out" "$tmp/$reply"; then
    fail "the trial printed the API key ($reply)"
  fi
  if [ "$reply" = known ] && ! grep -q -- '--cleanup m_known' "$tmp/out"; then
    fail 'the trial forgot the machine that a failed create named'
  fi
  if [ "$reply" = known-refused ] && ! grep -q -- '--cleanup m_named' "$tmp/out"; then
    fail 'the trial forgot the machine that a failed create named alongside a refusal'
  fi
done
rm -rf "$tmp"

echo '7. fixture fails before the fix and passes after a temporary local fix'
if command -v node >/dev/null 2>&1; then
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT HUP INT TERM
  cp -R "$script_dir/fixture/." "$tmp/"
  if (cd "$tmp" && node --test >/dev/null 2>&1); then
    fail 'fixture should fail before the fix'
  fi
  sed 's/return a - b;/return a + b;/' "$tmp/src/calc.mjs" > "$tmp/src/calc.fixed.mjs"
  mv "$tmp/src/calc.fixed.mjs" "$tmp/src/calc.mjs"
  if ! (cd "$tmp" && node --test >/dev/null 2>&1); then
    fail 'fixture should pass after the fix'
  fi
  if ! (cd "$tmp" && node "$script_dir/remote/verify-fixture.mjs" >/dev/null 2>&1); then
    fail 'hidden fixture verifier should pass after the fix'
  fi
else
  echo '   node not found; skipping fixture runtime test'
fi

echo '8. secret scan of harness files (no real-looking keys)'
if grep -R -n -E 'ibk_[A-Za-z0-9]{20,}|sk-ant-[A-Za-z0-9_-]{12,}|fw_[A-Za-z0-9]{20,}' \
  "$script_dir" --exclude-dir=evidence >/dev/null 2>&1; then
  fail 'found a real-looking key in ops/instabox'
fi

echo 'Local checks passed. Live InstaBox checks require the real environment.'
