#!/bin/sh
set -eu
unset STILL_TEST_DATABASE_URL
cd "$(dirname "$0")/.."

npm --prefix web ci --no-fund --no-audit
(cd server && go mod verify && go mod tidy -diff)
sh ci/test-env.sh
sh ci/check-generated.sh
make check
(cd server && go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...)
make test
sh ci/test-go.sh
make test-dependencies
make test-restore
make test-policy
sh ci/verify-stack.sh
