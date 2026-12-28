#!/bin/sh
# Verify AI keys inside the machine are InstaBox proxy placeholders, not real keys.
set -eu
if [ "$#" -lt 1 ]; then
  echo 'usage: check-secrets.sh NAME [NAME...]' >&2
  exit 2
fi

fail=0
for name in "$@"; do
  case "$name" in
    ''|[0-9]*|*[!A-Za-z0-9_]*)
      echo "FAIL invalid secret name: $name" >&2
      exit 2
      ;;
  esac
  eval "value=\${$name:-}"
  if [ -z "$value" ]; then
    echo "FAIL $name unset"
    fail=1
    continue
  fi
  case "$value" in
    ibsec_*) prefix_ok=1 ;;
    *)
      prefix_ok=0
      fail=1
      ;;
  esac
  hash=$(printf '%s' "$value" | sha256sum | awk '{print $1}')
  length=${#value}
  if [ "$prefix_ok" = 1 ]; then
    printf 'OK %s placeholder_prefix=ibsec_ length=%s sha256=%s\n' \
      "$name" "$length" "$hash"
  else
    printf 'FAIL %s is not an ibsec_ placeholder length=%s\n' "$name" "$length"
  fi
done

if [ -e /run/instabox/secrets/env ]; then
  mode=$(stat -c '%a' /run/instabox/secrets/env 2>/dev/null || echo unknown)
  echo "INFO secrets_env_path=/run/instabox/secrets/env mode=$mode"
  if grep -q 'ibsec_' /run/instabox/secrets/env 2>/dev/null; then
    echo 'INFO secrets_env_contains_placeholders=true'
  else
    echo 'INFO secrets_env_contains_placeholders=false'
  fi
else
  echo 'INFO secrets_env_path=/run/instabox/secrets/env missing'
fi

exit "$fail"
