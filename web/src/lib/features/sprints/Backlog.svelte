<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { tick, untrack } from 'svelte';
  import { ChevronRight, Flag, Plus } from '@lucide/svelte';
  import {
    planIssue,
    type BatchResult,
    type Board,
    type Issue,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { Badge } from '$lib/design-system';
  import ProjectToolbar from '$lib/components/ProjectToolbar.svelte';
  import BoardFilters from '../board/BoardFilters.svelte';
  import BoardFilterChips from '../board/BoardFilterChips.svelte';
  import { filterQuery, hasIssueFilters, parseFilters, type Filters } from '../board/filters';
  import SprintActions from './SprintActions.svelte';
  import SprintDates from './SprintDates.svelte';
  import { sprintClock } from './schedule.svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { draftFor, draftOwners } from '../issues/drafts';
  import { useWrite } from '../issues/write';
  import { unavailable } from '../board/configuration';
  import { preserveFocus, reveal } from '../board/focus';
  import { chunk, dropAnchor } from '../board/lanes';
  import { proposal, titles, type Action, type Proposal } from './lifecycle';
  import {
    backlog,
    backlogSearchUrl,
    searchGroups,
    nextCard,
    placement,
    placementState,
    projectPlan,
    type Group,
    type Plan
  } from './planning';
  import BacklogEdits from './BacklogEdits.svelte';
  import BacklogRow from './BacklogRow.svelte';
  import PlanDialog from './PlanDialog.svelte';
  import SprintDialog from './SprintDialog.svelte';

  let {
    board,
    options,
    open,
    refresh,
    create,
    createIssue,
    deleted,
    stale = false
  }: {
    board: Board;
    options: IssueOptions;
    open: (key: string) => void;
    refresh: () => Promise<void>;
    create?: (sprintId: string | null) => void;
    createIssue?: (parent?: IssueRef) => void;
    deleted: (result: BatchResult, keys: string[]) => void;
    stale?: boolean;
  } = $props();

  const session = useSession();
  const { projectId, reload } = untrack(() => ({ projectId: board.project.id, reload: refresh }));
  const manage = $derived(session.me.permissions.includes('sprint.manage'));
  const writable = $derived(session.me.permissions.includes('issue.write'));
  // A drop shows its result at once. The refreshed board then takes over.
  let dropped = $state.raw<Plan>();
  let settling = $state(false);
  let changing = $state(false);
  let edits: BacklogEdits;
  const display = $derived(dropped ? projectPlan(board, dropped) : board);
  const snapshot = $derived(backlog(display, options.sprints));
  const revision = $derived(board.project.revision);
  const split = $derived(snapshot.incomplete || revision !== options.project.revision);
  const active = $derived(options.sprints.find((s) => s.state === 'active'));
  const clock = sprintClock(() => active);
  const scheduled = $derived(clock.scheduled);

  let viewport: HTMLDivElement;
  // Sprint planning always includes every open sprint as a drop target.
  const filters = $derived({ ...parseFilters(page.url.searchParams), sprint: undefined });
  const query = $derived(filterQuery(filters));
  let collapsed = $state<Record<string, boolean>>({});
  let expanded = $state<Record<string, number>>({});
  $effect.pre(() => {
    void query;
    expanded = {};
  });
  function update(next: Filters) {
    const url = backlogSearchUrl(page.url, next.q ?? '');
    for (const key of ['type', 'label', 'priority', 'status', 'assignee'] as const) {
      const value = next[key];
      if (value) url.searchParams.set(key, value);
      else url.searchParams.delete(key);
    }
    void goto(url, {
      replaceState: true,
      keepFocus: true,
      noScroll: true,
      state: page.state
    });
  }
  const results = $derived(searchGroups(display, snapshot, filters, session.me.user.id));
  const filtering = $derived(hasIssueFilters(filters));
  let refreshing = $state(false);
  const blocked = $derived(stale || split || refreshing);
  const { draft, save } = useWrite<Plan, Issue>(projectId, 'backlog-move');
  let editing = $state.raw<Plan>();
  let sprint = $state.raw<Proposal>();
  let origin: HTMLElement | null = null;
  let notice = $state('');
  const plan = $derived(editing && (draft.value ?? editing));
  const retry = $derived(!!plan && draft.retrying(plan));
  function changePlan(next: Plan) {
    // Clear a rejected placement, but preserve the key if an ambiguous
    // request is edited and then restored before the next submission.
    if (draft.error && !retryable(draft.error)) draft.reapply(next);
    else draft.value = next;
  }
  const outstanding = $derived.by(() => {
    const items = [];
    for (const key of draftOwners(session.scope, projectId)) {
      if (!key.startsWith('sprint:')) continue;
      const entry = draftFor<Proposal>(session.scope, projectId, key);
      if (entry.value) items.push({ key, value: entry.value, pending: entry.pending });
    }
    return items;
  });
  const saving = $derived(changing || draft.pending || outstanding.some((d) => d.pending));
  const canMove = $derived(writable && !blocked && !saving);
  const draggable = $derived(canMove && !draft.value);

  $effect.pre(() => {
    void results;
    if (viewport) void preserveFocus(viewport);
  });

  async function refreshData() {
    refreshing = true;
    try {
      await reload();
    } finally {
      refreshing = false;
    }
  }
  function groupButton(id: string | null) {
    return viewport.querySelector<HTMLElement>(
      '[data-sprint-id="' + CSS.escape(id ?? 'none') + '"] [aria-expanded]'
    );
  }
  async function focusIssue(key: string, destination: string | null) {
    await tick();
    if (!viewport?.isConnected || document.querySelector('[role="dialog"],[role="menu"]')) return;
    reveal(
      viewport.querySelector<HTMLElement>('[data-issue-key="' + CSS.escape(key) + '"]') ??
        groupButton(destination) ??
        groupButton(null)
    );
  }
  async function close(id?: string) {
    const trigger = origin;
    editing = undefined;
    sprint = undefined;
    origin = null;
    await tick();
    if (!viewport?.isConnected || document.querySelector('[role="dialog"],[role="menu"]')) return;
    reveal((id && groupButton(id)) || (trigger?.isConnected && trigger) || groupButton(null));
  }
  function lifecycle(trigger: HTMLElement, action: Action, group?: Group) {
    if (!manage || saving || (action === 'delete' && blocked)) return;
    clock.update();
    origin = trigger;
    sprint =
      outstanding.find(
        (item) => item.value.action === action && item.value.original?.id === group?.sprint?.id
      )?.value ?? proposal(action, revision, group, session.me.timezone);
  }
  function edit(anchor: HTMLElement, issue: Issue) {
    const group = snapshot.groups.get(issue.sprintId);
    if (!canMove || !group) return;
    origin = anchor;
    editing = draft.value ?? placement(issue, issue.sprintId, nextCard(group, issue));
  }

  async function move(request: Plan) {
    if (
      !writable ||
      saving ||
      (!draft.retrying(request) && (blocked || placementState(snapshot, request) !== 'ready'))
    )
      return;
    const focus = !!editing;
    draft.value = request;
    notice = '';
    settling = true;
    if (!focus) dropped = request;
    let result: Issue | undefined;
    try {
      result = await save(request, (key) => planIssue(request.id, request.input, key));
      if (!result) dropped = undefined;
      if (result || draft.conflict || unavailable(draft.error)) await refreshData();
    } finally {
      dropped = undefined;
      settling = false;
    }
    if (!viewport?.isConnected) return;
    if (result) {
      editing = undefined;
      origin = null;
      notice = request.key + ' moved.';
      if (focus) await focusIssue(request.key, request.input.sprintId);
    } else if (!focus && draft.value && !document.querySelector('[role="dialog"],[role="menu"]')) {
      editing = draft.value;
    }
  }

  let dragged = $state.raw<{ issue: Issue; revision: number; query: string }>();
  let target = $state.raw<Plan>();
  function end() {
    dragged = undefined;
    target = undefined;
  }
  function over(event: DragEvent, id: string | null, cards: Issue[], folded: boolean) {
    if (!dragged || !draggable || revision !== dragged.revision || query !== dragged.query) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
    const buttons = (event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>(
      '[data-issue-key]'
    );
    const before = folded ? undefined : dropAnchor(cards, dragged.issue.id, event.clientY, buttons);
    if (target?.input.sprintId !== id || target.input.beforeId !== before?.id)
      target = placement(dragged.issue, id, before);
  }
  function drop(event: DragEvent, id: string | null, next?: Issue, limit = 0) {
    if (!dragged || !target || target.input.sprintId !== id) return;
    event.preventDefault();
    const request = target;
    const valid = draggable && revision === dragged.revision && query === dragged.query;
    end();
    if (!valid) return;
    if (next && request.input.beforeId === next.id) expanded[id ?? 'none'] = limit + chunk;
    void move(request);
  }
</script>

<ProjectToolbar view="backlog" projectKey={options.project.key}>
  <BoardFilters
    backlog
    people={board.people}
    columns={board.columns}
    labels={options.labels}
    userId={session.me.user.id}
    {filters}
    {update}
  />
</ProjectToolbar>
<BoardFilterChips {board} labels={options.labels} {filters} {update} />
<BacklogEdits
  bind:this={edits}
  bind:busy={changing}
  {options}
  canWrite={canMove}
  movable={(issue) => !draft.value || draft.value.id === issue.id}
  openIssue={open}
  {createIssue}
  move={edit}
  refresh={reload}
  {deleted}
  settled={async (issue) => {
    await tick();
    if (document.activeElement === document.body) await focusIssue(issue.key, issue.sprintId);
  }}
/>

<div
  class="viewport flex-1 overflow-auto"
  bind:this={viewport}
  {@attach focusWhenScrollable}
  role="region"
  aria-label="Sprint planning"
>
  <div
    class={[
      'plan mx-auto max-w-[1180px] grid grid-cols-1 gap-3.5',
      { settling: settling || changing }
    ]}
  >
    <div class="flex items-center gap-3">
      <div class="mr-auto">
        <h2 class="text-[17px] font-semibold tracking-[-0.015em]">Plan your sprints</h2>
        <p class="text-muted-foreground">
          {writable
            ? 'Drag issues from the backlog into a sprint.'
            : 'Explore planned work and the backlog.'}
          {#if writable}<span class="sr-only">
              Or use Move to choose a sprint and position.
            </span>{/if}
        </p>
      </div>
      {#if manage}
        <Button disabled={saving} onclick={(event) => lifecycle(event.currentTarget, 'create')}>
          <Plus />Create sprint
        </Button>
      {/if}
    </div>
    {#if split && !settling && !changing}
      <div role="alert" class="flex flex-wrap items-center gap-2">
        Sprint and issue snapshots differ. Refresh before planning.
        <Button variant="outline" disabled={refreshing} onclick={refreshData}>Refresh</Button>
      </div>
    {/if}
    <!-- Only a filter count takes up space. Progress text would push the list down on every move. -->
    <div role="status" class={filtering ? 'text-muted-foreground' : 'sr-only'}>
      {#if saving}Saving…{:else if filtering}{results.total} of {snapshot.cards.size} issues match{:else if notice}{notice}{/if}
    </div>
    {#if !editing && !sprint}
      {#if draft.value && writable && !draft.pending && !settling}
        <div class="flex flex-wrap items-center gap-2">
          <Button
            variant="outline"
            onclick={(e) => {
              origin = e.currentTarget;
              editing = draft.value;
            }}
          >
            Resume move · {draft.value.key}
          </Button>
          <Button variant="ghost" onclick={() => draft.reset()}>Discard move</Button>
        </div>
      {/if}
      {#if manage}
        {#each outstanding as item (item.key)}
          {#if !item.pending}
            <Button
              variant="outline"
              class="justify-self-start max-w-full"
              onclick={(e) => {
                clock.update();
                origin = e.currentTarget;
                sprint = item.value;
              }}
            >
              <span class="truncate">
                Resume: {titles[item.value.action]} · {item.value.fields.name}
              </span>
            </Button>
          {/if}
        {/each}
      {/if}
    {/if}
    {#each results.sections as { id, group, items, initial } (id)}
      {const key = $derived(id ?? 'none')}
      {const item = $derived(group.sprint)}
      {const folded = $derived(!!collapsed[key])}
      {const limit = $derived(expanded[key] ?? initial)}
      {const next = $derived(items[limit])}
      {const hovering = $derived(target?.input.sprintId === id)}
      {const before = $derived(hovering ? target?.input.beforeId : undefined)}
      <section
        aria-label={group.name}
        data-sprint-id={key}
        class={[
          'rounded-[11px] bg-card shadow-raised overflow-hidden transition-[box-shadow] duration-120',
          { hovering }
        ]}
        ondragover={(e) => over(e, id, items, folded)}
        ondrop={(e) => drop(e, id, next, limit)}
      >
        <header>
          <h3 class="max-w-full">
            <button
              class="flex items-center gap-2.5 font-semibold max-w-full rounded-md py-1"
              aria-label={'Toggle ' + group.name}
              aria-expanded={!folded}
              onclick={() => (collapsed[key] = !folded)}
            >
              <ChevronRight
                class={['size-3.5 ml-0.5 text-muted-foreground', { 'rotate-90': !folded }]}
              /><span class="truncate" title={group.name}>
                {group.name}
              </span>
            </button>
          </h3>
          {#if item}
            {#if item.state === 'active'}
              <Badge variant="tinted" tone="green">{scheduled ? 'Scheduled' : 'Active'}</Badge>
            {:else}
              <span class="sr-only">Planned</span>
            {/if}
            {#if item.startDate}
              <span class="dates"><SprintDates sprint={item} /></span>
            {/if}
          {/if}
          <span class="text-muted-foreground tabular-nums">
            {#if filtering}{items.length} of
            {/if}{group.cards.length}
            {group.cards.length === 1 ? 'issue' : 'issues'}
            <span class="sr-only"> · {group.points} {group.points === 1 ? 'point' : 'points'}</span>
          </span>
          <div class="pts ml-auto tabular-nums" title={group.points + ' points'}>
            {#if group.points}
              {#each ['todo', 'active', 'done'] as category, i}
                {const points = $derived(group.estimates[category as keyof typeof group.estimates])}
                {const label = $derived(['Not started', 'In progress', 'Done'][i])}
                <span
                  class="pt"
                  style:--tone={['var(--gray)', 'var(--amber)', 'var(--green)'][i]}
                  title={label + ': ' + points + ' points'}
                >
                  <span class="sr-only">{label} points: </span>{points}
                </span>
              {/each}
            {/if}
          </div>
          {#if manage && item}
            <div class="flex items-center gap-[9px]">
              {#if item.state === 'active'}
                <Button
                  size="sm"
                  variant="outline"
                  disabled={scheduled || saving || blocked}
                  title={scheduled
                    ? 'Scheduled for ' + item.startDate + ' · ' + item.timezone
                    : undefined}
                  onclick={(e) => lifecycle(e.currentTarget, 'complete', group)}
                >
                  Complete sprint
                </Button>
              {:else}
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!!active || !group.cards.length || saving || blocked}
                  title={active
                    ? 'Complete the active sprint first'
                    : !group.cards.length
                      ? 'Add an issue first'
                      : undefined}
                  onclick={(e) => lifecycle(e.currentTarget, 'start', group)}
                >
                  Start sprint
                </Button>
              {/if}
              <SprintActions
                planned={item.state === 'planned'}
                {saving}
                {blocked}
                run={(trigger, action) => lifecycle(trigger, action, group)}
              />
            </div>
          {/if}
        </header>
        {#if !folded}
          {#if item?.goal}
            <p
              class="border-t flex items-start gap-2 px-3.5 py-[9px] text-muted-foreground wrap-anywhere whitespace-pre-wrap"
            >
              <Flag class="mt-0.5" />{item.goal}
            </p>
          {/if}
          {#each items.slice(0, limit) as issue (issue.id)}
            <div
              class={[
                'relative',
                { anchor: before === issue.id, dragging: dragged?.issue.id === issue.id }
              ]}
            >
              <BacklogRow
                {issue}
                column={snapshot.columns.get(issue.columnId)!}
                {open}
                {writable}
                {draggable}
                disabled={!canMove}
                edit={(anchor, picker) => edits.edit(anchor, issue, picker)}
                start={() => (dragged = { issue, revision, query })}
                {end}
              />
            </div>
          {:else}
            {#if !next}
              <p data-drop-zone>
                {group.cards.length
                  ? 'No matching issues'
                  : item && writable
                    ? 'Drag issues here to plan this sprint.'
                    : item
                      ? 'No issues yet'
                      : 'The backlog is empty.'}
              </p>
            {/if}
          {/each}
          <div
            class={[
              'relative flex flex-wrap items-center gap-2 border-t px-2 py-[5px] empty:hidden',
              { anchor: hovering && (!before || next?.id === before) }
            ]}
          >
            {#if next}
              <Button
                variant="outline"
                size="sm"
                data-more-backlog
                onclick={() => {
                  expanded[key] = limit + chunk;
                  void focusIssue(next.key, id);
                }}
              >
                Show {Math.min(chunk, items.length - limit)} more · {items.length - limit} left
              </Button>
            {/if}
            {#if create && writable}
              <Button
                variant="ghost"
                size="sm"
                disabled={blocked || saving}
                onclick={() => create?.(id)}
              >
                <Plus />New issue
              </Button>
            {/if}
          </div>
        {/if}
      </section>
    {/each}
  </div>
</div>

{#if sprint && manage}
  <SprintDialog
    initial={sprint}
    {options}
    {snapshot}
    {revision}
    stale={blocked}
    {scheduled}
    refresh={reload}
    {close}
  />
{:else if plan && writable}
  <PlanDialog
    {plan}
    {snapshot}
    stale={blocked}
    busy={saving || refreshing}
    {retry}
    error={retry || !retryable(draft.error) ? draft.error : undefined}
    change={changePlan}
    submit={move}
    close={() => {
      draft.reset();
      void close();
    }}
    dismiss={() => close()}
    refresh={refreshData}
  />
{/if}

<style>
  .viewport {
    outline-offset: -2px;
  }
  .plan {
    padding: 16px 16px 40px;
  }
  header {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 9px;
    padding: 7px 12px 7px 8px;
    min-height: 46px;
    border-radius: inherit;
    background: color-mix(in oklab, var(--muted) 55%, var(--card));
  }
  header:not(:last-child) {
    border-bottom-left-radius: 0;
    border-bottom-right-radius: 0;
  }
  /* Buttons are off for a moment during a move. Fading them all would flash. */
  .settling :global(button:disabled) {
    opacity: 1;
  }
  .pts {
    display: flex;
    gap: 3px;
  }
  .pt {
    --tone: var(--gray);
    font-size: 11.5px;
    font-weight: 600;
    min-width: 22px;
    text-align: center;
    border-radius: 5px;
    padding: 1px 5px;
    background: color-mix(in oklab, var(--tone) 13%, transparent);
    color: color-mix(in oklab, var(--tone) 78%, var(--foreground));
  }
  .hovering {
    box-shadow: 0 0 0 1.5px var(--accent-foreground);
  }
  [data-drop-zone] {
    margin: 10px;
    padding: 20px;
    text-align: center;
    border: 1px dashed var(--input);
    border-radius: 9px;
    color: var(--muted-foreground);
  }
  .dragging {
    opacity: 0.4;
  }
  .anchor::before {
    content: '';
    position: absolute;
    inset: -1px 0 auto;
    height: 2px;
    background: var(--accent-foreground);
  }
  @container (max-width:560px) {
    .plan {
      padding: 12px 10px;
    }
    .dates {
      display: none;
    }
  }
</style>
