#!/bin/sh
set -eu

# Keep existing deployment secrets intact. Older installs only need the
# limited attachment account. Never source an environment file as shell code.
umask 077
tmp=$(mktemp .env.XXXXXXXX)
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
generate() {
    value=$(openssl rand -hex "$2")
    printf 'STILL_%s=%s\n' "$1" "$value" >> "$tmp"
}
upgrade=false
if [ -f .env ]; then
    upgrade=true
    if grep -Eq '^STILL_FILES_(ACCESS|SECRET)_KEY=' .env; then
        grep -q '^STILL_FILES_ACCESS_KEY=.' .env && grep -q '^STILL_FILES_SECRET_KEY=.' .env ||
            { echo 'Both attachment account keys are required in .env.' >&2; exit 1; }
        exit 0
    fi
    printf '\n' >> "$tmp"
else
    generate POSTGRES_PASSWORD 32
    generate DB_PASSWORD 32
    generate S3_ACCESS_KEY 10
    generate S3_SECRET_KEY 20
fi
generate FILES_ACCESS_KEY 10
generate FILES_SECRET_KEY 20
if [ "$upgrade" = true ]; then
    cat "$tmp" >> .env
else
    ln "$tmp" .env
fi
