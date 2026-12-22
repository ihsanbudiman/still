# Still quality record

Each phase starts with a plan and scoped implementation. Two independent reviews examine the candidate, covering correctness and security plus product behavior and maintainability. A separate QA run exercises observable outcomes. A failing gate reopens the work. Record fixes, rechecks and material test gaps before closing the phase. All fixture data and services are local. Third-party integrations are deferred.

## M0

The foundation must start from one documented command, serve the SvelteKit shell from Go and keep dependencies private. The design contract is in the [tracker](../../IMPLEMENTATION_PLAN.md#design-gates). Check both themes at 1440, 1024, 760 and 390 pixels, keyboard use, generated types, static serving, migrations and dependency health.

### M0 intermediate checks

- `66bfd5c` introduced the Compose setup. The local PostgreSQL, Valkey and RustFS containers passed health checks with no published ports. The app database role is a non-superuser. Generated credentials are private to the owner and ignored by Git.
- `95620cf` introduced the API and migration runner. A second migration pass succeeded. The [schema checks](../../server/db/migrations_test.go) rejected older, newer, gapped, duplicate and unapplied histories on a disposable PostgreSQL 17 instance.
- `7084cdc` added [isolated checks](../../ci/check.sh). Writing a synthetic object, restarting RustFS and reading it back preserved its content. Anonymous listing and reads were denied. The first cleanup attempt resolved a relative Compose path under the Go module. The runner now uses absolute paths and repeated runs removed only their own resources.
- Go race detection with PostgreSQL enabled passed. The installed Staticcheck binary only understood Go 1.25. The CI entry point uses v0.8.2 with Go 1.26. Module verification, vet and the [contract comparison](../../ci/check-generated.sh) passed.
