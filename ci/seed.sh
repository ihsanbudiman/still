# Only an isolated stack can bootstrap or receive synthetic browser data.
case "${project:-}" in
    still-test-????????????????) ;;
    *) echo "Refusing to seed outside an isolated test stack." >&2; exit 1 ;;
esac

STILL_E2E_PASSWORD=$(openssl rand -hex 24)
export STILL_E2E_PASSWORD
bootstrap() {
    printf '%s\n' 'Still browser tests' 'Test Owner' 'josé@still.test' "$STILL_E2E_PASSWORD" |
        compose run --rm -T --no-deps app bootstrap --stdin
}
bootstrap
if bootstrap >/dev/null 2>&1; then
    echo 'A second bootstrap must be rejected.' >&2
    exit 1
fi
compose exec -T db psql -X -q -U still -d still <ci/fixtures.sql
if [ "${STILL_RUN_LOAD_TESTS:-0}" = 1 ]; then
    compose exec -T db psql -X -q -U still -d still <ci/fixtures-load.sql
fi
