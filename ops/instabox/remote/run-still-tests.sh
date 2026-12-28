#!/bin/sh
# Optional heavy check: Still's own tests on 4 CPU / 8 GB inside the machine.
set -eu

cd /data/home/still
ulimit -n 65536 2>/dev/null || true
if command -v sudo >/dev/null 2>&1; then
  sudo sysctl -w fs.inotify.max_user_watches=524288 >/dev/null 2>&1 || true
  sudo sysctl -w fs.inotify.max_user_instances=512 >/dev/null 2>&1 || true
fi

export PLAYWRIGHT_BROWSERS_PATH=/data/home/still/.browsers

echo '== installing web dependencies =='
cd /data/home/still/web
npm ci

echo '== installing Playwright Chromium =='
npx playwright install --no-shell chromium

echo '== make test (Go + web unit tests) =='
cd /data/home/still
make test

echo '== ci/verify-stack.sh (PostgreSQL, object store, fake AI, Playwright) =='
sh ci/verify-stack.sh
