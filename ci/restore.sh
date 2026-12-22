#!/bin/sh
# Rehearsal only. No supplied projects, paths, endpoints or credentials.
set +x
set -eu
umask 077
cd "$(dirname "$0")/.."
fail() { echo "$1" >&2; exit 1; }
[ "$#" = 0 ] && [ -z "${project:-}${COMPOSE_PROJECT_NAME:-}" ] || fail 'Expected a new disposable project.'
unset COMPOSE_FILE COMPOSE_ENV_FILES COMPOSE_PROFILES STILL_RUN_LOAD_TESTS NODE_USE_ENV_PROXY
export COMPOSE_DISABLE_ENV_FILE=1 STILL_TEST_URL=http://127.0.0.1:18793
endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
case "${DOCKER_HOST:-$endpoint}" in unix://*) ;; *) fail 'Use a local Docker socket.' ;; esac
case "$endpoint" in unix://*) ;; *) fail 'Use a local Docker context.' ;; esac

override=ci/compose.restore.yaml
. ci/isolated.sh
# Never let the normal down -v trap touch a project on a name collision.
trap 'rm -rf "$scratch"' EXIT
case "$project" in still-test-????????????????) ;; *) fail 'Not an isolated project.' ;; esac
readonly project
label="com.docker.compose.project=$project"
containers=$(docker ps -aq --filter "label=$label")
networks=$(docker network ls -q --filter "label=$label")
volumes=$(docker volume ls -q --filter "name=$project")
images=$(docker image ls -q "$project-app")
[ -z "$containers$networks$volumes$images" ] || fail 'Refusing an existing project.'
trap cleanup EXIT

sql() {
    compose exec -T db psql -XqAt -U postgres -d still -v ON_ERROR_STOP=1 "$@"
}
expect() {
    actual=$(sql -c "$1")
    [ "$actual" = "$2" ] || fail "Restore invariant failed: $1"
}
start_app() {
    compose up -d --no-deps --no-build --wait --wait-timeout 120 app
}
private_bucket() {
    compose run --rm -T --no-deps bucket-init
    compose run --rm -T --no-deps attachment-user
}
# Only the setup account can enumerate the bucket. Transfer a single synthetic
# object as bytes over stdin/stdout; never copy RustFS metadata or credentials.
s3() {
    compose run --rm -T --no-deps --entrypoint /bin/sh bucket-init -ec "$1" sh "$key"
}
manifest() {
    sql -c "SELECT object_key, size, encode(digest,'hex') FROM attachments WHERE state='ready'"
}

compose build app
compose run --rm -T --no-deps --entrypoint /bin/sh db -ec '
    test -z "$(ls -A /backup)" && test -z "$(ls -A "$PGDATA")" || exit 1
    chown postgres:postgres /backup
    chmod 700 /backup
'
compose up -d --wait --wait-timeout 120 db valkey rustfs
private_bucket
compose run --rm -T --no-deps app migrate
. ci/seed.sh
expect "SHOW archive_mode" on
compose exec -T -u postgres db sh -ec '
    pg_basebackup -U postgres -D /backup/base -X stream -c fast
    pg_verifybackup /backup/base
'

# Everything below must arrive through WAL, not the base backup.
start_app
node ci/cache-check.mjs warm "$scratch/report.json"
node ci/storage-check.mjs warm "$scratch/attachment.json"
node ci/restore-check.mjs freeze "$scratch"
compose stop app
expect 'SELECT count(*) FROM attachments' 1
snapshot=$(manifest)
key=${snapshot%%|*}
printf '%s\n' "$key" | grep -Eq '^attachments/[A-Za-z0-9]+$' || fail 'Unexpected synthetic key.'
s3 '
    test "$(aws s3api list-objects-v2 --bucket still-files --no-paginate --query KeyCount --output text)" = 1
    aws s3api get-object --bucket still-files --key "$1" /tmp/object >/dev/null
    cat /tmp/object
' >"$scratch/blob"
hash=$(openssl dgst -sha256 -r "$scratch/blob")
size=$(wc -c <"$scratch/blob" | tr -d ' ')
[ "$snapshot" = "$key|$size|${hash%% *}" ] || fail 'Backup digest or size mismatch.'
sql -c "SELECT pg_create_restore_point('still_freeze')" >/dev/null

# Include the later commit in the archive. Merely replaying to the end must fail.
start_app
node ci/restore-check.mjs later "$scratch"
compose stop app
segment=$(sql -c 'SELECT pg_walfile_name(pg_switch_wal())')
compose exec -T db sh -ec '
    for i in $(seq 1 60); do
        if test -s "/backup/$1"; then exit 0; fi
        sleep 1
    done
    echo "WAL archival timed out" >&2; exit 1
' sh "$segment"
# Drop only disposable containers and networks. Leave source volumes detached.
compose down --timeout 8

# Use the original synthetic .env and app build, but no source data mounts.
# Clean both override configurations even if Compose prunes unused declarations.
finish_target() {
    result=$?
    trap - EXIT
    compose down --volumes --timeout 8 || result=1
    override=ci/compose.restore.yaml
    compose down --volumes --rmi local --timeout 8 || result=1
    rm -rf "$scratch"
    exit "$result"
}
override=ci/restore/target.yaml
trap finish_target EXIT
compose run --rm -T --no-deps --entrypoint /bin/sh db -ec '
    test -z "$(ls -A "$PGDATA")" || exit 1
    cp -a /backup/base/. "$PGDATA/"
    test -s "$PGDATA/PG_VERSION"
    touch "$PGDATA/recovery.signal"
    chown postgres:postgres "$PGDATA" "$PGDATA/recovery.signal"
    chmod 700 "$PGDATA"
'
compose up -d --wait --wait-timeout 120 db valkey rustfs
expect 'SELECT NOT pg_is_in_recovery() AND timeline_id > 1 FROM pg_control_checkpoint()' t
expect "SELECT count(*) FROM memberships WHERE active" 6
expect 'SELECT count(*) FROM totp_factors' 1
expect 'SELECT count(*) FROM login_challenges' 1
expect 'SELECT count(*) FROM account_handoffs WHERE used_at IS NULL AND revoked_at IS NULL' 1
expect 'SELECT count(*) > 0 FROM sessions' t
sql <<'SQL'
BEGIN;
DELETE FROM sessions;
DELETE FROM login_challenges;
UPDATE account_handoffs SET revoked_at=statement_timestamp() WHERE used_at IS NULL AND revoked_at IS NULL;
COMMIT;
SQL
expect 'SELECT NOT EXISTS(SELECT FROM sessions) AND NOT EXISTS(SELECT FROM login_challenges)
    AND NOT EXISTS(SELECT FROM account_handoffs WHERE used_at IS NULL AND revoked_at IS NULL)' t
expect 'SELECT count(*) FROM attachments' 1
[ "$(manifest)" = "$snapshot" ] || fail 'Recovered attachment manifest differs.'
expect "SELECT count(*)=2 AND max(d.body_version)=2 FROM issue_documents d
    JOIN projects p ON p.id=d.project_id WHERE p.key='FS'" t
expect "SELECT count(*)=1 FROM issue_history_full
    WHERE issue_key='FS-1' AND action='body' AND before_state->>'description'=''
    AND after_state->>'description'='Stored by WAL'
    AND after_state#>>'{body,content,0,content,0,text}'='Stored by WAL'" t
private_bucket
s3 '
    test "$(aws s3api list-objects-v2 --bucket still-files --no-paginate --query KeyCount --output text)" = 0
    cat >/tmp/object
    aws s3api put-object --bucket still-files --key "$1" --body /tmp/object >/dev/null
' <"$scratch/blob"
compose exec -T rustfs sh -ec '
    code=$(curl -sS -o /dev/null -w "%{http_code}" "http://127.0.0.1:9000/still-files/$1")
    case "$code" in 401|403) ;; *) echo "Anonymous object request returned $code" >&2; exit 1 ;; esac
' sh "$key"
[ "$(compose exec -T valkey valkey-cli DBSIZE)" = 0 ] || fail 'Expected a fresh cache.'
# Starting an already migrated restore must reject the wrong key before
# opening the web root. A missing directory also prevents a faulty build
# from starting a long-running HTTP listener in this negative test.
# Variable assignments to shell functions can persist after they return.
# Confine the throwaway key to this process and its disposable container.
if (
    STILL_TOTP_KEY=$(openssl rand -hex 32) || exit 1
    export STILL_TOTP_KEY
    compose run --rm -T --no-deps -e WEB_DIR=/missing-test-web app serve
) >"$scratch/wrong-key.log" 2>&1; then
    fail 'The restored server accepted the wrong authenticator key.'
fi
grep -q 'cannot decrypt enrolled two-step' "$scratch/wrong-key.log" ||
    fail 'The restored server failed to verify its authenticator key before startup.'
start_app
node ci/cache-check.mjs recovery "$scratch/report.json"
node ci/restore-check.mjs recovery "$scratch"
echo 'PostgreSQL PITR, matching private blob, cold cache and restored accounts passed.'
