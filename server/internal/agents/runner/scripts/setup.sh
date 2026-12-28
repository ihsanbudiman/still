# Unpacks the code and records a baseline commit. Safe to run again.
# REPOS has the folder of each repository, in order. Without it there is one
# repository, which has the workspace to itself.
# BRANCH / BRANCHES optionally set the local Git branch name for each repository.
set -euo pipefail
mkdir -p "$STILL_DIR"
cd "$STILL_DIR"
rm -rf repo ready base bases
mkdir repo
# unpack takes the archive, the folder, the file for the baseline's ID, and optional branch.
unpack() {
    mkdir -p "$2"
    tar -xzf "$1" -C "$2" --strip-components=1 --no-same-owner
    cd "$2"
    git init -q
    if [ -n "${4:-}" ]; then
        git checkout -q -B "$4"
    fi
    # The agent's own commits need an identity. They never leave the machine.
    git config user.name Agent
    git config user.email agent@localhost
    # -f keeps files that are committed upstream although .gitignore lists them.
    git -c core.autocrlf=false -c core.hooksPath=/dev/null add -A -f
    git -c core.hooksPath=/dev/null -c commit.gpgsign=false commit -q --allow-empty -m Baseline
    git rev-parse HEAD >"$STILL_DIR/$3"
    cd "$STILL_DIR"
    rm -f "$1"
}
if [ -z "${REPOS:-}" ]; then
    unpack repo.tar.gz repo base "${BRANCH:-}"
else
    mkdir bases
    read -ra branch_list <<< "${BRANCHES:-}"
    i=0
    for dir in $REPOS; do
        unpack "repo-$i.tar.gz" "repo/$dir" "bases/$dir" "${branch_list[$i]:-}"
        i=$((i + 1))
    done
fi
touch ready
