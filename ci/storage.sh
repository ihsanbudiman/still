# The caller supplies an isolated Compose project and a freshly started RustFS.
compose run --rm --no-deps bucket-init
compose run --rm --no-deps --entrypoint /bin/sh bucket-init -ec '
    printf "Still storage check" > /tmp/source
    aws s3api put-object --bucket still-files --key smoke --body /tmp/source >/dev/null
'
compose run --rm --no-deps attachment-user
compose stop rustfs
compose up -d --no-deps --wait --wait-timeout 120 rustfs
compose run --rm --no-deps bucket-init
compose run --rm --no-deps --entrypoint /bin/sh bucket-init -ec '
    aws s3api get-object --bucket still-files --key smoke /tmp/actual >/dev/null
    test "$(cat /tmp/actual)" = "Still storage check"
'
compose run --rm --no-deps attachment-user
compose run --rm --no-deps attachment-access
compose exec -T rustfs sh -ec '
    for key in "" smoke; do
        code=$(curl -sS -o /dev/null -w "%{http_code}" "http://127.0.0.1:9000/still-files/$key")
        case "$code" in 401|403) ;; *) echo "Anonymous access returned $code" >&2; exit 1 ;; esac
    done
'
