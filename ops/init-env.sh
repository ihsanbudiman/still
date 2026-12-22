#!/bin/sh
set -eu

# Never source .env as shell code or overwrite credentials for an existing stack.
if [ -f .env ]; then
    exit 0
fi

umask 077
tmp=$(mktemp .env.XXXXXXXX)
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
for key in POSTGRES_PASSWORD DB_PASSWORD S3_ACCESS_KEY S3_SECRET_KEY; do
    case "$key" in
        S3_ACCESS_KEY) bytes=10 ;;
        S3_SECRET_KEY) bytes=20 ;;
        *) bytes=32 ;;
    esac
    value=$(openssl rand -hex "$bytes")
    printf 'STILL_%s=%s\n' "$key" "$value" >> "$tmp"
done
ln "$tmp" .env
