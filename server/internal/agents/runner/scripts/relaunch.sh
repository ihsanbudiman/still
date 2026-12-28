# Relaunches the agent on the same machine after a transient provider rate limit.
cd "$STILL_DIR" || exit 1
rm -f status pid tool.pid
rmdir started 2>/dev/null || true
mkdir started 2>/dev/null || exit 0
setsid nohup bash run.sh </dev/null >/dev/null 2>&1 &
