#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

# Shell variables take precedence over Compose's --env-file.
unset STILL_POSTGRES_PASSWORD STILL_DB_PASSWORD STILL_S3_ACCESS_KEY STILL_S3_SECRET_KEY STILL_FILES_ACCESS_KEY STILL_FILES_SECRET_KEY STILL_TOTP_KEY
compose() {
    docker compose -p still -f compose.yaml --env-file .env "$@"
}

case "$1" in
    up)
        if [ ! -f .env ]; then
            volumes=$(docker volume ls -q --filter label=com.docker.compose.project=still)
            if [ -n "$volumes" ]; then
                echo 'Existing Still volumes found. Restore their .env file before starting.' >&2
                exit 1
            fi
        fi
        sh ops/init-env.sh
        compose build app
        compose up -d --wait --wait-timeout 120 db valkey rustfs
        compose run --rm --no-deps bucket-init
        compose run --rm --no-deps attachment-user
        compose run --rm --no-deps app migrate
        compose up -d --no-deps --no-build --wait --wait-timeout 120 app
        echo 'Still is ready at http://127.0.0.1:8787'
        ;;
    bootstrap) compose run --rm --no-deps app bootstrap ;;
    down) compose down ;;
    logs) compose logs --tail=100 -f ;;
    *) echo 'Expected up, bootstrap, down or logs.' >&2; exit 1 ;;
esac
