# Only the isolated runner may stop a dependency for this check.
case "$project" in
    still-test-????????????????) ;;
    *) echo 'Expected an isolated test project.' >&2; exit 1 ;;
esac
cache_hits() {
    compose exec -T valkey valkey-cli INFO stats | tr -d '\r' | sed -n 's/^keyspace_hits://p'
}
reference="$scratch/account-independent.json"
start_hits=$(cache_hits)
node ci/cache-check.mjs warm "$reference"
test "$(cache_hits)" -ge "$((start_hits + 6))" || { echo 'Expected warm cache hits.' >&2; exit 1; }
compose stop valkey
status readyz 200
node ci/cache-check.mjs outage "$reference"
compose up -d --no-deps --wait --wait-timeout 120 valkey
# Allow the breaker's five-second open interval to expire before probing.
sleep 5
start_hits=$(cache_hits)
node ci/cache-check.mjs recovery "$reference"
test "$(cache_hits)" -ge "$((start_hits + 3))" || { echo 'Cache hits did not resume.' >&2; exit 1; }
status readyz 200
