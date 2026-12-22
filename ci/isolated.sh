# Source from a test runner after setting the Compose override file.
# Always generate independent credentials, even on a developer machine.
root=$PWD
unset STILL_TEST_DATABASE_URL STILL_DB_PASSWORD STILL_POSTGRES_PASSWORD STILL_S3_ACCESS_KEY STILL_S3_SECRET_KEY STILL_FILES_ACCESS_KEY STILL_FILES_SECRET_KEY STILL_TOTP_KEY
project=still-test-$(openssl rand -hex 8)
scratch=$(mktemp -d)

compose() {
    docker compose --project-directory "$root" --env-file "$scratch/.env" \
        -p "$project" -f "$root/compose.yaml" -f "$root/$override" "$@"
}

cleanup() {
    code=$?
    trap - EXIT
    if [ -f "$scratch/.env" ]; then
        compose down --volumes --rmi local --timeout 8 || code=1
    fi
    rm -rf "$scratch"
    exit "$code"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
(cd "$scratch" && sh "$root/ops/init-env.sh")
