# Only interrupt storage for the synthetic project created in ci/isolated.sh.
case "$project" in
    still-test-????????????????) ;;
    *) echo 'Expected an isolated test project.' >&2; exit 1 ;;
esac
sample="$scratch/attachment.json"
node ci/storage-check.mjs warm "$sample"
compose stop rustfs
status readyz 200
node ci/storage-check.mjs outage "$sample"
compose up -d --no-deps --wait --wait-timeout 120 rustfs
node ci/storage-check.mjs recovery "$sample"

# Freeze the old worker before arranging crash recovery. Real API deletion
# runs in attachments.spec.ts. Here the queue must still be pending at startup.
compose stop app
storage_state() {
    compose exec -T db psql -XAt -v ON_ERROR_STOP=1 -U still -d still -c \
        "SELECT string_agg(state,',' ORDER BY state) FROM attachments"
}
test "$(storage_state)" = 'ready,ready,staged' || { echo 'Unexpected upload state.' >&2; exit 1; }
compose exec -T db psql -Xq -v ON_ERROR_STOP=1 -U still -d still -c \
    "UPDATE attachments SET cleanup_at=now(),
         state=CASE WHEN state='ready' THEN 'deleting' ELSE state END
     WHERE name='recovered.txt' AND state IN ('staged','ready')"
test "$(storage_state)" = 'deleting,ready,staged' || { echo 'Expected two cleanup jobs.' >&2; exit 1; }
compose up -d --no-deps --no-build --wait --wait-timeout 120 app
status readyz 200
# Readiness reports database connectivity independently of cleanup progress.
tries=0
while [ "$(storage_state)" != 'deleted,ready' ]; do
    tries=$((tries + 1))
    test "$tries" -lt 40 || { echo 'Storage cleanup did not settle.' >&2; exit 1; }
    sleep 1
done
compose run --rm --no-deps --entrypoint /bin/sh bucket-init -ec '
    objects=$(aws s3api list-objects-v2 --bucket still-files --prefix attachments/ --no-paginate --query "length(Contents)" --output text)
    test "$objects" = 1 || { echo "Expected one retained object, found $objects." >&2; exit 1; }
'
echo 'Private storage startup cleanup passed.'
