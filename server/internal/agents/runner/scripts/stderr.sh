# Prints the size of the tool's error output and its last part, in base64.
cd "$STILL_DIR" 2>/dev/null && [ -f stderr.log ] || { echo 0; exit 0; }
echo "$(($(wc -c <stderr.log)))"
tail -c "$TAIL_LIMIT" stderr.log | base64 | tr -d '\n'
