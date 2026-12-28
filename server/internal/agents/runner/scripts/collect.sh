# Packs every file that differs from the baseline, whether the agent committed
# it or not. A separate index leaves the agent's own one alone. REPOS is the
# same as in setup.sh. The limit counts the files of all repositories.
set -euo pipefail
cd "$STILL_DIR"
export GIT_INDEX_FILE="$STILL_DIR/index"
rm -rf out out.tar
mkdir out
count=0
# list takes the repository, the file with its baseline and the folder for the result.
list() {
    cd "$STILL_DIR/$1"
    base=$(cat "$STILL_DIR/$2")
    changes="$STILL_DIR/$3/changes"
    mkdir -p "$STILL_DIR/$3"
    rm -f "$GIT_INDEX_FILE"
    git read-tree "$base"
    git -c core.autocrlf=false -c core.fsmonitor=false add -A
    git diff-index --cached --raw -z --no-renames --no-abbrev "$base" >"$changes"
    count=$((count + $(tr -dc '\0' <"$changes" | wc -c) / 2))
}
# copy takes the repository and the folder for the result.
copy() {
    cd "$STILL_DIR/$1"
    i=0
    while IFS= read -r -d '' meta && IFS= read -r -d '' path; do
        # :old-mode new-mode old-hash new-hash status
        read -r _ mode _ hash status <<<"$meta"
        if [ "$status" != D ] && [ "$mode" != 160000 ]; then
            git cat-file blob "$hash" >"$STILL_DIR/$2/$i"
        fi
        i=$((i + 1))
    done <"$STILL_DIR/$2/changes"
}
if [ -z "${REPOS:-}" ]; then
    list repo base out
else
    for dir in $REPOS; do list "repo/$dir" "bases/$dir" "out/repos/$dir"; done
fi
if [ "$count" -gt "$MAX_FILES" ]; then
    echo "count $count"
    exit 0
fi
if [ -z "${REPOS:-}" ]; then
    copy repo out
else
    for dir in $REPOS; do copy "repo/$dir" "out/repos/$dir"; done
fi
cd "$STILL_DIR"
tar -cf out.tar -C out .
echo "size $(($(wc -c <out.tar)))"
