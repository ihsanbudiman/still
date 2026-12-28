# Prints the state on the first line and the next part of the log, in base64,
# on the second. The state comes first: once it says exited, the log is whole.
# Only a folder where the agent never started is absent or ready.
cd "$STILL_DIR" 2>/dev/null || { echo absent; exit 0; }
if [ -e status ]; then
    echo "exited $(head -c 20 status)"
elif [ -e started ]; then
    if kill -0 "$(cat pid 2>/dev/null)" 2>/dev/null; then
        echo running
    elif [ -e status ]; then
        echo "exited $(head -c 20 status)"
    else
        echo gone
    fi
elif [ -e ready ]; then
    echo ready
else
    echo absent
fi
if [ -e log.jsonl ]; then
    tail -c "+$((LOG_OFFSET + 1))" log.jsonl | head -c "$LOG_LIMIT" | base64 | tr -d '\n'
fi
