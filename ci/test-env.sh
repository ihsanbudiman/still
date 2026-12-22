#!/bin/sh
# Only work with credentials in a disposable directory.
set -eu
init=$(cd "$(dirname "$0")"/.. && pwd)/ops/init-env.sh
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
cd "$scratch"
sh "$init"
[ "$(wc -l <.env)" -eq 7 ]
grep -Eq '^STILL_TOTP_KEY=[0-9a-f]{64}$' .env
test "$(ls -l .env | cut -c1-10)" = '-rw-------'
cp .env pristine
sh "$init"
cmp .env pristine
for base in 4 6; do
    head -n "$base" pristine > original
    printf 'UNTREATED=$(touch sourced)' >> original
    cp original .env
    sh "$init"
    test ! -e sourced
    head -c "$(wc -c <original | tr -d ' ')" .env | cmp - original
    [ "$(grep -c '^STILL_FILES_.*_KEY=' .env)" = 2 ]
    grep -Eq '^STILL_TOTP_KEY=[0-9a-f]{64}$' .env
    cp .env upgrade
    sh "$init"
    cmp upgrade .env
done
for entry in STILL_TOTP_KEY=short STILL_TOTP_KEY= STILL_FILES_ACCESS_KEY=only; do
    head -n 4 pristine > .env
    printf '%s\n' "$entry" >>.env
    cp .env backup
    if sh "$init" >log 2>&1; then echo 'Invalid environment accepted.' >&2; exit 1; fi
    cmp backup .env
done
cat pristine pristine >.env
if sh "$init" >log 2>&1; then echo 'Duplicate key accepted.' >&2; exit 1; fi
echo 'Environment creation, upgrades, key retention and invalid inputs passed.'
