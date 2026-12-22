# Still quality record

Each phase starts with a plan and scoped implementation. Two independent reviews examine the candidate, covering correctness and security plus product behavior and maintainability. A separate QA run exercises observable outcomes. A failing gate reopens the work. Record fixes, rechecks and material test gaps before closing the phase. All fixture data and services are local. Third-party integrations are deferred.

## M0

The foundation must start from one documented command, serve the SvelteKit shell from Go and keep dependencies private. The design contract is in the [tracker](../../IMPLEMENTATION_PLAN.md#design-gates). Check both themes at 1440, 1024, 760 and 390 pixels, keyboard use, generated types, static serving, migrations and dependency health.

### M0 intermediate checks

- `66bfd5c` introduced the Compose setup. The local PostgreSQL, Valkey and RustFS containers passed health checks with no published ports. The app database role is a non-superuser. Generated credentials are private to the owner and ignored by Git.
- `95620cf` introduced the API and migration runner. A second migration pass succeeded. The [schema checks](../../server/db/migrations_test.go) rejected older, newer, gapped, duplicate and unapplied histories on a disposable PostgreSQL 17 instance.
- `7084cdc` added [isolated checks](../../ci/check.sh). Writing a synthetic object, restarting RustFS and reading it back preserved its content. Anonymous listing and reads were denied. The first cleanup attempt resolved a relative Compose path under the Go module. The runner now uses absolute paths and repeated runs removed only their own resources.
- Go race detection with PostgreSQL enabled passed. The installed Staticcheck binary only understood Go 1.25. The CI entry point uses v0.8.2 with Go 1.26. Module verification, vet and the [contract comparison](../../ci/check-generated.sh) passed.
- Review A identified inherited test database settings. `cc8db4f` and `17bc9c1` prevent accidental database access in unit tests, keep RustFS administration credentials out of the app container and passed an invalid-URL sentinel test. The independent backend recheck passed.
- `a0f2f69` and `d573cac` introduced the shell and [browser tests](../../web/tests/shell.spec.ts). The initial failures concerned accessible names, focusable command results, and offscreen card labels causing document overflow. These were corrected without disabling the accessibility checks.
- The clean archive of `6454b4d` passed [CI](../../ci/check.sh), including dependency outage and recovery, 5 web unit tests and 21 Chromium tests. Visual checks paired application and prototype screenshots at 1440, 1024, 760 and 390 px in each theme. The application uses local fonts. The reference was opened with external requests disabled.
- WebKit initially passed 20/21. Escape closed the mobile drawer but failed to restore focus after a pointer click. `08aa912` restored focus and the isolated WebKit run passed 21/21. A separate touch check opened a card and navigated to My work from All issues at 390 px.
- Review B and independent QA reproduced seven failures around keyboard scrolling, visible focus, tab activation from the root, card visibility and duplicate panel history. The new tests failed before the fix. `25770e8` uses shallow navigation for issue panels and passes the 28-test Chromium suite. QA then passed and identified a drawer resize issue, corrected by `6be068c`.
- The next review combined Shift+Tab with cross-column navigation and reload with closing an issue. `f1c1441` handles native keyboard focus and checks the previous same-origin URL before traversing history after a reload. Both cases have regression tests.
- Playwright 1.56.1 WebKit crashed during the reload sequence. Playwright 1.66.1 WebKit passed it. The Firefox automation reload command added a history entry, so the test now triggers the browser's own reload and checks the resulting Back behavior. The macOS Firefox runtime could not launch here. The pinned Playwright Linux image ran Firefox against the local app. Chromium uses the full browser after the headless shell stalled on actions.
- The expanded suite passed 31/31 each in Chromium, WebKit and Docker Firefox with no test retries. Browser emulation does not cover physical devices or a screen-reader user study. SvelteKit's generated root component emitted a deprecation warning during the build. Svelte's project checks reported zero errors and warnings.
- **Gate result** · Both xhigh reviews and independent high QA passed. The clean archive of `f1c1441` passed CI. The two remaining cosmetic keyboard cases received a 4px scroll margin and explicit boundary scrolling in `048dc20`. The full Chromium suite passed 32/32. History restoration after a full reload uses the Navigation API when available. Older browsers without it fall back to replacing the panel URL on dismissal.

## M1

See the [delivery contract](m1.md) for shared interfaces and test boundaries. The first real sign-in, project and issue workflows use PostgreSQL-backed sessions and transactions.

### M1 intermediate checks

- `f6840e2` introduced the [OpenAPI contract](../../api/openapi.yaml) and browser client. Unit tests check encoded routes, explicit retry keys, authentication errors, conflicts and no automatic write retries.
- `ecf0707`, `70a32ac` and `1b98c1c` introduced migrations, bootstrap, sessions, authorization and project transactions. The [Go runner](../../ci/test-go.sh) passed with the race detector, including 50 concurrent issue creations, 49 moves into one gap, concurrent replays, stale anchors, rollback, lead/role restrictions and project/workspace isolation. Parallel packages initially shared a database-wide migration lock. The corrected test helper isolates locks per generated schema and preserves the production lock.
- `b742f69` and `0656e09` added [real workflow tests](../../web/tests/first-workflow.spec.ts) and the authenticated UI. The first integrated run exposed two inaccurate browser selectors. Corrected tests identify the Move to combobox by role and wait for the accepted write before closing the dialog. Chromium and Docker Firefox both passed 39/39. A separate interactive terminal run verified password input was hidden, created one administrator, and confirmed a second bootstrap was refused in the isolated stack.
- `make up` advanced the local database without test accounts. Only the application publishes a port. The four long-running services reported healthy, and unauthenticated `/api/v1/me` returned 401.

### M1 review fixes and regression evidence

- The first backend review found that a hidden reference returned a different response from an unknown move anchor, and a denied writer could wait on the project lock. New tests reproduced both issues, a null move anchor that appended a card, and browser-default origin ports that failed comparison. `c7ce81c` scopes lookups, rechecks access after waiting, reads members in one snapshot and rejects explicit null anchors. Tests verify the correct outcome when permission is revoked during a queued move.
- A follow-up caught international email addresses accepted at bootstrap but blocked by the login form. `668248b` allows the same input at sign-in, and all first-admin browser checks now use a non-ASCII local part. `f0c6859` and `fdd15e7` cover removed move sources for viewers and noncanonical IP origins. The independent backend recheck passed at `31d5802`.
- Independent initial QA passed 39 Chromium tests and additional checks for a dropped move response, simultaneous sessions, private-project roles and keyboard/touch operation at 390px. The first UI review attempt ended at the provider with no verdict. A fresh review found three missed behaviors. The four new [browser scenarios](../../web/tests/first-workflow.spec.ts) in `2b0263e` reproduced all three and a focus issue. `31d5802` scopes retry to the original card, retains confirmed order and version on refresh failure, links to the correct project from home, restores focus when a card stops matching, and exposes selected menu state.
- The clean archive of `31d5802` passed generated code checks, formatting, type checks, build, static analysis, 22 frontend unit tests, Go race tests and 44/44 Chromium checks. WebKit and Linux Firefox each passed 44/44. The first Firefox command overrode the container’s writable output directory. Removing that override allowed the suite to run. These checks use browser emulation and automated accessibility scans. They do not replace physical-device or assistive-technology testing.
- Review B next reproduced a route change and an intervening move that could each hide an unresolved error. Both new sequences failed on `31d5802`. `25f3eed` keeps separate move feedback and original retry keys by issue in the signed-in project, clearing them at session teardown. A fresh CI run passed 45/45 Chromium checks, 24 frontend unit tests and the full Go race suite. All 12 first-workflow tests passed again in WebKit and Docker Firefox.
- Independent QA rechecked `25f3eed` with 45/45 Chromium checks, 24/24 frontend unit tests, a combined delayed-failure and unrelated-move scenario, and a same-tab account switch. Original order, key, payload and a single successful write per card were verified through the live local test API. Late responses and pending moves stayed in their original session.
- The next UI review found a late successful move could cache the original issue under a second project's issue number. The new cross-project workflow reproduced the mismatched title and key. `6b15d7f` captures the originating query keys and callbacks and checks the requested issue ID and key. The browser test confirms both the second view and its subsequent write target. The xhigh UI recheck passed. Clean CI passed with 46/46 Chromium checks, 24 unit tests and Go race tests. The updated 13-case workflow suite passed in WebKit.
- **Gate result** · M1 passed both independent xhigh reviews and the separate high QA gate. On `6b15d7f` independent QA passed 46/46 Chromium tests and an extra same-tab account switch, and the orchestrator verified 13/13 workflow cases on Docker Firefox. The backend was unchanged after review A passed. The development Compose services are healthy and the application is published only on loopback.

## M2

The [delivery contract](m2.md) records the issue model, filters, API, component boundaries and acceptance tests. Before the rollout, isolated prototypes verified a populated M1 upgrade, generated request shapes, retry compatibility, rich text validation, comment permissions, scoped search and complete-subtree pagination. The pagination prototype used an interim summary projection. The release checks below exercise the complete application.

### M2 implementation and checks

- `ad6130a`, `f908e7c`, `b51a321` and `58dd501` add the upgrade, generated clients, validated document format and editor packages. A migration test starts with populated M1 tables, applies M2, and checks preserved line breaks, Unicode, ranks, numbers and project revisions. An upgrade test checks the request fingerprint of a retried M1 create.
- `b3392de` and `ebc1ac8` implement the Go transaction and read paths. Tests cover independent field changes, competing versions, the 200-item limit, rollback, private search, deleted references, separate deletion batches, six concurrent replays on a 131-issue tree, and viewer comments. A deleted issue or comment resolves only for the original actor and exact request receipt. Role and visibility must still pass.
- `68c4228`, `4775fdf`, `c4fda46` and `cb02b93` implement the UI and real browser workflows. The integrated run found a race between the Board and project options queries, a child panel that still posted to its parent, and accessible names that differed from displayed text. Regression cases force both response orders, check a child comment's actual request ID and the parent’s separate count, and scan the panel, direct page and list. The revised Chromium suite passed 67/67. The web suite passed 49/49 with zero Svelte diagnostics. PostgreSQL race tests, staticcheck and generated code comparisons passed.

### M2 review and regression checks

Independent QA on `cb02b93` passed the 67 Chromium cases and five extra probes including concurrent edits, independent nested deletion batches, touch drafts and session changes. The original suite also passed in WebKit and Firefox. Both reviewers requested changes.

- Review A reproduced stale Board moves after a card became an epic. It also identified destination scope ordering, nested null handling and valid multiline documents that exceeded the node limit. `2527ebc` addresses all four, including bulk edits, populated upgrades, 20,000-character plain descriptions and explicit nullable scalar values. Invalid moves cannot commit issue history, revision changes or retry receipts.
- Review B reproduced discarded pasted content, unintended edits after conflict reapplication, misplaced or missing Undo after delayed deletion and stale initial reads hiding a post. `82a6a34` and `f0c6646` address these. Browser tests delay real responses, navigate between panels, check the unsaved draft, paste both plain and formatted content and verify unrelated concurrent labels and priorities after a deliberate reapplication. `db5e8cc` adds and tests the M shortcut to focus the composer from History.
- The revised five-case focused browser run passed on Chromium and WebKit. All 51 web unit tests and the revised 73 WebKit cases passed. Both independent reviews and QA have been requested again.

### M2 performance baseline

Run `STILL_RUN_LOAD_TESTS=1 sh ci/test-go.sh -race=false -v -run '^TestLargeIssueView$' ./internal/issues` against a disposable PostgreSQL container. Results below are p95 wall times in the Go HTTP test harness, including permission checks, SQL and response encoding. The run uses one caller, two warm-ups and 30 samples per route. The synthetic project has 10,000 issues including a 301-item tree. These measurements exclude browser rendering, public network latency and concurrent production traffic.

| Operation | Earlier p95 | Revised p95 |
|---|---:|---:|
| Full Board | 355 ms | 75 ms |
| 200-issue priority edit | 353 ms | 49 ms |
| 50 roots on page 2 | 20 ms | 22 ms |
| One complete large epic | 27 ms | 28 ms |
| Filtered and grouped | 55 ms | 58 ms |
| Single issue | 3 ms | 3 ms |
| Issue creation | 3 ms | 4 ms |

PostgreSQL's execution plan showed two aggregates repeated for 9,999 cards. Aggregating by the selected IDs and batching writes brought both slow operations below the provisional latency targets. The full Board payload was still about 6.2 MB in this fixture.

An initial Chromium run that created the entire 10,000-card DOM failed to filter within 90 seconds. `e58c7eb` limits first rendering to 50 cards per column and keeps counts, search, keyboard focus and placement correct across a boundary. The normal browser suite includes a 52-card regression. `343d669` adds `make test-scale` for the isolated Go workload above and a separate 10,000-card browser fixture. On one local Chromium run the first 200 cards were visible after 458 ms, filtering to the final card took 86 ms and switching to the list took 237 ms. These timings include two animation frames after each observed result. They are single observations, separate from the API percentiles.
