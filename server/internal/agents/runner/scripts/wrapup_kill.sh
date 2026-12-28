# Ends the wrap-up tool cleanly so wrapup.sh still writes wrapup.status.
cd "$STILL_DIR" 2>/dev/null || exit 0
[ -e wrapup.status ] && exit 0
kill -TERM "$(cat wrapup.tool.pid 2>/dev/null)" 2>/dev/null
exit 0
