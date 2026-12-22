#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

# A drift check should leave both tracked output and work in progress untouched.
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$scratch/web"
cp -R api "$scratch/"
ln -s "$PWD/web/node_modules" "$scratch/web/node_modules"
(cd "$scratch" && sh api/generate.sh)
for file in server/internal/api/types.gen.go web/src/lib/api/schema.d.ts; do
    diff -u "$file" "$scratch/$file"
done

cp -R server/db "$scratch/server/"
cp server/sqlc.yaml "$scratch/server/"
(cd "$scratch" && sh api/generate-store.sh)
diff -ru server/internal/store "$scratch/server/internal/store"
