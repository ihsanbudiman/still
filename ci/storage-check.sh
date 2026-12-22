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

# Expire only this test's abandoned stage. Restart to exercise startup
# reconciliation with an intact record, one stage and a queued removal.
compose exec -T db psql -Xq -v ON_ERROR_STOP=1 -U still -d still -c \
    "UPDATE attachments SET cleanup_at=now() WHERE state IN ('staged','deleting')"
compose restart app
compose up -d --no-deps --no-build --wait --wait-timeout 120 app
status readyz 200
actual=$(compose exec -T db psql -XAt -U still -d still -c \
    "SELECT string_agg(state,',' ORDER BY state) FROM attachments")
test "$actual" = 'deleted,ready' || { echo 'Storage cleanup did not settle.' >&2; exit 1; }
compose run --rm --no-deps --entrypoint /bin/sh bucket-init -ec '
    objects=$(aws s3api list-objects-v2 --bucket still-files --prefix attachments/ --no-paginate --query "length(Contents)" --output text)
    test "$objects" = 1 || { echo "Expected one retained object, found $objects." >&2; exit 1; }
'
echo 'Private storage startup cleanup passed.'
