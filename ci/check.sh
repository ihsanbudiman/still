#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

npm --prefix web ci --no-fund --no-audit
(cd server && go mod verify)
sh ci/check-generated.sh
make check
(cd server && go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...)
make test
sh ci/test-go.sh
sh ci/verify-stack.sh
