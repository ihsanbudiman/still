# Interface comparison with the Still mockup

Use the [interactive mockup](../../mockups/list-view.html) as the 1:1 reference for layout, spacing, surfaces and focus. The app follows the [Still Design System](../design-system.md); its tokens, primitives and components in `web/src/lib/design-system/` match the mockup. Cards rest on the raised surface, elevate on hover and show the accent open ring. Keyboard focus uses the mockup's standard `2px solid` visible outline. Keep the compact New issue dialog, the borderless New issue and Docs titles, the framed issue-detail title and compact inline issue fields.

## What to check

| Screen | Expected behavior |
| --- | --- |
| New issue | Focus starts in a borderless title. The composer editor is frameless with a compact toolbar. Inputs and selects use the mockup focus ring, and Type, status, priority, assignee, sprint, due date and parent are compact controls. More fields exposes the remaining properties. |
| Creating with the keyboard | Escape closes a picker before the dialog. Ctrl or Cmd with Enter submits from a property trigger. Create another preserves the chosen fields and returns the caret to the title. Invalid points and dates show a reason before submission. |
| Issue detail | The sheet has a compact header, a title, editable properties, a discussion and an anchored comment area. More fields reveals secondary properties and placement. The issue-detail title uses the single-edge accent frame while editing and long titles wrap. Inline choices take only the space they need; selects stay compact with the standard keyboard outline and Points uses the 1px accent box-shadow on focus. |
| All issues | A wide screen leaves space for the 470 px detail panel. Previous, Next, J and K follow visible rows. Typing in an editor never changes rows. A filtered child retains readable context from its ancestors. |
| Board and My work | Board remains the first and default view. My work shows assigned open issues across sprints. Cards rest on `--raised` (`--s2`), elevate to `--card-hover` on hover and open with a `1.5px` accent ring; flagged cards blend amber into the card surface. Card actions, flags, estimates, parent and status summaries respond to the data. |
| Backlog and All issues | Rows show Status as an icon and text, then Priority, Assignee and plain points. Clicking Status, Priority or Assignee edits it in the row. Both use the same More actions menu; Backlog adds Move. These rows intentionally differ from the mockup, which uses status pills in Backlog. |
| Active sprints and Backlog | Complete sprint uses the same confirmation in both views. A named board counts work outside its own scope. A mismatched project revision offers a refresh. Scheduled sprints cannot close early. |
| Timeline and Burndown | Verify compact date rows, the sprint band, applied filter chips, chart units, daily values and linked changes. The detail panel returns focus to the originating item. |
| Navigation and Search | The sidebar has projects and a document tree. Search includes issues, project documents and commands. Settings can open Search and New issue without losing edits or a CSV mapping. |
| Docs and Inbox | One document header leads to revisions, editing and page actions. Page details collapse on small screens. Inbox keeps the unread count, read controls and links to the original discussion. |
| Settings and Admin | Project details, Board columns, access, transfers, workspace settings, people, roles, projects, fields, sign-in, activity and operations use the shared navigation. On phones the selected link scrolls into view. |
| Focus and small screens | Keyboard focus uses the mockup's `2px solid` accent outline with `1px` offset; inputs, selects and editors use the accent focus rings, while inline titles use the caret or the issue-detail frame. Menus highlight the focused option with `--hover-strong` without an outline. Scrollable regions draw a `2px` outline inset by `2px`. High-contrast mode keeps system outlines. Picker dismissal, column changes and delayed saves preserve the user's current task. Long forms and tables scroll within their own regions. |

## Interactions to verify after a change

- Open New issue on Board with **C**. The title has a caret without a box. Tab to Text style and confirm the standard `2px solid` focus outline. Place the caret in Description and confirm the frameless composer editor. Insert a slash or mention, then move back to the title. The suggestion menu should close without dismissing the issue.
- Hover the first card under a column header. It should rest on `--raised` and elevate to the `--card-hover` shadow. Open it and confirm the `1.5px` accent open ring. Change Assignee and move the pointer away; only the name and avatar should remain. Tab to Priority and back. The keyboard outline should follow the control, and Status should outline its wrapper. Check Sprint, Reporter and Release stay compact too; Points shows the 1px accent box-shadow.
- Close the issue by clicking Close, then reopen it with Enter and press Escape. Both paths return focus to the same card. The pointer path leaves no outline; the keyboard path shows the `2px solid` `:focus-visible` outline. In a grouped board, column headers should indicate a drag destination. A collapsed sprint in Backlog should do the same.
- In All issues, open an issue, post a comment, switch to History and start editing the title while the response is pending. The title stays in view and History remains selected. On a reply, keep focus within the thread unless the author has moved on.
- From project Details, edit the project name and open New issue. Create a release or label, cancel the issue, and save the original edit. If settings cannot refresh, the form keeps the draft and waits for a successful refresh before enabling Save. If the actual settings changed elsewhere, check the conflict before reloading.
- In Docs, check that the page title, template hint and version details are available to assistive technology. In dark mode, verify the selected version and issue key in Search are legible against the highlighted background.

## Scope

The mockup runs on fictional data. Counts, badges, dates, permissions, and enabled actions reflect the current project. The app retains confirmations, validation, recovery actions, and accessible keyboard alternatives. The issue editor only offers formats supported by its stored document type. Docs has additional tools for images, tables and checklists.

Fields lists the built-in issue fields and their offline CSV headings. Custom-field administration, workspace switching and live third-party integrations remain outside [Release 1](../../IMPLEMENTATION_PLAN.md).

## Measurements

Chromium opened New issue in the local reference and the app with the same fonts, synthetic data in the app and reduced motion. Coordinates and dimensions are rounded CSS pixels. Both implementations initially focused Issue title.

| Viewport | Top left in both | Mockup | Application |
| --- | --- | --- | --- |
| 1440 × 900 | 400, 126 | 640 × 350 | 640 × 350 |
| 1024 × 768 | 192, 124 | 640 × 350 | 640 × 350 |
| 390 × 844 | 16, 126 | 358 × 409 | 358 × 382 |

At 390 px the supported issue tools fit in one row. The mockup wraps three more controls onto a second row. At 320 × 480 the app leaves 16 px on either side, scrolls advanced fields inside the dialog and keeps the bottom actions reachable.

A separate keyboard pass used 41 page and dialog states at 1440, 1024, 390 and 320 px. It checked 4,105 Tab stops, including repeated controls across views. All had a visible hit area when focused. The pass also checked document width and sampled the text bounds of header, toolbar, dialog and form controls. Tables and boards have their own horizontal scrolling. This sample does not cover every combination of project data, permissions and browser settings.

## Review and accessibility

Two independent source reviews passed after fixes to property inputs, editor focus, nested replies, keyboard shortcuts, project revisions, scoped sprint completion, navigation and the compact People table. The first independent QA pass ran 55 WebKit cases and compared 40 application captures with 24 mockup captures. It reported that part of a role picker was offscreen at 320 px. On small screens the activity now appears below the person and the role and account actions stay on the same row.

The follow-up QA pass on `1b6cafb` checked six new People and Inbox captures and passed five targeted WebKit cases. Tab and Shift+Tab moved between the role picker and Manage with both controls fully in view. All three Inbox recovery cases kept the counted link the same width as My work.

The first Chromium axe scan found visible text missing from accessible names or insufficient contrast in nine of 128 page and width combinations. The fixes covered Docs links, templates, version history, the assignee overflow count and the selected issue key in Search. Two focused passes covered 34 and nine combinations with no reported violations, including every earlier finding. These automated checks cover WCAG 2.0 and 2.1 A and AA rules available in axe. They cannot establish full conformance.

Chromium's forced-colors mode showed a two-pixel focus outline for the title, Text style and Description at both 1440 and 390 px. In regular light and dark modes the title and editor use the caret. Inbox and My work each measured 222 px in the desktop sidebar and 252 px in the mobile drawer. The current Inbox row retained its highlight on hover.

## Focus, surfaces and hover

The [Still Design System](../design-system.md) is the single source of truth for visual tokens, primitives and components. Its values match `mockups/list-view.html` 1:1 unless a deliberate accessibility adjustment is called out (the stronger muted foreground for AA contrast). The earlier flat-card and inset-mark experiments were replaced by these mockup values.

| Input | What changes on focus |
| --- | --- |
| Mouse or touch | Pointer focus does not trigger `:focus-visible`, so buttons and cards keep their resting surfaces and return focus without an outline. Form fields still show the design-system focus ring (`.inp:focus`, the Points `1px` accent box-shadow). |
| Keyboard | `:focus-visible` draws the mockup's `2px solid` accent outline with `1px` offset on controls, menu triggers, chips and select triggers. Status outlines its wrapper while its select is focused. Popover options highlight with `--hover-strong` and no outline. Scrollable regions use the same outline with a `-2px` offset. |
| Text entry | Borderless inline titles (New issue and Docs H1) remove the outline and shadow and show the caret. The issue-detail title uses the `1px` accent frame (`.inline-title-framed`). Inputs and rich editors use the accent focus rings. |
| System high contrast | `forced-colors: active` keeps a `2px solid` system `Highlight` outline. Search marks the selected option while the input keeps focus. |

Board cards rest on `--raised` (`--s2`), hover on `--card-hover`, and show the `1.5px` accent ring while open (`aria-current="true"`). Flagged cards blend 13% amber into `--card`. Active sidebar entries and project tabs use `--raised`, matching the mockup's `--s2`. The settings project name input uses the mockup `.inp:focus` ring, including the `1px` accent edge and `4px` halo.

With a 1440 px window, the synthetic Assignee value measured 101 px in a 318 px property cell. At 390 px it still measured 101 px in a 238 px cell. Status, Assignee, Priority, Sprint, Reporter and Release stay compact and show the standard keyboard outline; Points shows the `1px` accent box-shadow on focus.

The [focus tests](../../web/tests/focus-states.spec.ts) cover card resting, hover and open shadows, pointer versus keyboard focus return, compact inline fields, menu highlights, touch taps, selected Display chips, scrollable-region outlines and high-contrast Search. The [mockup comparisons](../../web/tests/mockup-parity.spec.ts) check geometry plus the shared `2px` focus outline, borderless titles and frameless composer editor against `mockups/list-view.html`. The [shell checks](../../web/tests/shell.spec.ts) cover the active sidebar and tab surfaces, keyboard focus and light/dark layout.

An extra-long synthetic display name truncated within the Assignee cell at both widths. A grouped column header and a folded sprint header each changed fill during drag-over and returned to their resting color when the drag ended.

## Verification on 23 December 2026

The application changes end at `2a923da`. The implementation uses [shared project reads](../../web/src/lib/state/board-updates.ts), a [compact issue editor](../../web/src/lib/features/board/CreateIssue.svelte) and [in-place issue creation from Settings](../../web/src/lib/components/SettingsComposer.svelte). The server, schema, Compose configuration and dependencies are unchanged from the previous release.

Formatting, Svelte and TypeScript checks passed. All 249 unit tests passed. The production build succeeded. SvelteKit still emits a deprecation warning about `{@const}` in its generated root component.

On `1b6cafb`, the Chromium suite passed all 18 session cases and 268 regular cases. The separate mandatory sign-in policy and [10,000-issue navigation](../../web/tests/scale.spec.ts) cases also passed. On a single local run the first 200 cards painted in 1,214 ms, filtering to the last issue took 182 ms, and All issues opened in 344 ms. These measurements are observations on one machine.

An earlier Firefox check of sprint discovery timed out while the project was opening. It passed three times in isolation. The later Burndown reload test also timed out on the opening screen, though the failure screenshot showed the requested tab had loaded. On `2a923da`, 17 Firefox tests passed in a fresh workspace with unchanged assertion timeouts. This included both navigation cases, the focus and touch paths, and Page Down in a short window. The high-contrast check runs in Chromium.

The local Compose update replaced only the app container. The PostgreSQL, Valkey and RustFS container IDs stayed the same. The public health, readiness and sign-in endpoints returned HTTP 200, and the new script and stylesheet names on the sign-in page matched the production image.

## Reproduce the comparison

Run the browser checks from the repository root after installing the documented dependencies. The verification script provisions a disposable Compose project with synthetic data and removes it after the tests.

```sh
sh ci/verify-stack.sh --focused tests/mockup-parity.spec.ts tests/focus-states.spec.ts tests/shell.spec.ts
```

The [comparison tests](../../web/tests/mockup-parity.spec.ts) open the local mockup with external requests blocked. They compare dialog and title geometry, compare the computed `2px` focus outline, borderless title and frameless composer editor with the mockup, and exercise selection, validation, dismissal and return focus. The [focus checks](../../web/tests/focus-states.spec.ts) cover card resting, hover and open surfaces, pointer versus keyboard focus return, compact inline fields, menu highlights, touch controls, selected Display chips, scrollable-region outlines and high-contrast Search. The [shell checks](../../web/tests/shell.spec.ts) compare the tabs, active raised surfaces and board columns in light and dark modes. [Delayed saves](../../web/tests/issue-save-races.spec.ts) and [project settings](../../web/tests/admin.spec.ts) exercise the recovery paths.
