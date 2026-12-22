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

See the [delivery contract](m1.md) for shared interfaces and test boundaries. The first real sign-in, project and issue workflows are in progress.
