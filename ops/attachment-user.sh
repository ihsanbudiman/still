#!/bin/sh
set -eu
umask 077

# Keep administrator credentials out of process arguments and logs. The
# initializer's home and configuration are private, short-lived tmpfs.
fail() { echo "Unable to provision the attachment account ($1)." >&2; exit 1; }
for value in "$ADMIN_ID" "$ADMIN_SECRET" "$FILES_ID" "$FILES_SECRET"; do
    case "$value" in ''|*[!a-zA-Z0-9]*) fail 'expected alphanumeric credentials' ;; esac
done
[ "$ADMIN_ID" != "$FILES_ID" ] && [ "$ADMIN_SECRET" != "$FILES_SECRET" ] ||
    fail 'separate credentials required'
printf '{"schema_version":1,"aliases":[{"name":"storage","endpoint":"http://rustfs:9000","credentials":{"access_key":"%s","secret_key":"%s"},"region":"us-east-1","signature":"v4","bucket_lookup":"path","insecure":false}]}' \
    "$ADMIN_ID" "$ADMIN_SECRET" > /tmp/storage.json
rc alias import /tmp/storage.json >/dev/null 2>&1 || fail alias
rc admin user info storage "$FILES_ID" >/dev/null 2>&1 ||
    rc admin user add storage "$FILES_ID" --secret-from-env FILES_SECRET >/dev/null 2>&1 || fail user
rc admin policy create storage still-attachments /ops/attachments.json >/dev/null 2>&1 || fail policy
rc admin policy attach storage still-attachments --user "$FILES_ID" >/dev/null 2>&1 || fail binding
