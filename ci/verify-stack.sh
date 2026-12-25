#!/bin/sh
# Use a new project and credentials for every run, including local release checks.
set -eu
cd "$(dirname "$0")/.."
# These two groups exercise enough sign-ins to share a rate-limit window
# on faster machines. Run the continuity cases on their own clean stack.
if [ "$#" -eq 0 ] || [ "${1:-}" = --suite ]; then
    if [ "$#" -gt 0 ]; then shift; fi
    sh ci/verify-stack.sh --focused tests/session-continuity.spec.ts "$@"
    set -- "$@" --grep-invert 'session-continuity\.spec\.ts'
fi

export STILL_TEST_PORT=${STILL_TEST_PORT:-18787}
case "$STILL_TEST_PORT" in
    *[!0-9]*|'') echo 'Expected a numeric STILL_TEST_PORT.' >&2; exit 1 ;;
esac
export STILL_FAKE_AI_PORT=${STILL_FAKE_AI_PORT:-$((STILL_TEST_PORT + 1000))}
case "$STILL_FAKE_AI_PORT" in
    *[!0-9]*|'') echo 'Expected a numeric STILL_FAKE_AI_PORT.' >&2; exit 1 ;;
esac
export STILL_TEST_URL="http://127.0.0.1:$STILL_TEST_PORT"
export STILL_TEST_ORIGIN="$STILL_TEST_URL"
export STILL_TEST_FAKE_AI_URL="http://127.0.0.1:$STILL_FAKE_AI_PORT"
if [ "${STILL_DOCKER_BROWSER:-0}" = 1 ] && [ "${1:-}" != --cache ] && [ "${1:-}" != --dependencies ]; then
    export STILL_TEST_ORIGIN=http://127.0.0.1:8080
fi
# A targeted UI rerun still gets a clean project, migration and private bucket.
# Keep dependency interruption and restart tests in the default release path.
focused=0
if [ "${1:-}" = --cache ] || [ "${1:-}" = --dependencies ]; then
    focused=1
elif [ "${1:-}" = --focused ]; then
    focused=1
    shift
    if [ "$#" -eq 0 ]; then
        echo 'Pass a Playwright file or filter after --focused.' >&2
        exit 1
    fi
fi
override=ci/compose.test.yaml
. ci/isolated.sh

status() {
    code=$(curl --noproxy '*' --silent --show-error --max-time 6 --output /dev/null \
        --write-out '%{http_code}' "$STILL_TEST_URL/$1")
    test "$code" = "$2" || { echo "/$1 expected $2, got $code" >&2; exit 1; }
}

compose build app fakeai
compose up -d --wait --wait-timeout 120 db valkey rustfs fakeai
if [ "$focused" = 1 ]; then
    compose run --rm --no-deps bucket-init
    compose run --rm --no-deps attachment-user
else
    . ci/storage.sh
    compose run --rm --no-deps app migrate
fi
compose run --rm --no-deps app migrate
. ci/seed.sh
compose up -d --no-deps --no-build --wait --wait-timeout 120 app
status healthz 200
status readyz 200

if [ "${1:-}" = --cache ] || [ "${1:-}" = --dependencies ]; then
    . ci/cache-check.sh
    if [ "$1" = --dependencies ]; then . ci/storage-check.sh; fi
    exit 0
fi

if [ "$focused" = 0 ]; then
    # Only interrupt dependencies in this run's isolated project.
    compose stop valkey
    status readyz 200
    compose stop db
    status healthz 200
    status readyz 503
    compose up -d --no-deps --wait --wait-timeout 120 db valkey
    status readyz 200
    compose exec -T app /app/still healthcheck
fi
if [ "${STILL_DOCKER_BROWSER:-0}" = 1 ]; then
    . ci/browser-container.sh
else
    export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-"$root/.browsers"}
    (cd web && npm run test:e2e -- "$@")
fi
