#!/bin/sh
# Give Go integration tests a one-use, non-superuser PostgreSQL database.
set -eu
cd "$(dirname "$0")/.."
override=ci/compose.db.yaml
. ci/isolated.sh

compose up -d --wait --wait-timeout 120 db
address=$(compose port db 5432)
case "$address" in
    127.0.0.1:*) ;;
    *) echo 'Unexpected database test address.' >&2; exit 1 ;;
esac
password=$(sed -n 's/^STILL_DB_PASSWORD=//p' "$scratch/.env")
test -n "$password"
export STILL_TEST_DATABASE_URL="postgres://still:$password@$address/still?sslmode=disable"
cd server
if [ "$#" -eq 0 ]; then set -- ./...; fi
go test -count=1 -race "$@"
