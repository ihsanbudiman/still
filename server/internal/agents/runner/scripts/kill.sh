# Ends the tool, but not run.sh, which still writes the exit code. timeout passes
# the signal on, and kills the tool half a minute later if it did not listen.
cd "$STILL_DIR" 2>/dev/null || exit 0
[ -e status ] && exit 0
kill -TERM "$(cat tool.pid 2>/dev/null)" 2>/dev/null
exit 0
