# M7 · HTTP permissions

The [operation table](../../server/internal/httpserver/permissions_inventory_test.go) is the per-route contract for the [release access rules](../../IMPLEMENTATION_PLAN.md#access-rules-for-release-1). `TestPermissionInventory` compares operation IDs, methods and path templates in both directions with [OpenAPI](../../api/openapi.yaml), without a database. It checks the current YAML outline, not the entire schema or routes absent from OpenAPI.

Run `ci/test-go.sh ./internal/httpserver -run '^TestPermission(Inventory|Matrix)$' -v` from the repository root. `TestPermissionMatrix` needs the disposable PostgreSQL instance; without `STILL_TEST_DATABASE_URL` it skips. The [fixture](../../server/internal/httpserver/permissions_test.go) runs `NewApplication` in process, with synthetic users, an in-memory private object store, no cache and a database ping for readiness. Each role starts in a fresh migrated schema. No HTTP listener, external identity provider or object service is used.

## Assertions for 114 operations

Every role scenario must exercise every operation. All **106 protected operations**, including logout, must return `401 unauthorized` without a cookie. Denials use the same target and input as a successful call, before a mutation consumes its preconditions. A denied role must receive `403 forbidden`; an authorized admin then performs the step so later calls have real objects, versions and CSV preview IDs. Success requires the specific status in the table, not a range.

| Scope | Count | Admin | Member | Viewer |
|---|---:|---|---|---|
| Visible project: read, comment, own comment changes, own inline resolution, reaction, watch, download | 32 | allow | allow | allow |
| Visible project: issues, taxonomy, sprints, Docs, own time, links, uploads, own file removal, CSV export | 34 | allow | allow | 403 |
| Visible project: configuration, grants, boards, columns including impact, CSV import | 13 | allow | 403 | 403 |
| Workspace: member directory, project creation and `/admin` including operations | 14 | allow | 403 | 403 |
| Authenticated: profile, visible project list, own inbox, own password and factor management, logout | 13 | allow | allow | allow |
| Public: health, readiness, version and five identity entry points | 8 | no session | no session | no session |

- All **79 project operations** use a private project with a viewer as lead. A second same-workspace admin without a grant and an admin in another workspace must both receive `404 not_found`, including for scoped search, reports, downloads and CSV. Project lists and audit are filtered instead. The [project scenarios](../../server/internal/httpserver/permissions_issues_test.go) also check unread counts, foreign inbox IDs and captured read-all boundaries.
- Workspace and personal endpoints act in the caller's session, not on an arbitrary project. The [administration scenarios](../../server/internal/httpserver/permissions_admin_test.go) check foreign member, handoff, access request and lead IDs, directory and settings isolation, and complete a real login, authenticator enrollment, recovery rotation, disable, password change and logout for each role. Global operations counters and role definitions are not private project objects. `TestOperationsRequiresAdminAndScopesPendingCleanup` separately checks cleanup filtering.
- Explicit public exemptions: `getHealth`, `getReadiness`, `getVersion`, `login` and `requestAccountAccess` succeed anonymously. `completeChallenge`, `acceptInvitation` and `resetPassword` receive well-formed but unissued tokens: require `400 invalid_proof` or `400 invalid_link` as appropriate, with no cookie. Successful and single-use redemption are covered separately in [security](../../server/internal/auth/security_test.go) and [handoff](../../server/internal/auth/handoff_test.go) tests.

This matrix checks representative valid requests, not every query, ownership permutation, replay or revocation race. See also [moderation](../../server/internal/issues/activity_test.go), [other people's worklogs](../../server/internal/issues/collaboration_test.go), [file ownership](../../server/internal/files/files_test.go), [unscoped search](../../server/internal/issues/discovery_test.go), [revoked grants](../../server/internal/issues/access_test.go) and [CSV receipts](../../server/internal/issues/csv_integration_test.go). It does not replace browser, storage or deployment checks.
