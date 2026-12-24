<script lang="ts">
  import { sprintLabel } from '$lib/sprint-name';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import {
    Calendar,
    ChevronLeft,
    ChevronRight,
    CircleDot,
    Flag,
    List,
    Plus,
    RefreshCw,
    SearchX,
    Trash2,
    User,
    X
  } from '@lucide/svelte';
  import { onDestroy, tick, untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import {
    ApiError,
    bulkIssues,
    duplicateIssue,
    editIssue,
    getIssueView,
    type BatchResult,
    type Issue,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { EmptyState, inputModality, restoreFocus as returnTo } from '$lib/design-system';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import { focusWhenScrollable } from '$lib/scrollable';
  import {
    loadHidden,
    patch,
    preferenceKey,
    presetName,
    readGroup,
    sortBy,
    viewParams,
    withPreset,
    type ListColumn,
    type Sort
  } from './filters';
  import {
    batch,
    canPlan,
    reapplyProblem,
    fieldNames,
    selectable,
    selectionLimit,
    visibleRows,
    type Action,
    type Change,
    type Picker,
    type Target
  } from './rows';
  import ListToolbar from './ListToolbar.svelte';
  import ListTools from './ListTools.svelte';
  import IssueTable from './IssueTable.svelte';
  import IssueActions from './IssueActions.svelte';

  let {
    options,
    directoryStale,
    openIssue,
    openShortcuts,
    createIssue,
    refresh,
    deleted
  }: {
    options: IssueOptions;
    directoryStale: boolean;
    openIssue: (key: string) => void;
    openShortcuts?: () => void;
    createIssue?: (parent?: IssueRef) => void;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
  } = $props();
  const session = useSession();
  const canWrite = $derived(session.me.permissions.includes('issue.write'));
  // Like the Board, the shell is keyed by project. Keep callbacks bound to the
  // originating project even if a request completes after a navigation.
  const { project, invalidate, notifyDeleted } = untrack(() => ({
    project: options.project,
    invalidate: refresh,
    notifyDeleted: deleted
  }));
  const notices = session.deletionsFor(project.id);
  const remove = useDeleteIssues(notices, notifyDeleted);
  const scope = [...session.scope];
  const storage = preferenceKey(scope, project.id);
  let hidden = $state(loadHidden(storage));
  function toggleColumn(key: ListColumn) {
    hidden = hidden.includes(key) ? hidden.filter((c) => c !== key) : [...hidden, key];
    try {
      localStorage.setItem(storage, JSON.stringify(hidden));
    } catch {
      /* Local changes still apply. */
    }
  }
  const panelKey = $derived(page.state.issuePanelKey ?? page.url.searchParams.get('issue'));
  const params = $derived(viewParams(page.url.searchParams));
  const queryString = $derived(params.toString());
  const view = createQuery(() => {
    const search = queryString;
    return {
      queryKey: [...scope, 'issueView', project.id, search],
      queryFn: ({ signal }) => getIssueView(project.key, new URLSearchParams(search), signal)
    };
  });
  const data = $derived(view.isError && !retryable(view.error) ? undefined : view.data);
  let region = $state<HTMLDivElement>();
  let input = $state<HTMLInputElement>();
  let target = $state.raw<Target>();
  let feedback = $state('');
  let duplicate = $state('');
  let restoreRow = $state('');
  const collapsed = new SvelteSet<string>();
  const selected = new SvelteSet<string>();
  const entries = $derived(visibleRows(data?.rows ?? [], readGroup(params), collapsed));
  const available = $derived(selectable(entries));
  const active = $derived(available.filter((issue) => selected.has(issue.id)));
  const tooMany = $derived(available.length > selectionLimit);
  const bulkActions = [
    { picker: 'columnId', label: 'Status', icon: CircleDot },
    { picker: 'priority', label: 'Priority', icon: Flag },
    { picker: 'assigneeId', label: 'Assignee', icon: User },
    { picker: 'sprintId', label: 'Sprint', icon: RefreshCw },
    { picker: 'dueDate', label: 'Due date', icon: Calendar },
    { picker: 'delete', label: 'Delete', icon: Trash2 }
  ] as const;

  let restoreControl = $state<{ query: string; control: Sort | 'page' }>();
  function update(next: URLSearchParams, control?: Sort | 'page') {
    restoreControl = control ? { query: viewParams(next).toString(), control } : undefined;
    const url = new URL(page.url);
    url.search = next.toString();
    void goto(url, { replaceState: true, keepFocus: true, noScroll: true });
  }
  function goToPage(number: number) {
    update(patch(params, { page: String(number) }), 'page');
  }
  $effect(() => {
    // A server sort or page change can replace the entire table. Don't steal
    // focus if the user has already moved on while the request was in flight.
    if (!restoreControl || restoreControl.query !== queryString || view.isPending) return;
    const { control } = restoreControl;
    restoreControl = undefined;
    if (document.activeElement !== document.body || panelKey) return;
    const header = region?.querySelector<HTMLButtonElement>(`[data-sort="${control}"]`);
    if (header) header.focus({ preventScroll: true });
    else focusFirst();
  });
  $effect(() => {
    queryString;
    untrack(() => {
      collapsed.clear();
      selected.clear();
      region?.scrollTo(0, 0);
    });
  });
  $effect(() => {
    // Never submit a collapsed, filtered-out or newly contextual row.
    const visible = new Set(available.map((issue) => issue.id));
    for (const id of selected) if (!visible.has(id)) selected.delete(id);
    if (
      target &&
      (!target.anchor.isConnected ||
        (target.bulk && target.issues.some((issue) => !visible.has(issue.id))))
    ) {
      target = undefined;
      feedback = 'The visible issues changed. Review your selection.';
    }
  });
  function select(id: string) {
    if (selected.has(id)) selected.delete(id);
    else if (selected.size < selectionLimit && available.some((issue) => issue.id === id))
      selected.add(id);
    else if (selected.size >= selectionLimit) feedback = 'Select up to 200 issues at once.';
  }
  function selectAll() {
    if (tooMany) return;
    if (selected.size === available.length) selected.clear();
    else for (const issue of available) selected.add(issue.id);
  }
  function close() {
    const previous = target?.anchor;
    target = undefined;
    void tick().then(() => {
      if (previous?.isConnected && !previous.disabled) returnTo(previous);
      else if (inputModality() === 'keyboard') focusFirst();
    });
  }
  function focusFirst(key?: string) {
    const requested = key
      ? region?.querySelector<HTMLButtonElement>(`[data-issue-key="${CSS.escape(key)}"]`)
      : null;
    const first = region?.querySelector<HTMLButtonElement>('[data-issue-key]');
    const next = requested ?? first ?? input;
    next?.focus({ preventScroll: true });
    next?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }
  function edit(anchor: HTMLButtonElement, issue: Issue, picker: Picker) {
    if (busy) return;
    if (target?.anchor === anchor) return close();
    target = { anchor, issues: [issue], picker, bulk: false };
  }
  function bulk(anchor: HTMLElement, picker: Picker) {
    if (!(anchor instanceof HTMLButtonElement) || !active.length || active.length > selectionLimit)
      return;
    if (busy) return;
    if (target?.anchor === anchor) return close();
    target = { anchor, issues: active, picker, bulk: true };
  }

  type Attempt = { issues: Issue[]; bulk: boolean; change?: Change; retryKey: string };
  let failed = $state.raw<{ attempt: Attempt; error: unknown }>();
  let mounted = true;
  onDestroy(() => {
    mounted = false;
  });
  const save = createMutation(() => ({
    mutationFn: async ({ change, issues, bulk, retryKey }: Attempt) => {
      const first = issues[0];
      if (!change) return duplicateIssue(first.id, retryKey);
      const input = batch(issues, change);
      if (bulk) return bulkIssues(project.key, input, retryKey);
      return editIssue(first.id, input.items[0].edit!, retryKey);
    },
    onError: (error, attempt) => {
      failed = { error, attempt };
    },
    onSuccess: async (result, attempt) => {
      if (attempt.bulk) selected.clear();
      failed = undefined;
      if (!attempt.change && 'key' in result) {
        duplicate = result.key;
        feedback = `Created ${result.key}.`;
      } else
        feedback = attempt.bulk
          ? `${attempt.issues.length} ${attempt.issues.length === 1 ? 'issue' : 'issues'} updated.`
          : `${attempt.issues[0].key} updated.`;
      await invalidate();
    },
    onSettled: restoreFocus
  }));
  const busy = $derived(save.isPending || remove.isPending);
  async function restoreFocus() {
    await tick();
    if (
      mounted &&
      document.activeElement === document.body &&
      !panelKey &&
      !document.querySelector('[role="dialog"]')
    )
      focusFirst(restoreRow);
  }
  function run(attempt: Attempt) {
    if (!canWrite || busy) return;
    failed = undefined;
    restoreRow = attempt.issues[0].key;
    feedback = duplicate = '';
    save.mutate(attempt);
  }
  function submit(action: Action) {
    if (!target || !canWrite || busy) return;
    const { issues, bulk } = target;
    close();
    if (action.kind === 'delete') {
      const attempt = notices.begin(
        issues.map((issue) => issue.key),
        bulk ? { projectKey: project.key, input: batch(issues) } : { id: issues[0].id }
      );
      feedback = duplicate = '';
      if (!attempt) return;
      restoreRow = issues[0].key;
      remove.mutate(attempt, {
        onSuccess: () => {
          if (bulk) selected.clear();
        },
        onSettled: restoreFocus
      });
      return;
    }
    const change = action.kind === 'edit' ? action.change : undefined;
    run({ issues, bulk, change, retryKey: newRetryKey() });
  }
  function proposal(attempt: Attempt) {
    const { issues, change } = attempt;
    const subject = issues.length === 1 ? issues[0].key : `${issues.length} issues`;
    if (!change) return `${subject} · duplicate`;
    const { field, value } = change;
    const sprint = field === 'sprintId' ? options.sprints.find((s) => s.id === value) : undefined;
    const name =
      field === 'columnId'
        ? options.columns.find((c) => c.id === value)?.name
        : field === 'sprintId'
          ? value === null
            ? 'Backlog'
            : sprint
              ? sprintLabel(sprint.name)
              : 'Unavailable sprint'
          : field === 'assigneeId'
            ? options.people.find((p) => p.id === value)?.name
            : value;
    return `${subject} · ${fieldNames[field]} → ${name ?? value ?? 'Clear'}`;
  }
  const conflict = $derived(
    failed?.error instanceof ApiError &&
      (failed.error.status === 409 ||
        (failed.attempt.change?.field === 'sprintId' && [400, 404].includes(failed.error.status)))
  );
  let refreshed = $state.raw<Attempt>();
  let reloading = $state(false);
  const currentSnapshot = $derived(
    !reloading &&
      !directoryStale &&
      view.isSuccess &&
      !view.isFetching &&
      view.data?.revision === options.project.revision
  );
  async function reload(attempt: Attempt) {
    if (reloading) return;
    refreshed = undefined;
    reloading = true;
    try {
      // An issue-only refresh can still offer a deleted or completed sprint.
      await invalidate();
      await tick();
      if (mounted && failed?.attempt === attempt) refreshed = attempt;
    } finally {
      reloading = false;
    }
  }
  function reapply(attempt: Attempt) {
    if (!currentSnapshot || refreshed !== attempt || !attempt.change) return;
    const issues = latestIssues(attempt);
    if (issues.length !== attempt.issues.length || reapplyProblem(issues, attempt.change, options))
      return;
    run({ ...attempt, issues, retryKey: newRetryKey() });
  }
  function latestIssues(attempt: Attempt) {
    const latest = new Map(available.map((issue) => [issue.id, issue]));
    return attempt.issues.flatMap(({ id }) => latest.get(id) ?? []);
  }

  function keyboard(event: KeyboardEvent) {
    if (
      !session.verified ||
      event.isComposing ||
      event.defaultPrevented ||
      event.repeat ||
      event.metaKey ||
      event.altKey ||
      event.ctrlKey ||
      panelKey ||
      target ||
      document.querySelector('[role="dialog"],[role="menu"],[role="listbox"]')
    )
      return;
    const element = event.target;
    if (
      !(element instanceof HTMLElement) ||
      element.isContentEditable ||
      element.closest(
        'textarea,select,input:not([type="checkbox"]),[role="combobox"],[role="textbox"]'
      )
    )
      return;
    const key = event.key.toLowerCase();
    if (key === 'escape' && selected.size) selected.clear();
    else if (element.closest('input')) return;
    else if (key === '/') input?.focus();
    else if (key === 'j' || key === 'k') {
      const rows = Array.from(
        region?.querySelectorAll<HTMLButtonElement>('[data-issue-key]') ?? []
      );
      const current = rows.findIndex((row) => row === element);
      const next = rows[Math.max(0, Math.min(rows.length - 1, current + (key === 'j' ? 1 : -1)))];
      next?.focus({ preventScroll: true });
      next?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    } else if (key === 'x' && canWrite && !busy && element.dataset.issueKey) {
      const issue = available.find((issue) => issue.key === element.dataset.issueKey);
      if (issue) select(issue.id);
    } else return; // Enter natively activates the focused issue button.
    event.preventDefault();
  }
</script>

<svelte:window onkeydown={keyboard} />
<ListToolbar
  {options}
  userId={session.me.user.id}
  {params}
  {update}
  {hidden}
  {toggleColumn}
  bind:input
/>
{#if save.isPending}
  <p role="status" class="message">Saving…</p>
{:else if failed}
  {const attempt = $derived(failed.attempt)}
  <div role="alert" class="message">
    <span>{proposal(attempt)} · {failure(failed.error)}</span>
    {#if retryable(failed.error)}
      <Button variant="outline" onclick={() => run(attempt)}>Retry</Button>
    {:else if conflict}
      <Button
        variant="outline"
        disabled={view.isFetching || reloading}
        onclick={() => reload(attempt)}
      >
        Refresh issues
      </Button>
      {#if refreshed === attempt && attempt.change}
        {const latest = $derived(latestIssues(attempt))}
        {const problem = $derived(reapplyProblem(latest, attempt.change, options))}
        {#if !currentSnapshot}
          <span>Refresh issues and project details before applying this change.</span>
        {:else if latest.length !== attempt.issues.length}
          <span>Some issues are no longer visible.</span>
        {:else if problem}
          <span>{problem}</span>
          {#if attempt.change.field === 'sprintId' && latest.every(canPlan)}
            <Button
              variant="outline"
              onclick={(e) =>
                e.currentTarget instanceof HTMLButtonElement &&
                (target = {
                  anchor: e.currentTarget,
                  issues: latest,
                  picker: 'sprintId',
                  bulk: attempt.bulk
                })}
            >
              Choose another sprint
            </Button>
          {/if}
        {:else}
          <Button variant="outline" onclick={() => reapply(attempt)}>Apply to latest</Button>
        {/if}
      {/if}
    {/if}
    <Button variant="ghost" onclick={() => (failed = undefined)}>Dismiss</Button>
  </div>
{:else if feedback}
  <div role="status" class="message">
    {feedback}
    {#if duplicate}<Button variant="outline" size="sm" onclick={() => openIssue(duplicate)}>
        Open issue
      </Button>{/if}
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label="Dismiss"
      onclick={() => (feedback = duplicate = '')}
    >
      <X />
    </Button>
  </div>
{/if}
{#if view.isError}
  <div role="alert" class="message">
    {data ? 'Could not refresh issues.' : 'Could not load issues.'}
    {failure(view.error)}
    <Button variant="outline" disabled={view.isFetching} onclick={() => view.refetch()}>
      Retry
    </Button>
    <Button variant="ghost" onclick={() => update(new URLSearchParams())}>Reset view</Button>
  </div>
{/if}
{#if canWrite && tooMany}<p class="message">
    Select up to 200 matching issues individually, or narrow your filters.
  </p>{/if}
<div class="relative flex flex-1 min-h-0 flex-col">
  <div
    bind:this={region}
    {@attach focusWhenScrollable}
    role="region"
    aria-label="Issue list"
    aria-busy={view.isFetching}
    class="relative flex-1 min-h-0 overflow-auto scroll-pt-9 outline-offset-[-2px]"
  >
    {#if data && entries.length}
      <IssueTable
        {entries}
        {options}
        {params}
        {collapsed}
        {selected}
        matches={available.length}
        {hidden}
        {panelKey}
        sort={(key) => update(sortBy(params, key), key)}
        collapse={(id) => (collapsed.has(id) ? collapsed.delete(id) : collapsed.add(id))}
        {select}
        {selectAll}
        {openIssue}
        {canWrite}
        create={canWrite && createIssue ? () => createIssue?.() : undefined}
        {edit}
        {busy}
      />
    {:else if data}
      <section aria-live="polite">
        {#if !data.projectTotal}
          <EmptyState title="No issues yet">
            {#snippet icon()}<List />{/snippet}
            {#snippet actions()}
              {#if createIssue && canWrite}<Button
                  variant="outline"
                  onclick={() => createIssue?.()}
                >
                  <Plus />New issue
                </Button>{/if}
            {/snippet}
          </EmptyState>
        {:else if data.total && data.page > data.pageCount}
          <EmptyState title="This page is empty">
            {#snippet icon()}<SearchX />{/snippet}
            {#snippet actions()}
              <Button variant="outline" onclick={() => goToPage(data.pageCount)}>
                Go to last page
              </Button>
            {/snippet}
          </EmptyState>
        {:else}
          <EmptyState title="No issues match" description="Try another search, or remove a filter.">
            {#snippet icon()}<SearchX />{/snippet}
            {#snippet actions()}
              <div class="flex flex-wrap justify-center gap-2">
                {#if presetName(params) !== 'Default view'}
                  <Button
                    variant="outline"
                    onclick={() => {
                      update(withPreset(params, 'Default view'));
                      input?.focus();
                    }}
                  >
                    Clear filters
                  </Button>
                {/if}
                {#if readGroup(params) !== 'parent'}<Button
                    variant="ghost"
                    onclick={() => update(patch(params, { group: 'parent' }))}
                  >
                    Show epics in parent view
                  </Button>{/if}
              </div>
            {/snippet}
          </EmptyState>
        {/if}
      </section>
    {:else if view.isPending}
      <p role="status" class="p-5 text-center text-muted-foreground">Loading issues…</p>
    {/if}
  </div>
  {#if canWrite && active.length}
    <div class="bulk" role="group" aria-label="Bulk actions">
      <span class="bulk-count">{active.length} selected</span>
      <span class="vl" aria-hidden="true"></span>
      {#each bulkActions.filter((item) => item.picker !== 'sprintId' || active.every(canPlan)) as action}
        {#if action.picker === 'delete'}<span class="vl" aria-hidden="true"></span>{/if}
        <Button
          variant={action.picker === 'delete' ? 'destructive-ghost' : 'ghost'}
          disabled={busy}
          class="px-2"
          aria-label={action.label}
          title={action.label}
          aria-haspopup="dialog"
          onclick={(e) => bulk(e.currentTarget, action.picker)}
        >
          <action.icon /><span class="action-label">{action.label}</span>
        </Button>
      {/each}
      <span class="vl" aria-hidden="true"></span>
      <Button
        variant="ghost"
        size="icon"
        aria-label="Clear selection"
        onclick={() => {
          selected.clear();
          focusFirst();
        }}
      >
        <X />
      </Button>
    </div>
  {/if}
  <footer>
    {#if data}
      <div role="status" class="flex gap-3.5 tabular-nums">
        <span>{data.total} {data.total === 1 ? 'issue' : 'issues'}</span>
        <span>{data.points} {data.points === 1 ? 'point' : 'points'}</span>
        <span>{data.done} done</span>
      </div>
      {#if data.pageCount > 1 || data.page > 1}
        <nav aria-label="Issue pages" class="flex items-center gap-1 ml-auto">
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="Previous page"
            disabled={data.page <= 1}
            onclick={() => goToPage(data.page - 1)}
          >
            <ChevronLeft />
          </Button>
          <span>Page {data.page} of {Math.max(1, data.pageCount)}</span>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="Next page"
            disabled={data.page >= data.pageCount}
            onclick={() => goToPage(data.page + 1)}
          >
            <ChevronRight />
          </Button>
        </nav>
      {/if}
    {/if}
    <ListTools
      {options}
      userId={session.me.user.id}
      {params}
      {openShortcuts}
      exportIds={session.me.permissions.includes('csv.export')
        ? active.map((issue) => issue.id)
        : undefined}
    />
  </footer>
</div>
{#if target && data && !panelKey}
  {#key target}
    <IssueActions
      {target}
      {options}
      userId={session.me.user.id}
      canWrite={canWrite && !busy}
      {openIssue}
      {createIssue}
      {close}
      {submit}
      feedback={(message) => {
        duplicate = '';
        feedback = message;
      }}
    />
  {/key}
{/if}

<style>
  footer,
  .message {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    flex: none;
  }
  footer {
    gap: 4px;
    min-height: 34px;
    border-top: 1px solid var(--border);
    padding: 3px 14px;
    font-size: 12px;
    color: var(--muted-foreground);
    white-space: nowrap;
  }
  .message {
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .bulk {
    position: absolute;
    left: 50%;
    bottom: 44px;
    translate: -50% 0;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 5px;
    border-radius: 11px;
    background: var(--popover);
    box-shadow: var(--popup);
    z-index: 9;
    max-width: calc(100% - 24px);
    overflow-x: auto;
    animation: ds-up 0.18s cubic-bezier(0.2, 0.9, 0.3, 1);
  }
  .bulk-count {
    padding: 0 10px;
    font-weight: 500;
    white-space: nowrap;
  }
  .vl {
    width: 1px;
    height: 18px;
    background: var(--border);
    flex: none;
  }
  @container (max-width:620px) {
    .action-label {
      display: none;
    }
    .bulk {
      justify-content: center;
    }
  }
</style>
