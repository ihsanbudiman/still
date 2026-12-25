# Still Design System

The Still Design System is the single source of truth for visual tokens,
primitives, and reusable Svelte components. Its reference implementation is the
interactive mockup at [`mockups/list-view.html`](../mockups/list-view.html).

- Tokens live in `web/src/lib/design-system/tokens.css`.
- CSS primitives live in `web/src/lib/design-system/primitives.css`.
- Svelte components live in `web/src/lib/design-system/`.
- Both stylesheets are imported by `web/src/app.css` after Tailwind CSS.

Values are matched 1:1 to the mockup unless a deliberate accessibility
adjustment is called out below.

## Tokens

All color tokens use `light-dark(light, dark)` so a single declaration supports
both themes. `:root` sets `color-scheme: light dark`; explicit theme overrides
use `:root[data-theme='light']` and `:root[data-theme='dark']`.

### Surfaces

| Token          | Mockup variable | Light                   | Dark                    |
| -------------- | --------------- | ----------------------- | ----------------------- |
| `--app`        | `--app`         | `oklch(0.958 0.004 80)` | `oklch(0.2 0.004 80)`   |
| `--background` | `--bg`          | `oklch(0.99 0.0025 80)` | `oklch(0.232 0.004 80)` |
| `--card`       | `--card`        | `oklch(0.997 0.001 80)` | `oklch(0.262 0.004 80)` |
| `--popover`    | `--pop`         | `oklch(0.997 0.001 80)` | `oklch(0.275 0.005 80)` |

### Ink

| Token                    | Mockup variable | Light                  | Dark                   |
| ------------------------ | --------------- | ---------------------- | ---------------------- |
| `--foreground`           | `--fg`          | `oklch(0.31 0.008 70)` | `oklch(0.88 0.006 80)` |
| `--secondary-foreground` | `--fg2`         | `oklch(0.42 0.008 70)` | `oklch(0.77 0.007 80)` |
| `--muted-foreground`     | `--mut-fg`      | `oklch(0.5 0.009 70)`  | `oklch(0.69 0.008 80)` |

`--muted-foreground` is slightly stronger than the mockup's `0.53` / `0.66` to
preserve WCAG AA contrast on muted and card surfaces.

### Fills and borders

| Token             | Mockup variable | Light                      | Dark                      |
| ----------------- | --------------- | -------------------------- | ------------------------- |
| `--muted`         | `--mut`         | `oklch(0.957 0.004 80)`    | `oklch(0.292 0.005 80)`   |
| `--hover`         | `--hov`         | `oklch(0.35 0.02 70 / 5%)` | `oklch(1 0.01 80 / 5%)`   |
| `--hover-strong`  | `--hov2`        | `oklch(0.35 0.02 70 / 8%)` | `oklch(1 0.01 80 / 9%)`   |
| `--border`        | `--bd`          | `oklch(0.915 0.005 80)`    | `oklch(1 0.01 80 / 9%)`   |
| `--border-subtle` | `--bd2`         | `oklch(0.94 0.004 80)`     | `oklch(1 0.01 80 / 5.5%)` |
| `--input`         | `--in`          | `oklch(0.87 0.007 80)`     | `oklch(1 0.01 80 / 15%)`  |

### Brand and accent

| Token                  | Mockup variable | Light                    | Dark                    |
| ---------------------- | --------------- | ------------------------ | ----------------------- |
| `--primary`            | `--pri`         | `oklch(0.36 0.01 70)`    | `oklch(0.85 0.008 80)`  |
| `--primary-foreground` | `--pri-fg`      | `oklch(0.985 0.003 80)`  | `oklch(0.24 0.005 80)`  |
| `--accent-foreground`  | `--acc`         | `oklch(0.5 0.065 245)`   | `oklch(0.74 0.055 240)` |
| `--accent`             | `--acc-bg`      | `oklch(0.952 0.012 240)` | `oklch(0.305 0.02 240)` |

### Semantic colors

| Token           | Mockup variable  | Light                       | Dark                    |
| --------------- | ---------------- | --------------------------- | ----------------------- |
| `--destructive` | `--red`          | `oklch(0.53 0.11 28)`       | `oklch(0.71 0.09 28)`   |
| `--orange`      | `--orange`       | `oklch(0.6 0.08 55)`        | `oklch(0.74 0.07 60)`   |
| `--amber`       | `--amber`        | `oklch(0.65 0.08 78)`       | `oklch(0.76 0.07 82)`   |
| `--blue`        | `--blue`         | `oklch(0.54 0.065 245)`     | `oklch(0.71 0.055 242)` |
| `--green`       | `--green`        | `oklch(0.54 0.06 160)`      | `oklch(0.71 0.055 160)` |
| `--violet`      | `--violet`       | `oklch(0.53 0.065 300)`     | `oklch(0.72 0.055 300)` |
| `--teal`        | `--teal`         | `oklch(0.54 0.045 200)`     | `oklch(0.71 0.04 200)`  |
| `--gray`        | `--gray`         | `oklch(0.63 0.008 80)`      | `oklch(0.6 0.008 80)`   |
| `--scrim`       | `.ov` background | `oklch(0.2 0.02 265 / 32%)` | `#000000a6`             |

### Elevation and focus

| Token                 | Mockup variable    | Value                                                                                                                                                |
| --------------------- | ------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `--soft`              | `--s1`             | `0 1px 2px light-dark(oklch(0.2 0.02 265 / 6%), #0004)`                                                                                              |
| `--raised`            | `--s2`             | `0 0 0 1px var(--border), 0 1px 2px light-dark(oklch(0.2 0.02 265 / 5%), #0003)`                                                                     |
| `--popup`             | `--s3`             | `0 0 0 1px var(--border), 0 4px 8px -2px light-dark(oklch(0.2 0.02 265 / 8%), #0005), 0 16px 36px -8px light-dark(oklch(0.2 0.02 265 / 18%), #0009)` |
| `--card-hover`        | `.kd:hover`        | `0 0 0 1px var(--input), 0 3px 8px -2px light-dark(oklch(0.2 0.02 265 / 12%), #0006)`                                                                |
| `--focus-ring-input`  | `.inp:focus`       | `0 0 0 1px var(--accent-foreground), 0 0 0 4px color-mix(in oklab, var(--accent-foreground) 18%, transparent)`                                       |
| `--focus-ring-editor` | `.ed:focus-within` | `0 0 0 1px var(--accent-foreground), 0 0 0 4px color-mix(in oklab, var(--accent-foreground) 15%, transparent)`                                       |
| `--focus-ring-card`   | `.rc.on`           | `0 0 0 1.5px var(--accent-foreground), 0 0 0 4px color-mix(in oklab, var(--accent-foreground) 13%, transparent)`                                     |
| `--focus-outline`     | `:focus-visible`   | `color-mix(in oklab, var(--accent-foreground) 70%, transparent)`                                                                                     |

### Tailwind theme exports

`tokens.css` exports the semantic palette through `@theme inline`:

- Colors: `app`, `sidebar`, `background`, `foreground`, `card`,
  `card-foreground`, `popover`, `popover-foreground`, `muted`,
  `muted-foreground`, `secondary`, `secondary-foreground`, `primary`,
  `primary-foreground`, `accent`, `accent-foreground`, `destructive`,
  `orange`, `amber`, `blue`, `green`, `violet`, `teal`, `gray`, `border`,
  `border-subtle`, `input`, `ring`, `hover`, `hover-strong`, `scrim`.
- Shadows: `--shadow-raised`, `--shadow-button`, `--shadow-control`,
  `--shadow-popup`, `--shadow-card-hover`.
- Fonts: `--font-sans` (Geist Variable), `--font-mono` (Geist Mono Variable).

This makes utilities such as `bg-card`, `border-border-subtle`, `text-teal`,
`shadow-popup`, and `shadow-card-hover` available alongside the CSS primitives.

### Radii

| Context                                                         | Radius          | Mockup                                       |
| --------------------------------------------------------------- | --------------- | -------------------------------------------- |
| Buttons, inputs, selects, inline cells                          | `7px`           | `.b`, `.inp`, `.slc`, `.cell`                |
| Small buttons, badges, chips, popovers options, segmented items | `6px`           | `.b.sm`, `.bdg`, `.ch`, `.op`, `.seg button` |
| Checkboxes                                                      | `4.5px`         | `.ck`                                        |
| Cards, boxes, list containers, dropzones, icon tiles            | `9px`           | `.kd`, `.bx`, `.drp`, `.lgo`                 |
| Callouts, radio cards, popovers                                 | `10px`          | `.nte`, `.rc`, `.pop`                        |
| Empty icon tile                                                 | `12px`          | `.em`                                        |
| Dialog and app panels                                           | `14px` / `12px` | `.dlg`, `.main`, `.det`                      |

### Typography

| Role                             | Spec                                                   | Mockup               |
| -------------------------------- | ------------------------------------------------------ | -------------------- |
| Base UI                          | Geist, `13px / 1.45`, tracking `-0.003em`, antialiased | `body`               |
| Button / label medium            | weight `500`                                           | `.b`, `.bdg`, `.mt`  |
| Dialog title                     | `16px`, weight `600`, tracking `-0.01em`               | `.dlg h2`            |
| Detail title                     | `18px / 1.35`, weight `600`, tracking `-0.015em`       | `.det h2`            |
| Docs title                       | `34px / 1.15`, weight `600`, tracking `-0.028em`       | `.doc h1`            |
| Dialog description               | `13px`, `--muted-foreground`                           | `.dlg > header p`    |
| Small labels / badges / metadata | `11.5px`, weight `500`, tabular numerals where numeric | `.bdg`, `.mt`, `.rg` |
| Chips                            | `12.5px`                                               | `.ch`                |
| Keyboard hint                    | Geist Mono `10.5px / 1`, weight `500`                  | `kbd`                |

### Animations

| Keyframe          | Mockup keyframe | From state                                            |
| ----------------- | --------------- | ----------------------------------------------------- |
| `ds-pop`          | `pop`           | `opacity: 0; transform: scale(0.97) translateY(-3px)` |
| `ds-up`           | `up`            | `opacity: 0; transform: translateY(10px)`             |
| `ds-fade`         | `fd`            | `opacity: 0`                                          |
| `ds-slide-in`     | `in`            | `opacity: 0.4; transform: translateX(24px)`           |
| `ds-slide-drawer` | `sl`            | `opacity: 0.5; transform: translateX(-30px)`          |

Standard easing is `cubic-bezier(0.2, 0.9, 0.3, 1)`. Popovers use
`ds-pop 0.13s`, dialogs use `ds-pop 0.17s`, overlays use `ds-fade 0.14s`.
`prefers-reduced-motion: reduce` disables all animations and transitions.

## Focus and interaction specification

### Keyboard focus

The global focus treatment is the mockup's standard visible outline:

```css
:focus-visible {
  outline: 2px solid var(--focus-outline);
  outline-offset: 1px;
}
```

There is no blanket `:focus { outline: 0 }` rule. Pointer interaction must not
show the keyboard outline, but `:focus-visible` alone cannot promise that.
Browsers also match it when a script moves focus from a text field, such as
the search field in a popover that a mouse click has just closed.

`design-system/focus.ts` therefore records whether the keyboard or the pointer
was used last, as `data-modality` on the root element:

- Overlays return focus to their trigger only after a key closed them. After a
  pointer closed them, nothing stays focused and the next `Tab` continues from
  the trigger. A menu item keeps its trigger focused, so that a dialog it opens
  can return there.
- `:root[data-modality='pointer']` hides any outline that a script would still
  cause. Text fields always show focus.
- Typing in a field that was clicked does not count as keyboard navigation.
  `Tab`, `Enter`, `Escape`, arrows, `Home`, `End` and paging keys do.

A new overlay gets this from `Popover` or `DropdownMenu`. Code that closes one
itself calls `restoreFocus(trigger)` instead of `trigger.focus()`.

High-contrast users keep a system outline:

```css
@media (forced-colors: active) {
  :focus-visible {
    outline: 2px solid Highlight !important;
  }
}
```

### Form inputs and editors

Text inputs, textareas, `.control`, and `.ds-input` rest with
`box-shadow: 0 0 0 1px var(--input), var(--soft)`. On `:focus` they remove the
outline and use `--focus-ring-input`. Textareas add `height: auto`,
`padding-block: 9px`, and `resize: vertical`.

Rich editors and editor shells use `:focus-within` with
`--focus-ring-editor`. The value is identical in structure to the input ring
with a 15% accent halo.

### Inline titles

- Borderless inline titles (`.inline-title`: New issue title, Docs H1) remove
  both outline and box shadow on `:focus` / `:focus-visible` and rely on
  `caret-color: var(--foreground)`.
- The issue-detail title (`.inline-title-framed`) removes the outline but
  draws a single-edge frame on `:focus` / `:focus-visible`:
  `box-shadow: 0 0 0 1px var(--accent-foreground)`.

### Select triggers, chips, and options

- `.ds-select` matches mockup `.slc`: `30px` tall, `7px` radius, `8px`/`10px`
  padding, and a `3%` foreground-tinted hover fill. `.ds-select-full` expands
  it to `100%` wide and `34px` tall.
- `.ds-option` uses `--hover-strong` for `:hover`, `:focus`, and
  `[data-highlighted]`, with `outline: 0`.
- Popovers animate with `ds-pop 0.13s cubic-bezier(0.2, 0.9, 0.3, 1)`.

### Checkboxes and switches

- Checkboxes use the custom mockup `.ck` treatment (`15px`, `4.5px` radius,
  accent fill, check/indeterminate pseudo-elements). They apply to
  `.ds-checkbox` and `input[type='checkbox']:not(.switch)`.
- Switches keep the exact `30 × 18px` track, `9px` radius, and `14 × 14px`
  thumb. Focus works naturally through `:focus-visible`.
- In `forced-colors: active`, checkboxes and switches fall back to
  `appearance: auto` and hide custom pseudo-elements.

### Hover, active, and motion

- Buttons shift by `0.5px` on `:active` and use a `120ms` transition over
  background, box-shadow, and transform.
- Hover fills use `--hover` for rows and `--hover-strong` for controls,
  options, and expanded cells.
- Cards rest on `--raised`, hover on `--card-hover`, open with a `1.5px`
  accent edge, and flagged cards blend 13% amber into `--card`.
- Reduced-motion users receive no animations or transitions.

## CSS primitives

All primitives live in `web/src/lib/design-system/primitives.css` under
`@layer components`.

### Forms

| Class                           | Purpose                                                                           |
| ------------------------------- | --------------------------------------------------------------------------------- |
| `.field`                        | Label/control grid with `6px` gap and medium label color.                         |
| `.control`, `.ds-input`         | Shared `34px` input styling; textarea variants auto-height and resize vertically. |
| `.ds-select`, `.ds-select-full` | Mockup `.slc` select trigger; full-width variant is `34px` tall.                  |
| `.inline-title`                 | Borderless inline title (caret only on focus).                                    |
| `.inline-title-framed`          | Issue-detail title with a single-edge focus frame.                                |
| `.ds-checkbox`                  | Custom checkbox; also applied automatically to non-switch checkboxes.             |
| `.switch`                       | Exact `30 × 18px` toggle with sliding `14px` thumb.                               |

### Data display and controls

| Class               | Purpose                                                                                                                                              |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `.ds-badge`         | `20px` outlined badge with optional `.ds-badge-solid` (muted fill) or `.ds-badge-tinted` (`--tone` at 11% fill / 62% ink). Add `> i` for a tone dot. |
| `.ds-meta`          | `20px` bordered metadata pill with tabular numerals.                                                                                                 |
| `.ds-chip`          | `26px` choice chip; active via `.on`, `.active`, `[aria-pressed='true']`, or `[aria-checked='true']`.                                                |
| `.ds-filter-chip`   | Split filter pill (`.fc`): primary action plus a bordered secondary button.                                                                          |
| `.ds-reaction`      | `23px` reaction pill; active states mirror `.ds-chip`.                                                                                               |
| `.ds-segmented`     | Muted segmented control; active item gets the raised white/dark surface.                                                                             |
| `.ds-radio-card`    | Selectable card with `--focus-ring-card` on `.active`, `.on`, `[aria-checked='true']`, or `:has(:checked)`. Pair with `.ds-radio-indicator`.         |
| `.ds-icon-tile`     | `36 × 36px`, `9px` radius raised icon tile.                                                                                                          |
| `.ds-progress-ring` | `13px` tabular progress ring container.                                                                                                              |

### Layout and feedback

| Class                         | Purpose                                                                                                    |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `.ds-callout`                 | Tinted callout using `--tone` (default `--blue`) at 9%; `.ds-callout-compact` uses mockup compact padding. |
| `.ds-box`                     | `9px` raised container with clipped corners.                                                               |
| `.ds-list-row`                | `36px` minimum row with `--border-subtle` dividers; buttons/links hover with `--hover`.                    |
| `.ds-empty`, `.ds-empty-icon` | Centered empty state with a `44 × 44px` rounded-12 icon tile. `.ds-empty-card` adds a card surface.        |
| `.ds-popover`                 | Fixed popover surface with `--popup` shadow and `ds-pop` animation.                                        |
| `.ds-popover-heading`         | Small muted popover section heading.                                                                       |
| `.ds-popover-search`          | Sticky `36px` popover search field.                                                                        |
| `.ds-option`                  | `30px` popover option with strong hover/focus highlight.                                                   |
| `.ds-board-card`              | Raised board card with hover, open (`[aria-current='true']`), and flagged states.                          |
| `.ds-cell`                    | Inline `26px` cell button with hover/expanded `--hover-strong`.                                            |
| `.ds-text-button`             | `12px` text button inside or below text, such as "Show all". `.quiet` makes it muted.                      |
| `.ds-dropzone`                | `52px` dashed drop target; hover/drag switches to accent.                                                  |
| `.project-mark`               | `17px` project mark: `55%` project color in ink, `26%` in fill.                                            |

## Svelte components

Import components from the design-system barrel:

```svelte
<script lang="ts">
  import { Badge, Button, DatePicker, Dialog, Select } from '$lib/design-system';
</script>
```

The barrel also re-exports `Avatar`, `buttonVariants`, `ButtonProps`,
`ButtonSize`, `ButtonVariant`, and the `Dialog` namespace (`Dialog.Root`,
`Dialog.Content`, `Dialog.Title`, etc.).

Do not use a native `<select>` or `<input type="date">`. The operating system
draws them, so they cannot match the mockup. Use `Select` and `DatePicker`.

### `Select`

```svelte
<label class="field">
  Lead
  <Select label="Lead" required {options} bind:value={leadId} />
</label>

<Select variant="cell" label="Assignee" searchable searchPlaceholder="Find a person" {options}
  bind:value={() => assigneeId ?? '', (id) => save(id || null)}>
  {#snippet triggerContent(option)}<Avatar person={option?.data ?? null} />{option?.label}{/snippet}
  {#snippet optionContent(option)}<Avatar person={option.data ?? null} />{option.label}{/snippet}
</Select>
```

| Variant   | Trigger                                                                    |
| --------- | -------------------------------------------------------------------------- |
| `field`   | Default. Full width, `34px`, for forms.                                    |
| `compact` | `30px`, for toolbars and dense forms.                                      |
| `ghost`   | Ghost button with a chevron, such as the sprint on a board.                |
| `cell`    | `26px` `.ds-cell`. The icon and text are one button, so one focus outline. |
| `chip`    | `26px` outline button, such as the properties of a new issue.              |

- `options`: `{ value, label, disabled?, searchText?, data? }[]`. `data` is
  passed to the snippets.
- `label`: required accessible name for the trigger and the list.
- `value` is bindable and `onchange` receives a new value. When the parent
  decides whether to accept a choice, bind a getter and a setter.
- `placeholder` shows for an empty value without an option. `unavailableLabel`
  shows for a value that is missing from `options`.
- `searchable`: `true`, `false`, or `'auto'` (default, more than 10 options).
  The first 50 matches render, with "Show more" for the rest. The selected
  option always renders.
- `footer`: a snippet below the options.
- `name` and `required` take part in form submission and validation. An empty
  required select gets `aria-invalid`, a destructive edge, and focus.
- Keyboard: arrows, `Enter`, `Space`, or a letter open it. Letters search or
  jump to a match. `Escape` closes only the list.

### `DatePicker`

```svelte
<DatePicker label="Due date" variant="cell" bind:value={dueDate} />
<DatePicker label="End date" required min={startDate} bind:value={endDate} />
```

- `value`: `YYYY-MM-DD` or an empty string.
- `variant`: `field` (default), `compact`, `cell`, or `chip`. The first two
  show an icon and the year.
- `min`, `max`, `weekStartsOn` (Monday by default), `placeholder`, `disabled`,
  `name`, and `required` are supported.
- `clearable`: offers "Clear date" (default `true`). A required date never does.

### `Popover`

```svelte
<Popover label="Watchers" align="end" triggerClass={buttonVariants({ variant: 'ghost' })}>
  {#snippet trigger()}<Eye />{count}{/snippet}
  <p>…</p>
</Popover>
```

- `trigger` is the content of the button. `triggerClass` and `triggerProps`
  style and name it. Pass `anchor` instead to use a button that already exists.
- `align`, `side`, `sideOffset` (`5`), `collisionPadding` (`8`),
  `matchTriggerWidth`, and `contentClass` position the surface.
- Arrows, `Home` and `End` move through `[data-choice]` and `.ds-option`
  elements. `ArrowUp` from the first returns to `.ds-popover-search`. `choices`
  replaces that selector.
- `initialFocus` picks the element to focus on opening.

### `DropdownMenu`

```svelte
<DropdownMenu
  label="Issue actions"
  items={[
    { name: 'Duplicate', icon: Copy, run: duplicate },
    { name: 'Delete', icon: Trash2, destructive: true, divider: true, run: remove }
  ]}
>
  <Ellipsis />
</DropdownMenu>
```

- An item also takes `person`, `disabled`, `hint` (a shortcut), `selected`
  (makes it a checkbox), `current`, and `items` (a submenu).
- `body` renders custom Bits UI items above the list.
- `Menu`, `ActionMenu`, and `EditorMenu` are thin wrappers around it.

### `SegmentedControl`

```svelte
<SegmentedControl label="Filter notifications" {items} bind:value={filter} />
<SegmentedControl kind="tabs" label="Activity" idPrefix={id} controls={panelId} {items} bind:value={tab} />
```

- `items`: `{ id, label, icon?, href?, count? }[]`. An item with `href` is a
  link.
- `kind`: `'toggle'` (default) renders pressed buttons in a group. `'tabs'`
  renders a tab list with arrow keys, `Home` and `End`.
- `disabled`, `itemClass`, and a bindable `ref` are supported.

### `Checkbox` and `Switch`

```svelte
<Checkbox label="Needs attention" bind:checked={flagged} />
<Checkbox aria-label="Select all" checked={all} indeterminate={some} onchange={selectAll} />
<Switch label="Create another" bind:checked={another} />
```

- `checked` is bindable and `onchange` receives the new state.
- `label` is text or a snippet. Without it, pass `aria-label` or an `id` that
  an outside label names.
- `Checkbox` also has `indeterminate`.

### `Avatar`

```svelte
<Avatar person={assignee} size={26} />
```

- `person`: the person, or `null` for the unassigned mark.
- `size`: diameter in pixels (default `20`). It is hidden from assistive
  technology, so show or label the name beside it.

### `Badge`

```svelte
<Badge variant="tinted" tone="amber" dot>In progress</Badge>
<Badge variant="solid">Backlog</Badge>
<Badge tone="var(--blue)">Custom tone</Badge>
```

- `variant`: `'outline'` (default), `'solid'`, or `'tinted'`.
- `tone`: token name (`'blue'`, `'amber'`, `'red'`, …) or any CSS color.
  `'red'` maps to `--destructive`.
- `dot`: renders the `7px` tone dot.
- `class` and `children` are supported.

### `Chip`

```svelte
<Chip active={selected} onclick={() => (selected = !selected)}>Bug</Chip>
<Chip disabled>Locked</Chip>
```

- Renders a `<button type="button">` with `.ds-chip` and
  `aria-pressed={active}`.
- `active`, `disabled`, `onclick`, `class`, `children`, and button attributes
  are supported.

### `ProgressRing`

```svelte
<ProgressRing done={3} total={5} />
<ProgressRing done={3} total={5} label="3 of 5 sub-tasks done" showCount={false} />
```

- `done` / `total`: drives the `32.67` circumference dash array (clamped 0–1).
- `label`: accessible name and tooltip; defaults to `${done} of ${total} done`.
- `showCount`: toggles the visible `done/total` text (default `true`).

### `EmptyState`

```svelte
<EmptyState title="No issues yet" description="Create the first issue to get started.">
  {#snippet icon}<Inbox /></#snippet>
  {#snippet actions}<Button>New issue</Button>{/snippet}
</EmptyState>
```

- `title`: required heading text.
- `description`: optional supporting text.
- `icon`: snippet rendered inside the `44 × 44px` icon tile.
- `actions`: snippet rendered below with the mockup's `14px` top margin.
- `card`: adds the card surface treatment.
- `class`: optional class passthrough.

### `Callout`

```svelte
<Callout tone="amber">
  {#snippet icon}<Flag /></#snippet>
  Flagged. This needs attention.
</Callout>

<Callout tone="destructive" compact>Could not save changes.</Callout>
```

- `tone`: `'blue'` (default), `'amber'`, `'green'`, or `'destructive'`.
- `compact`: uses mockup compact padding (`8px 11px`).
- `icon`: optional snippet; direct SVGs inherit the tone color.
- `children` render in the flexible callout body.

### `Button`

`Button` and `buttonVariants` come from `web/src/lib/components/ui/button`.

Variants: `default`, `outline`, `ghost`, `active`, `destructive`,
`destructive-ghost`.

Sizes: `default` (`30px`), `sm` (`26px`), `icon` (`30px`), `icon-sm`
(`26px`).

```svelte
<Button>Create issue</Button>
<Button variant="outline" size="sm">Cancel</Button>
<Button variant="ghost" aria-expanded={open}>Filters</Button>
<Button variant="active">Board</Button>
<Button variant="destructive">Delete</Button>
<Button variant="destructive-ghost">Remove</Button>
```

The base includes the mockup's `active:translate-y-[0.5px]`, `disabled`
opacity `45%`, `120ms` transition, and `<kbd>` treatment inside buttons.

### `Dialog`

`Dialog` is the namespace export from `web/src/lib/components/ui/dialog`.

```svelte
<Dialog.Root bind:open>
  <Dialog.Content>
    <Dialog.Header>
      <Dialog.Title>New issue</Dialog.Title>
      <Dialog.Description>Describe the work and its properties.</Dialog.Description>
    </Dialog.Header>
    <!-- content -->
    <Dialog.Footer>
      <Dialog.Close>Cancel</Dialog.Close>
      <Button>Create</Button>
    </Dialog.Footer>
  </Dialog.Content>
</Dialog.Root>
```

- Overlay uses the scrim token and `ds-fade 0.14s`.
- Content uses the popup surface, `14px` radius, `--popup` shadow, and
  `ds-pop 0.17s cubic-bezier(0.2, 0.9, 0.3, 1)`.
- Title is `16px`, weight `600`, tracking `-0.01em`.
- Description is `13px` in `--muted-foreground`.

## Feature code

Feature views compose these components and keep only layout and data in their own
files. Thin wrappers such as `PlacementSelect`, `PropertyChoice`, `DateChoice`
and `PropertyPopover` add domain rules, not markup or styles.

## Assistant chat

The assistant panel takes the place of the issue panel, so it uses the same
frame, header, label column and type. Its components live in
`web/src/lib/features/assistant/`. They use only the tokens above.

Three rules decide most questions:

1. **Only an open decision gets a box.** Questions have a quiet fill. Answers,
   tool activity, errors and finished actions are plain text on the panel.
2. **Type and space carry the hierarchy.** `13px/20px` text, weight `600` for
   titles, `500` for names, `--muted-foreground` for labels and old values, and
   one `--border-subtle` line inside a card.
3. **Colour means a state.** `--destructive` for danger and failure, `--green`
   for saved and added, `--amber` for partly done. Never as decoration.

### Spacing

| Where                                      | Value                          |
| ------------------------------------------ | ------------------------------ |
| Left and right inset of everything         | `16px` (`--assistant-inset`)   |
| Between turns / inside one answer          | `16px` / `8px`                 |
| Card padding                               | `12px 14px`, radius `9px`      |
| Label column in a card                     | `min(112px, 34%)`, as an issue |
| Text after a `14px` status icon            | `22px` from the icon's edge    |
| Hover fill of a row, outside the text edge | `8px`, radius `7px`            |

A row's hover fill extends past the inset so that its text stays on it. Icon and
text centres in one row differ by at most `0.5px`: set the icon to
`display: block` and the text to a whole-pixel line height.

### `PanelHeader`

- One `48px` `.header-row`: way back, title, then New conversation, History and
  Close, in the same places as in the issue panel.
- When the panel covers an issue, the title becomes a breadcrumb,
  `← WAR-12 / Assistant`. Below `860px` the Back button provides the arrow.
- Do not add bars under it. Context belongs to the message, so it is in the
  composer.

### `ChatMessage`

- A question is right-aligned on `--muted`, at most `86%` wide, radius `9px`.
  An answer is full width without a surface, avatar or name.
- While nothing has arrived, it shows "Thinking…" in muted text.
- `Markdown` keeps headings between `13px` and `15px`, draws tables with
  row lines only, and scrolls wide code and tables inside themselves.

### `StepLine`

- `24px` muted line. One step shows its own title. Several collapse to
  "3 steps", which opens a list.
- Running: a spinner and the current step's title. Done: a muted check. Failed:
  a red icon and the word "Failed", also counted on the closed line.

### `ActionCard`

1. Title (`600`) and one small label on the right: "Needs approval" (muted) or
   "Needs confirmation" (red). The target is on the next line.
2. A line, then the `ChangeList`.
3. Footer: "Show IDs and versions" on the left, Reject and Approve on the right.

| State             | Look                                                                                          |
| ----------------- | --------------------------------------------------------------------------------------------- |
| Pending write     | Primary Approve.                                                                              |
| Pending high risk | Red label and red Approve. Approve waits, with a reason, until all shortened text was shown.  |
| Confirm           | The footer becomes a question that names the target, with Cancel (focused first) and Confirm. |
| Running           | No label or buttons. A spinner and "Running…" in the footer.                                  |
| Request failed    | A red sentence with Retry above the footer. The buttons stay.                                 |
| Decided           | The card is replaced by `ActionOutcome`.                                                      |

### `ChangeList`

- Short value: label, then `old → new` on one line, old in muted text.
- Addition: only the new value. Deletion: "Will be removed" once, then the
  values. Never repeat "Removed" for each row.
- Text of `72` characters or more, or with line breaks, uses the full width
  below its label. Similar texts become one word diff: removed words struck
  through, added words on a `16%` green fill. Texts that share less than half
  become "Before" and "After".
- More than `240` characters are shortened between words with "Show all" on the
  text edge. "Show less" takes its place.
- Lists of short names flow on one line. Longer items get a line each.
- `Name (id)` shows the name. IDs and `expected`, `version` and `revision`
  arguments are in the "IDs and versions" list, in `11px` mono. Every argument
  must stay reachable. Text that a person typed is never reinterpreted.

### `ActionOutcome`

- One `28px` line: status icon, title, target, state in words, chevron. It opens
  to the message and the changes. Consecutive outcomes read as one list. A
  created item is named by its title.
- Done and rejected stay closed. Partly done and failed show their message
  without a click.
- Partly done lists "Saved" (muted) and "Not saved" (full ink) in the label
  column, with "None" when a side is empty.

### `Composer` and `ContextChip`

- One `.control-group` box on `--card`: context, a text field that grows from
  `44px` to `160px`, and a tool row.
- Context is a `12px` line with a remove button, not a pill or a bar.
- The left of the tool row says why sending waits, or shows the counter from
  7,000 characters. The right is Send, or Stop while answering.
- `Enter` sends. It never approves an action.
- The provider notice stays below in `11.5px` muted text.

### `ChatNotice`

- An error has a red `14px` icon, a sentence and small outline buttons, with
  `role="alert"`. No fill or frame.
- A limit has a title and a sentence, and takes the composer's place. "Not
  configured" uses the same notice at the top of the panel.

### `ChatEmpty` and `HistoryRow`

- The empty state sits just above the composer: a `14px` title, one sentence, a
  line, and `34px` text rows for suggestions. No icon.
- A history row is `34px`: title, time, delete. Delete asks in the same row and
  focuses Cancel first.

### Do and don't

| Do                                              | Don't                                                        |
| ----------------------------------------------- | ------------------------------------------------------------ |
| Let the verb, one label and the button say risk | Tint the card, or add a coloured side stripe                 |
| Put a value next to its label                   | Put each value in its own box, or add Before/After columns   |
| Collapse a decision to one line                 | Keep a finished card at full height                          |
| Say in words what was saved                     | Rely on colour or an icon alone                              |
| Offer a decision for each action                | Offer "approve all"                                          |
| Use the `Bot` icon only at entry points         | Use sparkles, gradients, decorative icon tiles or many pills |
