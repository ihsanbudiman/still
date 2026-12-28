#!/bin/sh
# Run Pi headless on the dummy fixture inside the InstaBox machine.
set -eu
: "${REPO:?REPO is required}"
: "${TICKET_FILE:?TICKET_FILE is required}"
: "${PI_MODEL:?PI_MODEL is required}"

cd "$REPO"
if ! command -v pi >/dev/null 2>&1; then
  echo 'pi not found in PATH' >&2
  exit 127
fi
pi --version >&2 || true
prompt=$(cat "$TICKET_FILE")
exec pi --mode json --model "$PI_MODEL" "$prompt"
