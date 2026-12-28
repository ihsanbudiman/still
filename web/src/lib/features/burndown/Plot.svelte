<script lang="ts">
  import type { BurndownReport } from '$lib/api/client';
  import { ChevronDown, Table2 } from '@lucide/svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { dayLabel } from '../timeline/calendar';
  import { number, plot } from './report';

  let { report }: { report: BurndownReport } = $props();
  const model = $derived(plot(report));
  const points = $derived(model.points);
  const end = $derived(points.length - 1);
  const unit = $derived(report.unit === 'points' ? 'Story points' : 'Issues');
  const help = $props.id();
  const dailyId = help + '-daily';
  let width = $state(0);
  const labels = $derived.by(() => {
    if (!end) return points;
    const space = width <= 340 ? 88 : width <= 680 ? 64 : 50;
    const interval = Math.max(1, Math.ceil((space * end) / Math.max(1, width)));
    const today = points.findIndex((p) => p.today);
    const separated = (a: number, b: number, gap = 48) => (Math.abs(a - b) * width) / end >= gap;
    const showToday = today > 0 && separated(today, 0, 64) && separated(today, end, 64);
    return points.filter(
      (_, i) =>
        i === 0 ||
        i === end ||
        (showToday && i === today) ||
        (i % interval === 0 && separated(i, end) && (!showToday || separated(i, today, 64)))
    );
  });
  let inspecting = $state(false);
  let selected = $state<number>();
  const index = $derived(Math.min(end, selected ?? Math.max(0, model.last)));
  const point = $derived(points[index]);
  const description = $derived(
    point.label +
      ': ' +
      (point.remaining === null
        ? 'No actual'
        : number(point.remaining) + ' ' + unit.toLowerCase() + ' remaining') +
      (point.guideline === null ? '' : ', guideline ' + number(point.guideline))
  );
  function inspect(event: PointerEvent & { currentTarget: HTMLElement }) {
    const box = event.currentTarget.getBoundingClientRect();
    selected = Math.max(
      0,
      Math.min(end, Math.round(((event.clientX - box.left) / box.width) * end))
    );
    inspecting = true;
  }
  function keyboard(event: KeyboardEvent) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key === 'Escape') {
      inspecting = false;
      return;
    }
    const next = {
      ArrowLeft: index - 1,
      ArrowRight: index + 1,
      ArrowUp: index + 1,
      ArrowDown: index - 1,
      Home: 0,
      End: end,
      PageUp: index + 7,
      PageDown: index - 7
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    selected = Math.max(0, Math.min(end, next));
    inspecting = true;
  }
  let expanded = $state(false);
</script>

<div class="legend">
  <strong>{unit}</strong>
  <span><i></i>Remaining</span><span><i class="guide"></i>Guideline</span>
  <span><i class="off"></i>Non-working days</span>
  {#if report.sprint.endDate && points.some((p, i) => p.plannedEnd && i < end)}
    <span>
      <i class="planned"></i>Planned end · {dayLabel(report.sprint.endDate, false)}
    </span>
  {/if}
  <button
    type="button"
    class="disclosure"
    aria-expanded={expanded}
    aria-controls={expanded ? dailyId : undefined}
    title="Daily values"
    onclick={() => (expanded = !expanded)}
  >
    <Table2 aria-hidden="true" class="size-3.5" /><span>Daily values</span><ChevronDown
      aria-hidden="true"
      class="size-3"
    />
  </button>
</div>
{#if expanded}
  <div
    id={dailyId}
    class="daily"
    role="region"
    aria-label="Burndown data"
    {@attach focusWhenScrollable}
  >
    <table aria-label="Daily values">
      <thead>
        <tr>
          <th scope="col">Date</th><th scope="col">Remaining ({unit.toLowerCase()})</th><th
            scope="col"
          >
            Guideline
          </th>
        </tr>
      </thead>
      <tbody>
        {#each points as p}
          <tr>
            <th scope="row">{p.label}</th><td>{p.remaining ?? 'No actual'}</td><td>
              {number(p.guideline)}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}
<p id={help} class="sr-only">
  Use the arrow keys to move between dates. Home and End jump to the first and last values. Escape
  dismisses the tooltip. Daily values are also available in a table.
</p>
<div
  class="plot"
  bind:clientWidth={width}
  role="slider"
  tabindex="0"
  aria-label="Inspect burndown"
  aria-describedby={help}
  aria-valuemin={1}
  aria-valuemax={points.length}
  aria-valuenow={index + 1}
  aria-valuetext={description}
  onkeydown={keyboard}
  onfocus={() => (inspecting = true)}
  onblur={() => (inspecting = false)}
  onpointerdown={(event) => {
    event.currentTarget.focus({ preventScroll: true });
    inspect(event);
  }}
  onpointermove={inspect}
  onpointerleave={(event) => {
    if (event.pointerType !== 'touch') inspecting = false;
  }}
  onpointercancel={() => (inspecting = false)}
  style:--gutter={String(model.ticks.at(-1)?.value ?? 0).length * 8 + 18 + 'px'}
>
  <svg aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
    {#each points as p}
      {#if p.nonWorking}<rect
          x={p.left}
          width={p.right - p.left}
          height="100"
          fill="var(--muted)"
          opacity="0.72"
        />{/if}
    {/each}
    {#each model.ticks as tick}
      <path d={'M0 ' + tick.y + ' H100'} stroke="var(--border)" />
    {/each}
    {#each points as p}
      {#if p.plannedEnd || p.today}
        <path
          d={'M' + p.x + ' 0 V100'}
          stroke={p.today ? 'var(--accent-foreground)' : 'var(--gray)'}
          stroke-dasharray={p.today ? '4 4' : '2 4'}
        />
      {/if}
    {/each}
    <path d={model.guide} stroke="var(--gray)" stroke-width="1.8" stroke-dasharray="5 5" />
    <path d={model.actual} stroke="var(--destructive)" stroke-width="2.5" />
  </svg>
  {#each model.ticks as tick}<span aria-hidden="true" class="tick" style:top={tick.y + '%'}>
      {tick.value}
    </span>{/each}
  {#each labels as label}<span
      aria-hidden="true"
      class={['date', { today: label.today }]}
      style:left={label.x + '%'}
    >
      {label.phase ??
        (label.today ? 'Today · ' + dayLabel(label.date, false) : dayLabel(label.date, false))}
    </span>{/each}
  {#if points.length === 1 || points[0].phase}
    <span
      aria-hidden="true"
      class="target"
      style:left={points[0].x + '%'}
      style:top={model.guideStart + '%'}
    ></span>
  {/if}
  {#each points as p, i}
    {#if p.dot && (p.end || !i || points.length * 10 < width || points[i - 1]?.remaining === null)}
      <span
        aria-hidden="true"
        class={['dot', { end: p.end }]}
        style:left={p.x + '%'}
        style:top={p.y + '%'}
      ></span>
    {/if}
  {/each}
  {#if inspecting}
    <span aria-hidden="true" class="cursor" style:left={point.x + '%'}></span>
  {/if}
</div>
<div class="readout" aria-live="polite" aria-atomic="true">
  {#if inspecting}
    <div
      role="tooltip"
      class={['tip', { above: (point.y ?? 100) > 50 }]}
      style:left={point.x + '%'}
      style:translate={-point.x + '% 0'}
    >
      <strong>{point.label}</strong>
      <div>Remaining <b>{number(point.remaining)}</b></div>
      <div>Guideline <span>{number(point.guideline)}</span></div>
    </div>
  {/if}
</div>

<style>
  .legend,
  .legend span,
  .disclosure {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--secondary-foreground);
    font-size: 12px;
  }
  .legend {
    margin: 16px 20px 0;
    flex-wrap: wrap;
    gap: 8px 18px;
  }
  .legend strong {
    margin-inline-end: auto;
    font-weight: 500;
  }
  .disclosure {
    border: 0;
    border-radius: 4px;
    background: none;
    padding: 0;
    font: inherit;
    cursor: pointer;
    outline-offset: 4px;
  }
  i {
    width: 19px;
    border-top: 2.5px solid var(--destructive);
  }
  i.guide {
    border-top: 2px dashed var(--gray);
  }
  i.planned {
    width: 2px;
    height: 14px;
    border: none;
    border-left: 2px dotted var(--muted-foreground);
  }
  i.off {
    border: none;
    border-radius: 3px;
    width: 12px;
    height: 12px;
    background: var(--muted);
    box-shadow: inset 0 0 0 1px var(--border);
  }
  .plot {
    position: relative;
    --height: clamp(208px, 30vh, 340px);
    height: var(--height);
    margin: 24px 40px 0 max(52px, var(--gutter));
    isolation: isolate;
    font-size: 11.5px;
    color: var(--muted-foreground);
    cursor: crosshair;
    touch-action: pan-y pinch-zoom;
    user-select: none;
    outline-offset: 7px;
  }
  .plot svg {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    overflow: visible;
    fill: none;
    pointer-events: none;
    stroke-linejoin: round;
  }
  path {
    vector-effect: non-scaling-stroke;
  }
  .plot span {
    position: absolute;
    pointer-events: none;
    white-space: nowrap;
  }
  .tick {
    right: calc(100% + 12px);
    translate: 0 -50%;
  }
  .date {
    top: calc(100% + 12px);
    translate: -50% 0;
  }
  .today {
    color: var(--accent-foreground);
    font-weight: 600;
  }
  .dot,
  .target {
    border-radius: 50%;
    width: 7px;
    height: 7px;
    background: var(--card);
    box-shadow: inset 0 0 0 2px var(--destructive);
    translate: -50% -50%;
  }
  .dot.end {
    width: 9px;
    height: 9px;
    background: var(--destructive);
    box-shadow:
      0 0 0 2px var(--card),
      0 0 0 5px color-mix(in oklab, var(--destructive) 14%, transparent);
  }
  .target {
    width: 15px;
    height: 15px;
    background: none;
    border: 2px dashed var(--muted-foreground);
    box-shadow: none;
  }
  .cursor {
    top: 0;
    bottom: 0;
    border-left: 1px solid var(--muted-foreground);
  }
  .readout {
    position: relative;
    margin: 0 12px;
    height: 44px;
    pointer-events: none;
  }
  .tip {
    position: absolute;
    bottom: 58px;
    width: min(190px, 100%);
    border-radius: 8px;
    box-shadow: var(--popup);
    background: var(--popover);
    padding: 10px 12px;
    font-size: 12px;
    z-index: 2;
    overflow-wrap: anywhere;
  }
  .tip.above {
    bottom: auto;
    top: calc(14px - clamp(208px, 30vh, 340px));
  }
  .tip div {
    display: flex;
    justify-content: space-between;
    gap: 10px;
    margin-top: 4px;
  }
  .tip b {
    color: var(--destructive);
  }
  .disclosure:hover {
    color: var(--accent-foreground);
  }
  .disclosure[aria-expanded='true'] :global(svg:last-child) {
    rotate: 180deg;
  }
  .daily {
    margin-top: 12px;
    max-height: 320px;
    overflow: auto;
    outline-offset: -3px;
  }
  table {
    width: 100%;
    font-size: 12px;
    text-align: right;
  }
  th,
  td {
    padding: 8px 16px;
    border-top: 1px solid var(--border);
  }
  th {
    font-weight: 500;
  }
  th:first-child {
    text-align: left;
  }
  thead {
    position: sticky;
    top: 0;
    background: var(--muted);
  }
  @container (max-width:760px) {
    .legend {
      margin-inline: 12px;
    }
    .legend .disclosure span,
    .disclosure :global(svg:last-child) {
      position: absolute;
      clip-path: inset(50%);
      width: 1px;
      height: 1px;
      overflow: hidden;
    }
  }
  @container (max-width:560px) {
    .legend {
      gap: 7px 12px;
    }
    .legend strong {
      display: none;
    }
    .disclosure {
      margin-inline-start: auto;
    }
    th,
    td {
      padding: 8px;
    }
    .plot {
      margin-inline: max(36px, var(--gutter)) 28px;
    }
  }
  @container (max-width:430px) {
    .legend span {
      font-size: 11px;
    }
    i {
      width: 14px;
    }
  }
</style>
