<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { page as route } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { ArrowDown, ArrowUp } from '@lucide/svelte';
  import { getHistory, type IssueOptions } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import Discussion from '../collaboration/Discussion.svelte';
  import Time from '../collaboration/Time.svelte';
  import Pager from '../collaboration/Pager.svelte';
  import { dated } from './fields';

  let {
    options,
    issueKey,
    issueId,
    footer,
    timeCell,
    refresh
  }: {
    options: IssueOptions;
    issueKey: string;
    issueId: string;
    footer?: HTMLElement;
    timeCell?: HTMLElement;
    refresh: () => Promise<void>;
  } = $props();
  const session = useSession();
  const projectId = $derived(options.project.id);
  const tabs = ['All', 'Comments', 'History', 'Time'] as const;
  const actions: Record<string, string> = {
    create: 'created this issue',
    edit: 'updated this issue',
    move: 'moved this issue',
    plan: 'replanned this issue',
    'sprint.complete': 'carried this issue over',
    'sprint.delete': 'returned this issue to the backlog',
    'workflow.reassign': 'moved this issue after a column was deleted',
    'workflow.recategorize': 'changed the status category',
    body: 'updated the description',
    duplicate: 'duplicated this issue',
    delete: 'deleted this issue',
    restore: 'restored this issue',
    'comment.create': 'added a comment',
    'comment.edit': 'edited a comment',
    'comment.delete': 'deleted a comment',
    'worklog.create': 'logged time',
    'worklog.edit': 'edited a time entry',
    'worklog.delete': 'removed a time entry',
    'estimate.set': 'updated the time estimate',
    'link.create': 'added a link',
    'link.delete': 'removed a link'
  };
  let tab = $state<(typeof tabs)[number]>('Comments');
  $effect(() => {
    if (route.url.searchParams.has('comment') && untrack(() => tab === 'History' || tab === 'Time'))
      tab = 'Comments';
  });
  let commentCount = $state(0);
  let historyPage = $state(1);
  let direction = $state<'asc' | 'desc'>('desc');
  const params = (page: number, order: string) =>
    new URLSearchParams({ page: String(page), direction: order, limit: '10' });
  const history = createQuery(() => {
    const query = params(historyPage, direction);
    return {
      queryKey: [...session.scope, 'history', projectId, issueId, query.toString()],
      queryFn: ({ signal }) => getHistory(issueId, query, signal),
      enabled: tab === 'All' || tab === 'History'
    };
  });
  $effect(() => {
    if (history.data && historyPage > Math.max(1, history.data.pageCount))
      historyPage = Math.max(1, history.data.pageCount);
  });
  const id = $props.id();
  let group: HTMLDivElement;
  function switchTab(e: KeyboardEvent, index: number) {
    if (e.isComposing) return;
    let next;
    if (e.key === 'ArrowRight') next = (index + 1) % tabs.length;
    else if (e.key === 'ArrowLeft') next = (index + tabs.length - 1) % tabs.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = tabs.length - 1;
    else return;
    e.preventDefault();
    tab = tabs[next];
    group.querySelectorAll('button')[next].focus();
  }

  async function commentShortcut(event: KeyboardEvent) {
    if (
      !session.verified ||
      event.key.toLowerCase() !== 'm' ||
      event.repeat ||
      event.defaultPrevented ||
      event.isComposing ||
      event.ctrlKey ||
      event.metaKey ||
      event.altKey ||
      !session.me.permissions.includes('comment.write') ||
      !group
    )
      return;
    const target = event.target;
    if (
      !(target instanceof HTMLElement) ||
      target.isContentEditable ||
      target.closest('input,textarea,select,[role="menu"],[role="combobox"],[data-rich-editor]') ||
      target.closest('[role="dialog"]') !== group.closest('[role="dialog"]')
    )
      return;
    event.preventDefault();
    if (tab === 'History' || tab === 'Time') tab = 'Comments';
    await tick();
    try {
      await import('./Tiptap.svelte');
      await tick();
    } catch {
      // Document displays its own loading error.
      return;
    }
    const composer = footer?.querySelector<HTMLElement>('[role="textbox"][aria-label="Comment"]');
    if (
      composer?.isContentEditable &&
      (document.activeElement === target || document.activeElement === document.body)
    ) {
      composer.focus();
      composer.scrollIntoView({ block: 'nearest' });
    }
  }
</script>

<svelte:window onkeydown={commentShortcut} />

<div class="mt-[26px] flex flex-wrap items-center justify-between gap-2 mb-2">
  <div
    role="tablist"
    aria-label="Activity"
    class="inline-flex bg-muted rounded-lg p-0.5 font-medium"
    bind:this={group}
  >
    {#each tabs as item, index}
      <button
        type="button"
        role="tab"
        aria-selected={tab === item}
        tabindex={tab === item ? 0 : -1}
        id={id + item}
        aria-controls={id + '-stream'}
        onclick={() => (tab = item)}
        onkeydown={(e) => switchTab(e, index)}
        class="rounded-md py-1 px-2 text-muted-foreground aria-selected:text-foreground aria-selected:bg-card aria-selected:shadow-raised"
      >
        {item}
        {#if item === 'Comments' && commentCount}
          <span aria-hidden="true" class="tabular-nums">{commentCount}</span>
        {/if}
      </button>
    {/each}
  </div>
  {#if tab !== 'Time'}
    <Button
      variant="ghost"
      size="sm"
      onclick={() => {
        direction = direction === 'desc' ? 'asc' : 'desc';
        historyPage = 1;
      }}
    >
      {#if direction === 'desc'}<ArrowDown />Newest first{:else}<ArrowUp />Oldest first{/if}
    </Button>
  {/if}
</div>
<div role="tabpanel" id={id + '-stream'} aria-labelledby={id + tab}>
  <!-- Keep the footer composer and property summary mounted across tab changes. -->
  <div hidden={tab !== 'All' && tab !== 'Comments'}>
    <Discussion
      {options}
      {issueKey}
      {footer}
      bind:count={commentCount}
      onPosting={async () => {
        if (tab === 'History' || tab === 'Time') tab = 'Comments';
        await tick();
        group?.scrollIntoView({ block: 'nearest' });
      }}
      target={{ kind: 'issue', id: issueId }}
      {refresh}
      bind:direction
    />
  </div>
  <div hidden={tab !== 'All' && tab !== 'Time'}>
    <Time
      {issueKey}
      {projectId}
      {issueId}
      {refresh}
      {timeCell}
      showTime={() => (tab = 'Time')}
      compact={tab === 'All'}
    />
  </div>
  {#if tab === 'All' || tab === 'History'}
    {#if history.isError}
      <p role="alert">
        {failure(history.error)}
        <Button size="sm" variant="outline" onclick={() => history.refetch()}>Retry</Button>
      </p>
    {/if}
    {#if history.isPending}<p role="status">Loading history…</p>
    {:else if history.data && (!history.isError || retryable(history.error))}
      <h4 class="sr-only">History ({history.data.total})</h4>
      {#each history.data.items as entry (entry.id)}
        <div class="flex items-start gap-2.5 py-1.5 text-muted-foreground">
          <Avatar person={entry.actor} />
          <div class="grow">
            <div class="flex flex-wrap items-baseline gap-x-2">
              <b class="font-medium text-foreground">{entry.actor.name}</b>
              <span class="grow">
                {actions[entry.action] ?? entry.action.replace(/[._]/g, ' ')}
              </span>
              <time datetime={entry.createdAt} class="text-xs">{dated(entry.createdAt)}</time>
            </div>
            {#each entry.changes as change}
              <div class="mt-1 whitespace-pre-wrap">
                {change.field}: {change.before ?? 'None'} →
                <span class="text-foreground">{change.after ?? 'None'}</span>
              </div>
            {/each}
          </div>
        </div>
      {:else}<p class="text-muted-foreground mt-1">No history yet.</p>{/each}
      <Pager
        name="history"
        page={historyPage}
        total={history.data.pageCount}
        go={(page) => (historyPage = page)}
      />
    {/if}
  {/if}
</div>
