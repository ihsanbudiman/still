#!/bin/sh
# Verify an outbound allowlist: allowed URLs must work, blocked URLs must not.
set -eu

if [ "$#" -eq 0 ]; then
  echo 'usage: check-network.sh [--blocked] URL...' >&2
  exit 2
fi

mode=allow
fail=0
errfile="/tmp/instabox-net-check-$$.err"
trap 'rm -f "$errfile"' EXIT HUP INT TERM

for url in "$@"; do
  if [ "$url" = --blocked ]; then
    mode=blocked
    continue
  fi
  case "$url" in
    https://*) ;;
    *)
      echo "FAIL invalid URL (must be https://): $url" >&2
      fail=1
      continue
      ;;
  esac
  if [ "$mode" = allow ]; then
    set +e
    code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 20 "$url" 2>"$errfile")
    rc=$?
    set -e
    if [ "$rc" -eq 0 ]; then
      printf 'OK allowed %s http=%s\n' "$url" "$code"
    else
      printf 'FAIL allowed %s curl_rc=%s err=%s\n' "$url" "$rc" "$(tr '\n' ' ' <"$errfile")"
      fail=1
    fi
  else
    set +e
    curl -sS -o /dev/null --max-time 10 "$url" >/dev/null 2>"$errfile"
    rc=$?
    set -e
    if [ "$rc" -ne 0 ]; then
      printf 'OK blocked %s unreachable err=%s\n' "$url" "$(tr '\n' ' ' <"$errfile")"
    else
      printf 'FAIL blocked %s reachable\n' "$url"
      fail=1
    fi
  fi
done

exit "$fail"
