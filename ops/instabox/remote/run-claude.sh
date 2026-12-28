#!/bin/sh
# Run Claude Code headless on the dummy fixture inside the InstaBox machine.
set -eu
: "${REPO:?REPO is required}"
: "${TICKET_FILE:?TICKET_FILE is required}"
: "${CLAUDE_MODEL:?CLAUDE_MODEL is required}"

cd "$REPO"
if ! command -v claude >/dev/null 2>&1; then
  echo 'claude not found in PATH' >&2
  exit 127
fi
claude --version >&2 || true
prompt=$(cat "$TICKET_FILE")
exec claude -p \
  --model "$CLAUDE_MODEL" \
  --output-format stream-json \
  --verbose \
  --max-budget-usd "${CLAUDE_MAX_BUDGET_USD:-5}" \
  --permission-mode bypassPermissions \
  "$prompt"
