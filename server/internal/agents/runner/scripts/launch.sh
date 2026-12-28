# Starts the agent once, detached: it must outlive this command, which ends
# with its connection or its time limit.
cd "$STILL_DIR" || exit 1
mkdir started 2>/dev/null || exit 0
setsid nohup bash run.sh </dev/null >/dev/null 2>&1 &
