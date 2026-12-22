.PHONY: up down logs generate check test browsers e2e bootstrap test-scale test-cache test-dependencies test-restore test-policy

# Only the isolated integration runner can supply a database for tests.
unexport STILL_TEST_DATABASE_URL
export PLAYWRIGHT_BROWSERS_PATH ?= $(CURDIR)/.browsers

up down logs bootstrap:
	@sh ops/local.sh $@

generate:
	sh api/generate.sh
	sh api/generate-store.sh

check:
	@set -e; cd server; files="$$(gofmt -l .)"; \
		if test -n "$$files"; then printf 'Run gofmt on:\n%s\n' "$$files"; exit 1; fi
	cd server && go vet ./... && CGO_ENABLED=0 go build ./...
	cd web && npm run format:check && npm run check && npm run build && test -s build/200.html

test:
	cd server && go test ./...
	cd web && npm test

browsers:
	cd web && node_modules/.bin/playwright install --no-shell chromium

e2e:
	sh ci/verify-stack.sh

test-dependencies:
	sh ci/verify-stack.sh --dependencies

test-policy:
	STILL_POLICY_TEST=1 sh ci/verify-stack.sh --focused tests/mandatory.spec.ts --reporter=list

test-restore:
	sh ci/restore.sh

test-cache:
	sh ci/verify-stack.sh --cache

test-scale:
	STILL_RUN_LOAD_TESTS=1 sh ci/test-go.sh -race=false -v -run '^TestLarge(IssueView|DocumentHistory|DocumentUpgrade|Burndown)$$' ./db ./internal/issues
	STILL_RUN_LOAD_TESTS=1 sh ci/verify-stack.sh tests/scale.spec.ts --reporter=list --output=test-results/scale
