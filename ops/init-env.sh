#!/bin/sh
set -eu

# Serialize setup so two upgrades cannot generate different secrets. Never
# execute an existing environment file, echo values, or replace a stored key.
umask 077
mkdir .env.init.lock 2>/dev/null || { echo 'Another environment setup holds .env.init.lock.' >&2; exit 1; }
tmp=.env.init.lock/new
trap 'rm -f "$tmp"; rmdir .env.init.lock' EXIT
trap 'exit 1' HUP INT TERM
generate() {
    value=$(openssl rand -hex "$2")
    printf 'STILL_%s=%s\n' "$1" "$value" >> "$tmp"
}
if [ ! -f .env ]; then
    generate POSTGRES_PASSWORD 32
    generate DB_PASSWORD 32
    generate S3_ACCESS_KEY 10
    generate S3_SECRET_KEY 20
fi
if [ -f .env ] && grep -Eq '^STILL_FILES_(ACCESS|SECRET)_KEY=' .env; then
    grep -q '^STILL_FILES_ACCESS_KEY=.' .env && grep -q '^STILL_FILES_SECRET_KEY=.' .env ||
        { echo 'Both attachment account keys are required in .env.' >&2; exit 1; }
else
    generate FILES_ACCESS_KEY 10
    generate FILES_SECRET_KEY 20
fi
if [ -f .env ] && grep -q '^STILL_TOTP_KEY=' .env; then
    [ "$(grep -c '^STILL_TOTP_KEY=' .env)" = 1 ] && grep -Eq '^STILL_TOTP_KEY=[a-fA-F0-9]{64}$' .env ||
        { echo 'Restore the original 32-byte hexadecimal STILL_TOTP_KEY in .env.' >&2; exit 1; }
else
    generate TOTP_KEY 32
fi
if [ -f .env ]; then
    if [ -s "$tmp" ]; then
        { printf '\n'; cat "$tmp"; } >> .env
    fi
else
    ln "$tmp" .env
fi
