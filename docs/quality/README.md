# Still quality record

Each phase starts with a plan and scoped implementation. Two independent reviews examine the candidate, covering correctness and security plus product behavior and maintainability. A separate QA run exercises observable outcomes. A failing gate reopens the work. Record fixes, rechecks and material test gaps before closing the phase. All fixture data and services are local. GitHub is tested against a local fake; see [M8](m8.md). Other third-party integrations are deferred.

See [Release 1 verification](#release-1-verification) for the browser, recovery, load and review evidence for M0–M7. The [interface comparison](ui-parity.md) covers the follow-up work on page layouts, keyboard focus and draft recovery.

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
- The revised five-case focused browser run passed on Chromium and WebKit. All 51 web unit tests and the revised 73 WebKit cases passed. The clean archive of `2527ebc` also passed CI with 73 Firefox cases.

### M2 second review and regression checks

- Review A confirmed the first four fixes, then identified valid comments and multibyte bulk edits that exceeded the default HTTP budget. Two new tests failed with 400 before `36b0120`. They now pass for a 10,000-character comment, a subsequent edit and replay, and 200 expected and replacement titles of 255 characters each. Tests check the byte boundary and one byte over. `7260778` persists an M1 receipt before upgrading, retries through the current handler, checks the issue identity and confirms a changed payload conflicts without advancing counters.
- QA's first run passed 71/73 on Chromium. A fresh isolated rerun with extra probes and synchronized repetitions passed 86/86. The unsynchronized tests used a contenteditable fill that sometimes appended text and a disappearing button that could indicate an in-progress save. `9bdcddc` explicitly replaces selected text and waits for the final PATCH. The same change protects selected text against empty clipboard slices. `bb0270f` scrolls a focused Show more button into view on J and provides direct access to a newly created card beyond the visible slice.
- The four focused browser cases passed three consecutive times on Chromium and twice on Firefox. WebKit parsed an image-only clipboard fragment as a trailing break. An isolated probe confirmed zero plain text and a single hard-break node. With `214e1df`, WebKit passed all eight repetitions.
- Review B showed that losing the response entirely could make Undo unreachable when the issue disappeared after a refetch. `557a71e` retains the original request and retry key at project and session level. Five Chromium regressions verified panel recovery even after a 404, row and bulk recovery after navigation, a separate edit, explicit dismissal and role changes. An initial parallel WebKit run used the old alert markup with a newer role-change test. The updated WebKit run passed all eight retry and latency cases.
- Review A's third check confirmed the decoder and receipt changes. It identified oversized JSONB arrays in the history of 200 documents with 10,000 short lines apiece. `0a60d2a` writes history in bounded groups, preserves old body versions and reuses the unchanged documents in PostgreSQL. A forced failure in the final group rolls back all 200 edits, snapshots and the retry entry. `6a4c408` distinguishes assignments between accounts with identical display names.

### M2 integration checks and remaining races

- `6a4c408` passed all 78 browser cases on Chromium, WebKit and Firefox. Independent QA also passed four repetitions of 11 sensitive scenarios, 53 web unit tests and 64 Go race tests. Additional review probes below found gaps beyond that suite.
- The UI review reproduced a window focus refresh offering reapplication before the original write settled. A late response could then erase newer edits. `95a1093` locks each in-flight draft across panel instances, applies completions only to their own submission, and defers toolbar updates until after document reconciliation. `0392766` holds real 200 and 409 responses across refocus for title, points, description and existing comment. The test verifies the next explicit save, the persisted version where applicable and browser errors. The eight new Chromium tests and all 13 focused WebKit tests passed.
- The server review reproduced a change from one label named “API, Web” to two labels named “API” and “Web” disappearing from activity. The new regression failed before `c8569c1`, then passed for both directions and for a literal quoted name. Backend review A passed on that commit after 49 race-enabled tests, with the two opt-in workloads already verified separately.
- Plain TypeScript could not resolve the named Svelte button exports. `87e9d04` extracts the shared type and variant definitions, preserves the markup and public exports, and includes `tsc --noEmit` in the regular check. TypeScript, Svelte, production build and all 56 web unit tests passed.
- UI review B passed through `87e9d04`. The independent reviewer exercised 39 Chromium and 16 WebKit cases, checked all eight forced refetches during title, points, description and comment saves, verified no editor page errors and checked TypeScript and button equivalence. A pending save across closing and reopening the editor is included in M3 navigation coverage.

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

The separate `TestLargeDocumentHistory` case in `make test-scale` edits 200 issues, each with a 20,000-character description spread over 10,000 lines. The test verifies all 200 before/after documents, priorities, a single revision and the replay. One local edit plus retry went from 9.26 s with chunking alone to 5.61 s after server-side document reuse and 4.35 s after removing the bulk document reads. This is a stress case, well above the ordinary write latency target. It took 6.70 s in a separate QA run and 26.60 s during concurrent verification. Concurrent verification also pushed the standard workload above its provisional targets. These results do not establish multi-user production capacity. On the same code the standard 200-item priority change measured 39 ms p95 and the 10,000-issue Board read measured 52 ms p95.

### M2 gate result

**Passed both independent xhigh reviews and high QA.** QA verified all 86 Chromium cases on `0392766` with no retries. On `87e9d04` it checked the button extraction and TypeScript and ran independent 390×844 touch probes in Chromium and WebKit covering comma-containing label sets, title conflicts and delayed comment submission across a remount and refocus. Both comments persisted exactly once. The development Docker stack runs `87e9d04` on loopback. Physical mobile hardware was not used.

On `87e9d04`, the full WebKit and containerized Firefox suites each passed all 86 cases. The clean-archive Firefox run also checked generated code, Go modules, static analysis, race tests, Svelte and TypeScript, production builds and 56 frontend tests.

## M3

The [M3 delivery contract](m3.md) records the planner’s scope, workflow invariants, API, shared component interfaces and test matrix. M3 extends the same per-project ordering and transaction protocol. Sprint tracking starts in M4.

### Candidate checks

The integrated Go race suite passed at `211e1a5`. It covers upgrade, scopes, permission checks, grouped placement, concurrency, impact preview, replay, reassignment, immutable history and restoration. The frontend passed all 76 unit tests, Svelte and TypeScript checks. Browser coverage in `e145849` includes a stale preview with a new arrival, a real saved write followed by a dropped response, cross-board pending writes, keyboard focus after expansion, drag, touch emulation, Axe checks and both color schemes at 390, 760, 1024 and 1440 pixels. Independent review and QA are still open.

The local `make test-scale` run includes 10,000 cards and 500 sparse epic rows. Chromium initially rendered 200 cards and 6,560 DOM elements. Grouping rendered 20 rows and 1,173 elements, then expansion focused the first newly exposed card. First paint took 554 ms, a search for the last card took 116 ms and switching to All issues took 149 ms. The separate 30-sample Go workload measured 74 ms p95 for the full Board and 70 ms p95 for a 200-item edit. The maximum-document history edit and retry took 5.20 seconds. These observations are from a single local host.

### Review and QA corrections

The first independent QA run passed all 106 Chromium cases on `e145849`. Separate WebKit and containerized Firefox runs each passed the same 106. Additional independent checks found issues outside that suite. These findings kept the gate open.

| Finding | Correction and evidence |
|---|---|
| Aliases and repeated property names could overwrite a supplied version. | `6c318dc` checks decoded JSON key tokens at every level before processing writes. The originally accepted DELETE now returns 400. Tests check the board, audit, revision and retry records. |
| A move into a deleted epic could report its known anchor as missing. A second review found the same problem when a column was deleted after reassignment, or an anchor moved out of an epic before its deletion. | `88941e0` and `0d5f30b` cover scoped anchors and removed destinations. The latter checks history for the old container and position version on a missing destination. Both additional cases reproduced 404 before the fix. Two subsequent targeted PostgreSQL race runs passed with 409 for prior destinations and 404 for unrelated and foreign references. |
| A failed cards read could leave the previous scope visible. Invalid board URLs lacked recovery. | `ac67839` checks the board directory against cached snapshots and offers a route back to the default board. The tests change scope or delete an epic while the cards read returns 503. |
| Keyboard focus could fall back to the page after changing rows, deleting cards or reordering and removing columns. A field conflict could lose the proposal on remount. | `74f376f` follows a surviving card or column, or a nearby rendered control. A proposal remains available for explicit reapplication even if an independent status change moves the card. |
| Settings and new-issue forms retained unavailable epic labels. Deleting the original column could strand a draft. | `5e8a9ad` revalidates references and makes drafts accessible from surviving columns. When a destination no longer exists, creation requires a new choice. A surviving column's own draft has priority. |

The 11 browser checks in `f7912f0` reproduce the reported UI cases. They passed in two targeted Chromium runs. Additional coverage exercises moves to previously empty epics and paging in 500-row and 2,500-card position pickers. Initial UI checks after the changes passed 80 frontend tests, formatting, Svelte and TypeScript. The M3 fixture continues to use synthetic data only.

### Refresh and pending-write checks

The first recheck passed all 118 Chromium and WebKit cases. Firefox failed a keyboard focus assertion after a column reorder. Supplemental QA also found that receiving a renamed board's directory before the cards could unmount an editor or displace focus. Reviewers reproduced a stale My work count and lost scope defaults after failed reads, a remounted confirmation that could duplicate an issue twice, a reverse priority proposal after a successful save, and actionable references to removed epics.

- `d9ba3cb` preserves compatible views during split reads, waits for a reordered column to settle before restoring focus, applies acknowledged scope and card edits before refetching, and uses the newer project count. The Firefox column probe passed 16 times after this change. The old build also passed 16 isolated attempts, so the full suite remains important.
- `bb15864` observes the original in-flight submission from the reopened editor and rechecks epic destinations. `5cbbe47` adds eight end-to-end cases including delayed and failed responses. The 31 targeted Chromium cases and 84 frontend unit tests passed.
- The backend reviewer raised a further edge case after passing the previous candidate. An unrelated title edit changed how a revoked assignee was reported. The regression reproduced this difference. `87ce8b7` requires a real placement change. The final independent backend review passed 63 top-level tests across two disposable race runs, including both large-project cases. The separate non-race performance measurements above remain the timing reference.

### Confirmations during interrupted refreshes

The last full run on `87ce8b7` passed all 126 cases in each of Chromium, Firefox and WebKit. The clean Firefox run also verified generated code, static checks, race tests, formatting, types and 84 frontend unit tests. The 10,000-card run measured 80 ms p95 for Board and 67 ms p95 for 200 ordinary edits. The deliberately heavy history writes took 8.48 seconds. First display took 771 ms and the last-card search took 163 ms. These measurements were taken before the targeted corrections below and are local results.

The extra review and QA probes found six failure paths and loss of Add issue focus across three layouts. All nine now have [browser regressions](../../web/tests/board-resilience.spec.ts).

- `358d984` preserves Add issue focus through an external reorder, including narrow grouped layouts. Enter still uses the original column.
- `82d4fab` keeps independent edits while requiring explicit replacement of unavailable proposed values. Both status controls use the latest workflow.
- `993c1df` applies confirmed limits and removes deleted cards even after a failed read. After a scope expansion, a retry replaces partial WIP totals until the matching card set arrives.

On `a792801`, 54 focused unit tests and 55 Chromium checks passed with clean Svelte and TypeScript checks. Independent QA passed the nine new cases in WebKit. The focused rerun reused the earlier backend and cross-browser evidence. Docker compilation now limits parallelism and targeted UI checks can skip interruption tests without changing the default release suite.

A subsequent review found three sequences outside the earlier tests. `77d880c` uses the workflow that the user confirmed if options are older, hides pending counts for an incomplete scope, and resets deleted details and affected list snapshots. The tests hold a broader scope response open, interrupt both reads after a populated column is deleted from a newer board, and exercise Forward after deletion with a failed detail read followed by Undo. All 18 targeted Chromium cases passed with one worker and Svelte and TypeScript reported no errors.

The recheck identified an interval during Retry where the removed column could become actionable again and a loss of switcher focus after broadening scope from the keyboard. `b6686cf` keeps incompatible workflows hidden while fetching and remembers the control across remounts. The tests now pause the response and check the intermediate state, focus and next keyboard action. All 15 targeted Chromium cases passed with clean Svelte and TypeScript checks.

**Gate result** · Independent backend review passed on `87ce8b7`, with no subsequent backend code changes. The frontend reviewer and QA both passed `b6686cf` after inspecting the final correction and the shared Chromium run. The last two corrections have targeted Chromium evidence only. Cross-engine release coverage remains part of M7.

## M4

The [sprint contract](m4.md) records the planner's findings, lifecycle decisions, ownership and verification criteria. The first milestone with real sprint tracking must include every earlier issue mutation path before a sprint can be activated.

### First M4 verification

- `c3cb7e9`, `8398ef9` and `6abe6d2` add sprint storage, commands, history, lifecycle and discovery. [The Sprint 24 test](../../server/internal/issues/sprint_capture_test.go) drives real HTTP writes, checks remaining work after each action and verifies that close and subsequent reopening leave the historical sequence intact.
- The first targeted PostgreSQL run passed 25 checks and caught a rank collision in the test setup. The multi-batch fixture now allocates ranks above the project's current maximum. Its isolated rerun passed. With the [M4 regression suite](../../server/internal/issues/sprint_events_test.go) in place, 71 top-level race tests passed across the database, HTTP helpers and issue packages. The optional large workloads were excluded. The [event model test](../../server/internal/change/sprint_test.go) separately passed 1,000 deterministic transitions against direct recounts.
- `9bf2654` and `a6d8313` add the Backlog, sprint controls, issue forms and All issues changes. The first UI run passed 11 of 12 cases. The completion conflict could present two alerts. The corrected dialog gives one alert and requires reviewing new counts before resubmission. A single-worker follow-up passed 21 Chromium cases, including the corrected conflict, stale reads, touch planning, earlier Board and list behavior, and responsive layouts. The [browser tests](../../web/tests/sprint-lifecycle.spec.ts) also cover lost responses and actual carry-over. Inspected Backlog at 1440px in light mode and 390px in dark mode. Prettier, Svelte and TypeScript checks and 75 focused frontend unit tests passed.

### M4 review corrections

The independent QA run passed 14 WebKit cases on `aeeb13c`. The two reviewers found additional cases requiring changes.

- Two database regressions failed before the fixes. Chunks from one transaction could cross midnight or the effective baseline. `26779d6` uses one database timestamp after locking, across all event and issue history chunks. A missing query argument during the correction was caught by the same tests. `395c477` advances past a non-progressing leap-year boundary in Go’s recurring timezone rules. New York on 31 December 2028 and 1 January 2029 now works with the Go timezone archive used in the image. All 16 targeted race checks passed, including 66-card bulk and workflow writes, untracked imports, invalid calendar dates and immutable close. The independent backend recheck passed.
- `4241532` keeps a concurrent schedule when the original Start dialog supplied automatic defaults, retains editable draft values when a date locks, clears obsolete anchor alerts and keeps search in the Backlog URL. `f2a273e` revalidates both the visible issue types and the updated sprint directory before a conflict can be reapplied. The 13-case Chromium recheck and 44 focused unit tests passed.
- The reviewers found that a real sprint named Backlog could still look identical to another sprint or to a proposed move out of a sprint. `cb680a7` distinguishes reserved names and escapes its own display prefix. [The browser tests](../../web/tests/sprint-recovery.spec.ts) confirm separate move and carry destinations by ID, including an exact display-label lookalike, and compare a conflicting assignment against the unplanned option. Three further Chromium checks and 25 focused unit tests passed. Formatting and Svelte and TypeScript checks passed on the sequenced changes.
- `0c64b8b` shows the exact saved name beside an editable proposal, alongside the peer's current schedule and non-working days. This prevents a rename comparison from using a picker label as a stored name. The new test confirms the difference and abandons the proposal after reviewing the latest values. Five Chromium cases and the static checks passed.

**Gate result** · Both independent code reviews and independent QA passed. Backend review passed on `395c477`. No server code changed afterward. The frontend and QA rechecks passed `0c64b8b`. The final UI corrections used focused Chromium and shared evidence. Full cross-engine and load validation remains scheduled for M7.

## M5

The [reporting and timeline contract](m5.md) records the planner's findings, calendar rules, cache boundaries and verification plan. The existing sprint history supplies all calculations.

### M5 verification

- `b6f4d3c` defines the API. `3213ed3` streams sprint history, returns lightweight Timeline rows, and caches shared configuration and calculated reports. Authorization and personal projections remain database reads on every request. The initial compile exposed a method-name collision with the older issue activity helper. The fix includes both callers.
- Thirty targeted Go tests passed with race detection across three runs. The pure tests exercise both Sprint 24 series, direct recounts after generated changes, daylight-saving boundaries, leap days, calendar extremes, one-day and overdue sprints, and independent page windows. The PostgreSQL cases cover closure and carry, later edits and deletes, unavailable links, revocation and late cache fills. The optional large document workload remains a separate release check.
- `0ff26e8` adds `make test-cache`. In an isolated Docker stack the check warmed both report units and project options, confirmed cache hits, stopped Valkey and compared the returned data against the saved responses. The app remained ready and returned identical values. After restart and the breaker delay, responses still matched and hits resumed. Run this separately from the default CI script.
- `bb76624` and `dd24b7a` add the report views, test histories and browser journeys. Svelte and TypeScript checks passed with no application diagnostics. All 13 report unit tests passed. Chromium passed 11 of 11 on the second run, including WCAG scans, keyboard, touch, exact focus, narrow dark and wide light layouts. The first run correctly rejected an attempt to activate an empty sprint. The corrected test uses an empty effective history, alongside an untracked archive and a planned sprint with no issues.
- The Sprint 24 fixture runs through PostgreSQL and the browser. On 22 December 2026 it shows 31 points remaining versus a 12-point guideline and nine issues versus a three-issue guideline. The archive traverses a leap day and 101 changes across separate date and event windows. The mobile layout now wraps long metadata and keeps undated labels clear of the sticky issue titles.
- Backend review passed on `0ff26e8`. Each uncached report reads the event stream through the selected revision. M7 should profile full-history cost with the large workload.

### M5 review corrections

The first independent WebKit run passed all 11 tests. The UI reviewer identified five additional cases. Seven focused Chromium regressions reproduced all five before the fixes.

| Observed failure | Correction |
|---|---|
| A 404 followed by a temporary failure made stale private rows visible again in both views. | `3a9454f` discards denied query data. A new successful read is required before rows return. |
| Deleting from a report could leave dead links visible or lose focus when the refresh failed. | The same change cancels old reads and updates Timeline rows, parent progress and historical availability before closing the panel. |
| Reloading a panel opened from the second event for an issue returned focus to the first. | The URL records the event sequence. Closing removes the sequence and restores the matching event if available. |
| Timeline used the viewer's date for sprint state. | `a755242` uses the sprint's calendar for Scheduled and Overdue, and the viewer's date for Today. The regression uses Honolulu and Jakarta. |
| Collapsing an epic repeated on the second page left a stale URL. | The same change selects the page containing the epic and keeps focus on its toggle. |

The corrected build passed all 35 Chromium checks, including issue drafts, deletion, Undo and Board recovery. The report and shared-state suites passed 30 unit tests. The Svelte and TypeScript checks reported no diagnostics.

The second WebKit run passed all 18 cases. Re-review reproduced three longer sequences in Chromium. Switching from an allowed points view to a denied issues view and back during an outage exposed the other cached unit. Reloading a parent issue lost the original event. Back after collapsing an epic could restore a page that no longer existed.

- `facda0c` purges inactive variants of the denied sprint and retains the opening event and issue across related-issue navigation.
- `4d28ff5` ties the expansion state to each history entry and navigates to the page containing the epic. The first correction still used the previous route's query string after a shallow navigation. The trace confirmed the browser had already changed the address. The final correction passed 23 Chromium cases and the application checks.

WebKit passed 20 of 20 on `4d28ff5`. The reviewer confirmed the individual fixes and identified a separate cross-view disclosure. The test warmed Burndown, received 404 on Timeline, went Back and returned 503 on the Burndown read. The original build redisplayed the cached issue titles.

`f1180c6` applies project access changes in the shared session query cache. It evicts other views after project denial, cancels stale reads and handles removal from the project directory. Unit coverage distinguishes transient failures, individual missing objects and unrelated projects. After correction, 33 unit and 52 Chromium tests passed, including Board, Backlog and report recovery. Svelte and TypeScript checks reported no diagnostics.

The focused WebKit recheck of `f1180c6` passed 8 of 8, including browser Back during the simulated outage and a subsequent authorized retry. UI review confirmed the access correction, then found a keyboard focus issue on Timeline when navigating from a story to a sub-task. The new test reproduced focus returning to the first row after a reload. `44891ff` preserves the originating issue in both report URLs, independently of the panel's current issue. All 22 report cases passed in Chromium. Svelte and TypeScript checks were clean.

The focused WebKit recheck of `44891ff` passed 9 of 9. UI review then found that going to Full view and returning via Back remounted the report without its opener. Two Chromium tests reproduced this. `4395bd4` stores the opening issue and event number in router state as well as the URL. Both reports now restore focus through Back, Close, Forward and Escape. Chromium passed 39 of 39 with Board and issue-panel coverage. WebKit passed all 11 focused recovery tests. Both isolated stacks were removed.

**Gate result** · Both independent code reviews and independent QA passed. The backend passed on `0ff26e8`, with no later server changes. The UI and final QA passed on `4395bd4`. For a removed opener, focus can fall back to the first surviving link or selected tab. Preferring a nearby link on long reports remains a non-blocking improvement.

## M6

The [collaboration plan](m6.md) records decisions on private project content, document versions, viewer discussions, upload lifetimes, in-app notifications and acceptance checks.

### Implementation and checks

- The M6 contract and migration are `ff0769f` and `dadd1ac`. The [write pipeline](../../server/internal/change/transaction.go) rechecks target access when publishing an upload and scopes Inbox actions to a signed-in member. [Delivery](../../server/internal/notify/notify.go) and changes to source records share a transaction.
- [Page tests](../../server/internal/docs/anchors_test.go) cover competing saves in both orders, two viewers using overlapping selectors, forged input, ambiguous text, Unicode and revocation. [File tests](../../server/internal/files/cleanup_test.go) check interrupted cleanup, late object creation and storage I/O without open project transactions. Separate tests cover the 25 MiB limit, type and dimension mismatches, the upload receipt and private downloads.
- Server review A initially failed. `1625809` keeps prior comment image bindings, restores retained chip backlinks and permits resolution on a removed root with surviving replies. `5bdf999` fences late or uncertain uploads and bounds file transfers. `1d27d00` moves storage administration out of the application. A real RustFS restart test allowed attachment reads, writes and deletion and rejected access outside the prefix, listing and policy inspection. `4adc51d` binds selectors to a page revision and replaces the global Inbox cutoff with one unread boundary per project. An [overlapping transaction test](../../server/internal/inbox/inbox_test.go) left the delayed, lower-numbered notification unread.
- A fresh server review passed through `c409451`. The one-hour stage and two-minute transfer bound normal uploads. If cleanup has already removed a suspended stage and a completed transfer also loses its compensating database write, an untracked object could remain. Operational reconciliation should compare a consistent backup of metadata and private objects.
- Browser review B initially failed. `c6c14a7` and `29e36b6` hide private content and recheck access after a denied mutation, clear discussion parameters when switching issues and allow mentions when creating issues. The first denial test caught a crash during an active query reset. The corrected branch hides the shell before clearing its cache and restores Retry during an outage. `c409451` preserves same-editor clipboard references, updates live labels, rejects unsupported tables and keeps overlapping highlights addressable.
- Svelte checks and TypeScript passed with 89 focused unit tests. The [editor checks](../../web/tests/docs-editor.spec.ts) exercise slash commands, rich clipboard transfers, live and historical issue chips, overlapping selections, version mismatches and survivor controls. The [private file scenarios](../../web/tests/attachments.spec.ts) verify authenticated bytes, explicit empty-cookie denial, retained history and retry after a lost response. The [discussion checks](../../web/tests/collaboration.spec.ts) include duplicate-safe comment and worklog retries, mobile notification links and moderation. The [page scenarios](../../web/tests/docs.spec.ts) cover templates, moving, duplication, deletion, draft recovery and restore as a new version.
- Accessibility scans exposed two label mismatches. `52372fc` moved extra instructions beside the file button and `d635a11` included the visible unread count in the Inbox name. The initial broader Chromium pass stopped at six occurrences of the second issue after 57 passes.
- `dd282f7` adds `make test-dependencies` to the CI sequence. An isolated run verified Valkey fallback and recovery for both reporting units. With RustFS offline, previously committed uploads replayed, new uploads returned 503 and issue edits succeeded. After restart the failed upload succeeded under the same key. Application restart removed a staged row and a deleted object, leaving exactly one live attachment and one private object.

- A second browser review identified stale content after denied issue creation, lost references on conversion to a code block and missing labels on reopening a draft. `d7165c3` filters draft ID lookups to live items in the selected, accessible project. Discovery, worklog and restored-chip race tests passed. The editor now rejects destructive code-block conversions, leaves annotated hyperlinks navigable and rechecks denied draft writes. The focused unit suite passed 92 cases.
- First independent QA passed 13 focused database race tests, including the restored-chip case, with one separate scale case skipped. WebKit passed 14 of 15 scenarios. The test proxy had forwarded a multipart upload without file bytes. `86e2507` lets the real browser deliver and commit the upload, verifies the 201 and simulates loss of only its response. The three affected WebKit retry cases passed on a focused rerun.

### Final M6 gates

- Server gate A passed on `5b34b22`. The operations recheck had found a timing race between expiring stages and restarting a still-running worker. `7c86c3e` first stops the old app, verifies the pending records before restart and checks cleanup separately from readiness. The isolated Valkey and RustFS drill then passed, including the retained object count.
- Product gate B passed on `0088876`. A final review of issue references and hyperlinks led to native pointer handling in the reader and protection of named links during code-block formatting. Chromium and WebKit both opened a highlighted issue link and retained a named URL through a formatting attempt and page save.
- Independent QA passed all 17 M6 scenarios on WebKit at `5b34b22`. A final WebKit recheck passed 9/9 editor scenarios on `0088876`, including two additional link regressions. The 98-case Chromium regression selection passed, including the new cases and the previously ambiguous short-viewport keyboard test. The issue details and attachment regions are distinct. The test now identifies the intended scroll region by name. All selected desktop, narrow, light and dark accessibility checks passed.
- The [board settings](../../web/tests/board-settings.spec.ts), [sprint discovery](../../web/tests/sprint-discovery.spec.ts), [issue directory](../../server/internal/issues/discovery_test.go) and [board scope](../../server/internal/issues/placement_test.go) checks cover the My work count and routing decisions. Committed-response retry tests now include collaboration. Large-history and whole-release coverage remain part of M7.
- The local stack was rebuilt and migrated. Docker reported all four services healthy, with only the app bound to loopback. All fault injection and seeded accounts used disposable stacks.

## M7

The [administration and release plan](m7.md) records identity, CSV, recovery, verification and delivery decisions. External provider connections remain deferred.

### Release candidate checks

- The [administration guide](../operations/administration.md), [offline CSV guide](../operations/csv.md), [recovery procedure](../operations/restore.md) and [HTTP permissions matrix](permissions.md) describe the supported workflows and operating limits.
- The populated M6 upgrade preserved workspace membership, existing sessions, project counters and prior audit entries. The database refused to rewrite existing audit entries and refused a lossy downgrade after workspace activity. Concurrent changes to the last administrator and revoked writes waiting for a lock have regression tests. The latter covers both fresh requests and receipt replay.
- The [permission inventory](../../server/internal/httpserver/permissions_inventory_test.go) covers all 114 OpenAPI operations. The initial run retained a previous administrator’s project key in a reused test slice. Fresh decodes plus an independent check of the unauthorized response bytes resolved the false positive. All three authenticated role runs passed. This is representative request coverage. Individual feature tests cover additional transitions, current visibility after a grant change and rollback.
- The [CSV integration tests](../../server/internal/issues/csv_integration_test.go) exercised a forced audit failure inside import, live and deleted key conflicts, parent-first insertion, retries, sprint states and round trips. Browser checks exercised a lost success response, filtered and selected exports, untracked sprint reports and the next issue number. Imported files cannot supply past sprint events.
- The [recovery rehearsal](../../ci/restore.sh) restored a named point with PostgreSQL 17 WAL and matching private RustFS data on fresh volumes. It verified an earlier change, excluded a later change, compared history and actual file bytes, tested both report units with an empty cache, rejected the prior session and challenged an enrolled user. It also verified a subsequent write. The rehearsal is local. Production recovery times, archival continuity and retention are unmeasured.
- Initial browser failures led to handling a new fragment on a previously open password reset form, waiting for the new screen before filling a reused label, and keyboard access to a scrolling settings region. All nine Chromium scenarios and a separate mandatory enrollment run passed. Visual inspection led to a compact settings picker on phones. A 360px dark-mode check confirmed the active section remained visible. On `4277f2c`, independent WebKit QA passed 9/9 plus 1/1 in a fresh mandatory enrollment stack, including eight automated accessibility scans. Dedicated credential tests disable traces and screenshots. No manual screen-reader assessment was performed.
- Formatting, Svelte and TypeScript checks passed with all 204 frontend unit tests. Staticcheck identified an error name, repeated cache assertions, a first-rune loop and a test status literal. After `7c591b1`, regeneration, module verification, vet and Staticcheck passed.

### Review corrections and regression checks

- Both first-pass reviews requested changes. `0130d26` verifies every enrolled seed before serving, including an already migrated restore. The wrong-key restoration test originally left the throwaway key in the invoking shell. `7c0bf36` confines it to a subprocess. Both key cases then passed on a fresh recovery target.
- `81b7004` rechecks the captured session in the same read snapshot as the actor, directory or security details, records workspace lock waits and enables verified authenticator replacement. A promotion between middleware and handler now returns 401. Recovery after the last code, expiry, retries and factor attempt limits passed with PostgreSQL and Go’s race detector. `7631e0c` tests tag uniqueness and setup preservation on upgrade.
- `eede5ae` binds recovery codes to a fresh session check and accounts for a shared cookie changing across tabs. The policy test covers a failed recheck, replacement under mandatory two-step sign-in, a rejected old code, an account switch while the kit is open, and ordinary enrollment. Invitations, join requests and password resets accept internationalized email addresses.
- `159c437` prevents creation and duplication outside the browser-safe integer range. `ead5e1b` limits imported numbers to 2,147,483,647, prevents unfinished issues from disappearing into completed sprints and previews the first non-Done column for blank statuses.
- The first full Chromium run passed 206/212. A temporary project sorted ahead of the shared fixture in five tests. One editor missed a changed issue label on draft reopen. `f1f0407` isolates the temporary project and evicts cached content on denied settings reads or writes. `8a58711` refreshes mounted links from the component’s authorized lookup. The focused Chromium run passed 52/52. Four runs each of the late settings denial and draft reopen cases passed, with both immediate and deliberately delayed link responses. Frontend checks passed with zero Svelte warnings and 207 unit tests.

### Local performance

The [issue view workload](../../server/internal/issues/discovery_load_test.go) and [burndown workload](../../server/internal/issues/report_load_test.go) exercise authenticated HTTP handlers against Docker PostgreSQL. Measurements use a single reader, 30 samples after warmup, a constrained Go process and no browser or HTTP transport time. Results here describe this machine. The ordinary API targets are 200 ms p95 for reads and 300 ms for writes and uncached reports.

| 10,000-issue scenario | p95 |
|---|---:|
| Tree page 2 | 21.8 ms |
| Large epic page | 41.3 ms |
| Filter and group | 55.7 ms |
| Issue detail | 3.3 ms |
| Workspace search | 13.0 ms |
| Full Board, 6.34 MB response | 78.5 ms |
| Create an issue | 4.9 ms |
| Change priority on 200 issues | 61.7 ms |
| Uncached burndown, points / issues | 70.2 / 85.2 ms |
| Unavailable cache, points / issues | 56.0 / 63.4 ms |
| Warm in-memory JSON test store, points / issues | 1.8 / 1.8 ms |

The report had 9,000 starting issues, 10,000 changes in 14 days and 100 events in the first page. Both units agreed byte-for-byte across cache modes. The fallback workload used a missing socket. The separate Docker dependency test exercises real Valkey. In a single Chromium scale run the first visible cards appeared after 447 ms, search found the final card in 136 ms and All issues opened in 180 ms. The Board initially rendered 200 cards.

#### Document history

The first [maximum document stress case](../../server/internal/issues/history_load_test.go) took 5.07 seconds. Each of 200 issues had 20,000 characters over 10,000 lines. Scalar edits copied both rich documents into every history row. With `df7087e`, each document version retains its exact rich body and plain text once. The activity feed reads compact history. The internal `issue_history_full` view reconstructs documents for inspection, without relying on live content. Reading hundreds of expanded historical documents is still expensive.

The paired workload used disposable databases, the same Go concurrency limit and the same three priority changes with different receipt keys. Every replay returned its original response. All 600 history entries retained the expected priority, text and full document. The older build used its original history table for verification.

| Local measurement | Before, `7631e0c` | Versioned documents, `df7087e` |
|---|---:|---:|
| Three individual 200-issue edits | 5.292 / 5.258 / 5.316 s | 67 / 63 / 65 ms |
| Replay range | 6–7 ms | 8–10 ms |
| Populate the 200 issues | 403 ms | 438 ms |
| History and document storage before edits, including indexes | 0.03 MB | 2.70 MB |
| Growth for 600 edits | 16.91 MB | 1.43 MB |
| One maximum document replacement | 186 ms | 164 ms |
| Apply 200 CSV rows, 1,000 characters each | 40 ms | 46 ms |
| Ordinary 200-issue edit p95, 30 samples on 10,000 issues | 71.7 ms | 50.6 ms |

The [populated schema-8 upgrade](../../server/db/issue_documents_load_test.go) took 84 ms for 10,000 issues, including 200 maximum multiline documents, and the new table and indexes used 4.73 MB. These synthetic documents compress well. The individual timings are observations on a local Docker host. Capacity planning needs representative text, concurrent users and the deployment’s actual storage. See the [upgrade and recovery notes](../operations/restore.md#issue-history-and-schema-upgrades).

### Follow-up review findings

- On `ec27f58`, WebKit QA passed 22 focused scenarios and the mandatory policy test. Both reviewers found additional cases outside that run. These included an enrollment key shown after a tab change, an administrator’s link still visible when verification failed, and an interrupted CSV confirmation cleared by a failed project refresh.
- The private-link test reproduced the stale display before `a4eb561`. The updated dialog hides the link and its copy control, retries only in the same verified session and closes after an account change. `01ce58d` protects the earlier enrollment step. Its test leaves for an authenticator app, returns while verification fails, continues with the original anonymous challenge and checks an actual sign-in from a sibling tab.
- `3496707` expires the originating session even after leaving a settings form. Both project directories now evict revoked entries. The browser test removes an administrator’s private grant in a separate session, observes the new directory, simulates an outage and returns to Board. Neither the project name nor the card returns.
- `8da0394` lets the server normalize invitation addresses with the same rules as sign-in. A dotted capital I and accented local part survive the invite and sign-in flow. The tests also create two accounts with the same name, verify the selected lead against the ID in People and check access for both before and after an explicit grant.
- `a767028` retains an ambiguous import while the subsequent project refresh fails. `e78d845` deduplicates label assignments by database ID. The PostgreSQL round trip keeps both Greek sigmas and just one copy of an ASCII label with two case variants. All 12 CSV tests passed with race detection.
- The first clean run on `a4eb561` passed all server, dependency, policy and restore checks. Chromium passed 216/217. The draft link still missed an early 200 response containing the correct ID and renamed title. `6e31783` subscribes to query data even when the lazy editor has yet to read it. Chromium then passed the 26-case focused run and the separate enrollment test. The frontend suite passed 211 tests and the project type check reported no warnings.

### Session changes and private project recovery

- WebKit passed all 220 regular tests on `01ce58d`. Separate QA passed 26 focused scenarios and one mandatory enrollment scenario. Both reviewers found cases outside those tests. A toolbar could keep the session tag from its first render, and a failing preflight request could mask a concurrent access denial.
- `b5e2ea1` checks the issuing session on each invitation and CSV request. The browser test changes a password while the invitation dialog is open and verifies that the administrator can still obtain the new link. It changes the password again while All issues is open, logs out at export dispatch and verifies a real 401, return to sign-in and removal of private issue rows.
- Two tests with controlled response order deliver a 503 first, then a 401 or 404 from the other import request. The first ends the session. The second hides the project and file controls through Back and a directory outage. A successful refresh restores access. The separate lost-receipt test still preserves the original key through a transient failure.
- `f1f78de` shows account identifiers on lead and access choices even when names differ only by whitespace. The unit tests cover colliding short identifiers. The export preview and [CSV guide](../operations/csv.md) also describe which rows match a grouped, paginated filter. A database test covers epics hidden by grouping.
- A further Chromium check reproduced the private project name and transfer controls returning after Details denied access and a directory refresh failed. `94464b9` retires both directories on a project-wide denial, including a late response from an earlier refresh. A missing individual issue keeps its parent project available. Chromium passed 45 related scenarios, and 213 frontend unit tests passed with zero Svelte errors or warnings.

### Changes across tabs

- Independent QA on `94464b9` passed 45 WebKit scenarios and a separate mandatory enrollment scenario. The nine layout and automated accessibility checks included a 360-pixel dark view. A closer look at People exposed a stretched placeholder on pending invitations. A Chromium assertion reproduced a 32 × 80 pixel avatar. With `ec815c6`, all four focused checks passed, including the expected 28 × 28 pixels.
- Both reviewers identified a late project edit denial on the administration list and an unpublished CSV preview surviving a failed identity check in another account. The product reviewer also identified a missing invitation link after retry and two paths where a sign-in denial triggered another request instead of ending the session. All five Chromium scenarios reproduced the failures before the fixes.
- `79c5b81` retires a project in both directories when a delayed edit is denied. The test changes the actual grant on the disposable server, waits for a denied response after Back, checks the row is gone during an outage, then restores the grant and refreshes. The account and invitation screens expire the denied session immediately. The invitation retry uses its original operation key and the session of the attempt that actually completes. All 18 account and administration scenarios passed.
- `1558998` hides the workspace and its dialogs while Still verifies the account on return to a tab. An offline response pauses work until Retry. The [transfer tests](../../web/tests/transfer.spec.ts) exercise two accounts that can read the same project. A viewer cannot see the administrator’s unpublished sample. The original account can resume a lost receipt with its original key after both project and identity checks fail.
- A focused check found that the project search lost the cursor on return. Restoring focus fixed that test but also reopened parent suggestions, moving the removal button while it was being clicked. Chromium passed 143 of 144 cases at that stage. With `2ca5938`, clicking, typing, Arrow Down and Enter open suggestions. Programmatic focus keeps a closed picker closed. The cursor and parent-removal scenarios both passed three consecutive runs. Chromium also passed the separate mandatory sign-in scenario.

### Firefox, operations and delayed responses

- At `2ca5938` independent WebKit QA passed 62 focused tests plus mandatory enrollment. All nine screenshot and automated accessibility checks passed. The Operations screenshot showed one 5xx in the API read group. The original request was no longer available. Repeating the first 19 cases on a fresh stack with temporary counters recorded three such responses, all from reads cancelled before headers. No payloads or credentials were logged.
- `c9b7035` counts those cancellations separately in **Operations**. The [metrics tests](../../server/internal/metrics/metrics_test.go) distinguish early cancellation from late disconnects, timeouts, ordinary errors and panics. Five metrics and HTTP checks passed with race detection.
- The first full Firefox run passed 227/229. A local clipboard test confirmed that Firefox supplied a different data object for constructed events. The editor received no file and the copy test read an empty container. `c6e139c` reads and writes the event’s own clipboard. Both rechecks passed in Firefox. The two clipboard cases and the updated Operations view passed in Chromium.
- Both reviewers requested more work after `2ca5938`. Seven [browser tests](../../web/tests/session-continuity.spec.ts) reproduced failures with the tab title, invitation result, project lookup and creation, invitation and import receipts, and overlapping project access refreshes. The first rerun expected project creation in workspace settings to open Board. The intended workflow returns to the project directory. Correcting that assertion and running account-heavy cases in separate disposable workspaces avoided exhausting the local test server’s sign-in limit. The configured limits are unchanged.
- `e0d6cf9` uses a tab-local marker to distinguish an earlier operation’s 401 from one issued in the verified session. The same account keeps its retry keys after a password change. A newer denial cancels any pending directory refresh. The browser tab drops project details while verification is pending and on exit. The public invitation result survives an outage without a stale identity or sign-out action.
- All seven regressions passed in isolation. Adding a check of focus on the CSV status mapping revealed that the select’s DOM node had been rebuilt, losing the cursor. Scoping control identifiers to the import form restored focus to the same mapping. All 46 targeted Chromium cases and 214 unit tests then passed with zero Svelte warnings.

### Account changes, shared views and isolated browser runs

- Firefox grouped account and session tests closely enough to reach the application’s sign-in limit. The second full run stopped with 17 passes and four failures. In `8b3806f`, the [stack runner](../../ci/verify-stack.sh) gives session continuity its own fresh Compose project and runs both groups sequentially. A sorted comparison of the Playwright test lists matched all 236 cases in the original suite exactly. No application limits were changed.
- Both reviews of `e0d6cf9` found the same problem with unacknowledged recovery codes. A delayed response could dismiss the list or prevent a subsequent invitation from displaying its link. They also found that a pending CSV retry could be lost if the old response arrived during verification, that doubled spaces in a project name could prevent tab-title cleanup, and that an earlier Activity log response could display a project after access had been withdrawn. Chromium reproduced all five cases.
- `4ce1af3` verifies the new session before showing recovery codes, waits for the latest identity read before classifying a delayed 401 and compares the browser’s normalized title during cleanup. A project denial now clears and refreshes multi-project data, including Activity log, Inbox and global search. The [client tests](../../web/src/lib/api/client.test.ts) cover overlapping checks, outages and expiry. The [cache tests](../../web/src/lib/state/session-cache.test.ts) cover current grants, unrelated data and older responses.
- The first rerun found both the hidden and the visible status text. Selecting the visible status by role corrected the assertion. The next Chromium run passed all 38 cases, including all 11 session scenarios. All 221 frontend unit tests passed with zero Svelte diagnostics.

### Session checks and Inbox retries

- Chromium reproduced two races on `4ce1af3`. A late denial discarded a CSV receipt before the tab regained focus. A settings response could dismiss the account page before recovery codes arrived. `6c5cde6` waits for pending changes and checks identity once for concurrent denials. All 28 focused Chromium tests, 224 unit tests and 242 Firefox cases passed.
- `b3dbf58` refreshes the active Inbox, Activity log and global search after access changes. The [cache tests](../../web/src/lib/state/session-cache.test.ts) cover direct denials and changes reported in a directory. `7b874aa` clears the old project name from the navigation announcement and checks that the next page is announced.
- The next reviews found earlier responses, overlapping account changes and a stalled submission. `aac4b52` uses Web Locks to wait for response headers across tabs on the same origin. Only the lock name is shared. Without Web Locks, coordination covers the current tab. The [session tests](../../web/tests/session-continuity.spec.ts) verify one imported issue after retry, focus on new recovery codes, cleared fields after a competing change and completion after the 15-second verification deadline. All 33 focused Chromium and 229 unit tests passed.
- Both reviewers identified two further cases. A check started before a password change in another tab could receive a denial. `737873d` rechecks a previously signed-in identity once within the same deadline. `9b06a4c` requires a new session marker. The Inbox could also fail before its notification list mounted. `1088293` uses the route to decide when to refresh the project list. The [Inbox tests](../../web/tests/inbox.spec.ts) cover first visit, loading and an already visible list.
- Two of six checks still failed on `9b06a4c`. A retained **Link page** draft could repeatedly reload the project list, and **Retry import** lost keyboard focus during verification. `1b19012` permits one automatic directory refresh until the original query succeeds. The test counts two failed page requests and one refresh, then retries manually and verifies that page search returns. `cf07c62` gives [import controls](../../web/src/lib/features/transfer/ImportCsv.svelte) stable form-specific IDs. All six Chromium checks and 238 unit tests passed.

### Scrollable regions and CSV diagnostics

- Both independent reviews passed `cf07c62`. All 252 cases passed in Chromium and Firefox. Both runs exercised the same test names. Two minor review observations and one visual check prompted a further update.
- Full-page screenshots showed a long blank area on pages with many projects. In a 720 px viewport with 60 additional private projects, revealing the last accessibility label moved the document by 1,446 px without scrolling the project list. Seven [scrolling regressions](../../web/tests/scroll-regions.spec.ts) failed on `cf07c62`. `bad4f95` positions the labels inside their own scrollable regions. The project list, All issues, Inbox, Roles, issue details, narrow Docs outline and short Burndown view all revealed the intended content while the browser window stayed in place. These are programmatic scroll checks.
- The server returns arrays for empty directories. `68a45a2` also checks for missing project lists and invalid identifiers before the client cache accepts a directory update. The [client tests](../../web/src/lib/api/client.test.ts) distinguish valid empty results from malformed ones.
- The [CSV diagnostics test](../../web/tests/transfer.spec.ts) reproduced lost keyboard focus on `bad4f95`. After `41165d5`, a successful same-account check returns focus to the error list. Pressing **End** scrolls it and the invalid import remains disabled. The 19 focused Chromium scenarios and 239 frontend unit tests passed with zero Svelte diagnostics.

### Release 1 verification

**Code reviews** · Both independent Pi Astra 6.3 reviewers passed `41165d5` at xhigh. The approvals cover the latest UI changes after the earlier server and product reviews. The reviewers read source independently of the test runs.

**Server and restore** · The full [CI script](../../ci/check.sh) passed on a clean archive of `aac4b52`. Seventeen Go packages passed ordinary tests and another run with the race detector and disposable PostgreSQL. The run included the 114-operation permission matrix, Go module verification, Staticcheck, environment upgrades, cache and private file outages, a matched PostgreSQL and object restore and 248 Chromium cases. The only subsequent changes through `41165d5` were in the frontend and browser tests. The server, OpenAPI, CI and deployment files and dependency lockfile match the passing archive.

**P1-4** · Evidence includes the [scoped issue and replay tests](../../server/internal/issues/access_test.go), [completion transitions](../../server/internal/issues/issue_test.go), [cross-project database constraints](../../server/db/migrations_scope_test.go), [cache isolation and fallback checks](../../server/internal/issues/cache_test.go) and [private file tests](../../server/internal/files/files_test.go). The Docker runs additionally check real storage policy and dependency interruptions.

**Clean rebuild** · A clean archive of `41165d5` passed generated code comparison, formatting, vet, Go build and tests, Svelte and TypeScript checks, production build and 239 frontend tests. The build still prints deprecations in SvelteKit’s generated root and a Vite warning for one 522 kB client chunk (155 kB gzipped).

**Browser runs** · The clean Chromium run and the Firefox run in the pinned container passed all 260 cases each. The first WebKit run passed 258 of 259 regular and session cases. Playwright exceeded its 30-second browser context cleanup deadline after the document clipboard test. The final view showed the correct updated title in version history. Four isolated repetitions passed and a fresh full WebKit run passed all 259 cases without changing the timeouts. Mandatory enrollment uses its own disposable workspace.

Independent QA passed 20 focused WebKit cases and mandatory enrollment on `41165d5`. It checked CSV retries and keyboard focus, privacy during account changes, Inbox recovery, all seven scroll regions and the updated document title. QA also inspected six synthetic screenshots of Operations, People and CSV across desktop light and narrow dark layouts. Combining the separate enrollment case with the successful full suite gives 260 distinct passes per browser. All three lists of names matched across 35 files.

**Scale tests** · On `41165d5`, `make test-scale` passed the four Go workloads and the [Chromium navigation test](../../web/tests/scale.spec.ts). The 10,000-issue upgrade took 831 ms. Reconstructing 600 history entries preserved the text, documents and priorities. Three priority changes on 200 large issues took 216–238 ms each. The browser painted 200 cards in 1,120 ms, found the final card in 173 ms and opened All issues in 297 ms. These browser timings are single observations.

Three operations missed their proposed latency targets in the initial run. The one-minute load average reached 20.77 on the shared host with eight logical CPUs. Uncached burndown stayed under 300 ms at p95 for both points (151 ms) and issues (108 ms). With the cache unavailable the two p95 values were 134 ms and 188 ms, with byte-identical responses.

The table shows p95 in milliseconds, with misses in **bold**. Each measurement used 30 samples after two warmups, one reader and a local Go handler with Docker PostgreSQL. Run 1 was part of `make test-scale`. Run 2 repeated `TestLargeIssueView` on a fresh database at a starting load average of 5.55. Runs 3–5 used the same test with `-count=3` on another disposable stack. All runs used `GOMAXPROCS=1`, `GOFLAGS=-p=1` and `nice -n 15`. Application code and thresholds were unchanged.

| API operation | Target | Run 1 | Run 2 | Run 3 | Run 4 | Run 5 |
|---|---:|---:|---:|---:|---:|---:|
| Issue tree, page 2 | < 200 | 162.3 | 178.3 | 103.2 | 38.4 | 27.7 |
| Large epic | < 200 | 137.0 | 92.1 | 130.3 | 62.4 | 30.4 |
| Filter and group | < 200 | **316.2** | 164.5 | 159.6 | **522.4** | 99.5 |
| Issue detail | < 200 | 16.9 | 3.7 | 7.9 | 5.4 | 3.3 |
| Workspace search | < 200 | 93.3 | 17.5 | 76.5 | 22.9 | 17.4 |
| Full Board (about 6.35 MB) | < 200 | **426.0** | **231.7** | 186.2 | **380.3** | 70.5 |
| Create an issue | < 300 | 53.1 | 120.1 | 13.6 | 14.4 | 5.6 |
| Edit 200 issues | < 300 | **780.7** | 122.4 | 146.6 | 61.3 | 45.6 |

The performance targets **were not consistently met**. The full Board exceeded 200 ms in three runs and filtering in two. Bulk edits exceeded 300 ms in the initial run. The results do not isolate the cause of this variation. Measure concurrent usage with representative descriptions and labels on dedicated deployment hardware before promising a latency target.

**Verification limits** · These checks ran on synthetic local data, one heavy job at a time. The browser suites used one worker with no automatic retries. They cover keyboard and touch alternatives, light and dark layouts and selected axe scans. They do not include a manual screen-reader assessment or physical devices. The local recovery drill does not provide continuous backups or a production recovery objective. See [recovery and upgrade limits](../operations/restore.md) before deploying with real data.

Two review notes concern test and validation boundaries. The CSV diagnostics test verifies a disabled import and an unchanged board. It does not count network requests. The directory check validates the list and its project IDs. Other fields rely on the typed server contract.

**Local result** · M7 passed both code reviews and independent QA on 23 December 2026. `make up` rebuilt the local app and ran migrations against the existing volumes. The app, PostgreSQL, Valkey and RustFS were healthy. Only the app published a port, on loopback. Login, liveness and readiness returned HTTP 200. All disposable test containers had been removed.
