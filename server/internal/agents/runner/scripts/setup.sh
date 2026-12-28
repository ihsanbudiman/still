# Unpacks the code and records a baseline commit. Safe to run again.
# REPOS has the folder of each repository, in order. Without it there is one
# repository, which has the workspace to itself.
set -euo pipefail
mkdir -p "$STILL_DIR"
cd "$STILL_DIR"
rm -rf repo ready base bases
mkdir repo
# unpack takes the archive, the folder and the file for the baseline's ID.
unpack() {
    mkdir -p "$2"
    tar -xzf "$1" -C "$2" --strip-components=1 --no-same-owner
    cd "$2"
    git init -q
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
    unpack repo.tar.gz repo base
else
    mkdir bases
    i=0
    for dir in $REPOS; do
        unpack "repo-$i.tar.gz" "repo/$dir" "bases/$dir"
        i=$((i + 1))
    done
fi
touch ready
