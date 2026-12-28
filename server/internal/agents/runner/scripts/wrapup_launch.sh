# Starts the wrap-up turn once, detached.
cd "$STILL_DIR" || exit 1
mkdir wrapup.started 2>/dev/null || exit 0
setsid nohup bash wrapup.sh </dev/null >/dev/null 2>&1 &
