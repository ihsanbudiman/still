# Use the app's loopback network. Only the synthetic test credentials and the
# files needed for the browser suite enter this non-root container.
app=$(compose ps -q app)
test -n "$app"
docker run --rm --user pwuser --shm-size 512m --network "container:$app" \
    -e STILL_TEST_URL=http://127.0.0.1:8080 -e STILL_BROWSER -e STILL_E2E_PASSWORD -e STILL_RUN_LOAD_TESTS -e STILL_POLICY_TEST \
    -v "$root/web/node_modules:/suite/web/node_modules:ro" \
    -v "$root/web/package.json:/suite/web/package.json:ro" \
    -v "$root/web/tests:/suite/web/tests:ro" \
    -v "$root/web/playwright.config.ts:/suite/web/playwright.config.ts:ro" \
    -v "$root/mockups:/suite/mockups:ro" -w /suite/web \
    mcr.microsoft.com/playwright:v1.66.1-noble@sha256:6e51ecafc37cbc4a35e851b5610767561f89e7f0de7d2e91032b74a24f854199 \
    node node_modules/@playwright/test/cli.js test --reporter=list --output=/tmp/results "$@"
