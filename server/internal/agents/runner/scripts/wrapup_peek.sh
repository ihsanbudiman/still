# Prints the wrap-up state on the first line and the next part of wrapup.log.jsonl
# in base64 on the second.
cd "$STILL_DIR" 2>/dev/null || { echo absent; exit 0; }
if [ -e wrapup.status ]; then
    echo "exited $(head -c 20 wrapup.status)"
elif [ -e wrapup.started ]; then
    if kill -0 "$(cat wrapup.pid 2>/dev/null)" 2>/dev/null; then
        echo running
    elif [ -e wrapup.status ]; then
        echo "exited $(head -c 20 wrapup.status)"
    else
        echo gone
    fi
else
    echo absent
fi
if [ -e wrapup.log.jsonl ]; then
    tail -c "+$((LOG_OFFSET + 1))" wrapup.log.jsonl | head -c "$LOG_LIMIT" | base64 | tr -d '\n'
fi
