#!/bin/sh
# Use a new project and credentials for every run, including local release checks.
set -eu
cd "$(dirname "$0")/.."
export STILL_TEST_PORT=${STILL_TEST_PORT:-18787}
case "$STILL_TEST_PORT" in
    *[!0-9]*|'') echo 'Expected a numeric STILL_TEST_PORT.' >&2; exit 1 ;;
esac
export STILL_TEST_URL="http://127.0.0.1:$STILL_TEST_PORT"
export STILL_TEST_ORIGIN="$STILL_TEST_URL"
if [ "${STILL_DOCKER_BROWSER:-0}" = 1 ]; then
    export STILL_TEST_ORIGIN=http://127.0.0.1:8080
fi
override=ci/compose.test.yaml
. ci/isolated.sh

status() {
    code=$(curl --noproxy '*' --silent --show-error --max-time 6 --output /dev/null \
        --write-out '%{http_code}' "$STILL_TEST_URL/$1")
    test "$code" = "$2" || { echo "/$1 expected $2, got $code" >&2; exit 1; }
}

compose build app
compose up -d --wait --wait-timeout 120 db valkey rustfs
. ci/storage.sh
compose run --rm --no-deps app migrate
compose run --rm --no-deps app migrate
. ci/seed.sh
compose up -d --no-deps --no-build --wait --wait-timeout 120 app
status healthz 200
status readyz 200

# Only interrupt dependencies in this run's isolated project.
compose stop valkey
status readyz 200
compose stop db
status healthz 200
status readyz 503
compose up -d --no-deps --wait --wait-timeout 120 db valkey
status readyz 200
compose exec -T app /app/still healthcheck
if [ "${STILL_DOCKER_BROWSER:-0}" = 1 ]; then
    . ci/browser-container.sh
else
    export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-"$root/.browsers"}
    (cd web && npm run test:e2e -- "$@")
fi
