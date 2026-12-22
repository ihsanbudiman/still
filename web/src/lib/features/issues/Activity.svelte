<script lang="ts">
  import { tick } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { ArrowDown, ArrowUp, ChevronLeft, ChevronRight } from '@lucide/svelte';
  import { getComments, getHistory } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import RichDraft from './RichDraft.svelte';
  import { dated } from './fields';

  let {
    projectId,
    issueId,
    refresh
  }: { projectId: string; issueId: string; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const tabs = ['All', 'Comments', 'History'] as const;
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
    'comment.delete': 'deleted a comment'
  };
  let tab = $state<(typeof tabs)[number]>('All');
  let commentPage = $state(1);
  let historyPage = $state(1);
  let direction = $state<'asc' | 'desc'>('desc');
  const params = (page: number, order: string) =>
    new URLSearchParams({ page: String(page), direction: order, limit: '10' });
  const comments = createQuery(() => {
    const query = params(commentPage, direction);
    return {
      queryKey: [...session.scope, 'comments', projectId, issueId, query.toString()],
      queryFn: ({ signal }) => getComments(issueId, query, signal),
      enabled: tab !== 'History'
    };
  });
  const history = createQuery(() => {
    const query = params(historyPage, direction);
    return {
      queryKey: [...session.scope, 'history', projectId, issueId, query.toString()],
      queryFn: ({ signal }) => getHistory(issueId, query, signal),
      enabled: tab !== 'Comments'
    };
  });
  $effect(() => {
    if (comments.data && commentPage > Math.max(1, comments.data.pageCount))
      commentPage = Math.max(1, comments.data.pageCount);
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
      target.closest('input,textarea,select,[role="menu"],[role="combobox"]') ||
      target.closest('[role="dialog"]') !== group.closest('[role="dialog"]')
    )
      return;
    event.preventDefault();
    if (tab === 'History') tab = 'Comments';
    await tick();
    try {
      await import('./Tiptap.svelte');
      await tick();
    } catch {
      // Document displays its own loading error.
      return;
    }
    const composer = document
      .getElementById(id + '-stream')
      ?.querySelector<HTMLElement>('[role="textbox"][aria-label="Comment"]');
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

{#snippet pager(name: string, page: number, total: number, go: (page: number) => void)}
  {#if total > 1}
    <div class="flex justify-end items-center gap-2">
      <Button
        variant="outline"
        size="icon-sm"
        aria-label={'Previous ' + name}
        disabled={page <= 1}
        onclick={() => go(page - 1)}
      >
        <ChevronLeft />
      </Button>
      <span class="text-muted-foreground">{page} / {total}</span>
      <Button
        variant="outline"
        size="icon-sm"
        aria-label={'Next ' + name}
        disabled={page >= total}
        onclick={() => go(page + 1)}
      >
        <ChevronRight />
      </Button>
    </div>
  {/if}
{/snippet}

<div class="mt-6 flex flex-wrap items-center justify-between gap-2 mb-2">
  <div
    role="tablist"
    aria-label="Activity"
    class="inline-flex bg-muted rounded-lg p-0.5"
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
      </button>
    {/each}
  </div>
  <Button
    variant="ghost"
    size="sm"
    onclick={() => {
      direction = direction === 'desc' ? 'asc' : 'desc';
      commentPage = historyPage = 1;
    }}
  >
    {#if direction === 'desc'}<ArrowDown />Newest first{:else}<ArrowUp />Oldest first{/if}
  </Button>
</div>
<div role="tabpanel" id={id + '-stream'} aria-labelledby={id + tab}>
  {#if tab !== 'History'}
    {#if session.me.permissions.includes('comment.write')}
      <div class="my-3">
        <RichDraft
          {projectId}
          {issueId}
          {refresh}
          posted={() => {
            direction = 'desc';
            commentPage = 1;
          }}
        />
      </div>
    {/if}
    {#if comments.isError}
      <p role="alert">
        {failure(comments.error)}
        <Button size="sm" variant="outline" onclick={() => comments.refetch()}>Retry</Button>
      </p>
    {/if}
    {#if comments.isPending}
      <p role="status">Loading comments…</p>
    {:else if comments.data && (!comments.isError || retryable(comments.error))}
      <h4 class="font-medium text-muted-foreground">Comments ({comments.data.total})</h4>
      {#each comments.data.items as comment (comment.id)}
        <div class="flex items-start gap-2 py-2">
          <Avatar person={comment.author} />
          <div class="grow">
            <div class="flex items-baseline gap-x-2 flex-wrap mb-1">
              <b class="font-medium">{comment.author.name}</b>
              <time datetime={comment.createdAt} class="text-xs text-muted-foreground">
                {dated(comment.createdAt)}{comment.editedAt ? ' · Edited' : ''}
              </time>
            </div>
            <RichDraft {projectId} {issueId} {refresh} {comment} />
          </div>
        </div>
      {:else}<p class="text-muted-foreground mt-1">No comments yet.</p>{/each}
      {@render pager(
        'comments',
        commentPage,
        comments.data.pageCount,
        (page) => (commentPage = page)
      )}
    {/if}
  {/if}
  {#if tab !== 'Comments'}
    {#if history.isError}
      <p role="alert">
        {failure(history.error)}
        <Button size="sm" variant="outline" onclick={() => history.refetch()}>Retry</Button>
      </p>
    {/if}
    {#if history.isPending}<p role="status">Loading history…</p>
    {:else if history.data && (!history.isError || retryable(history.error))}
      <h4 class="font-medium text-muted-foreground mt-4">History ({history.data.total})</h4>
      {#each history.data.items as entry (entry.id)}
        <div class="flex items-start gap-2 py-2 text-muted-foreground">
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
      {@render pager(
        'history',
        historyPage,
        history.data.pageCount,
        (page) => (historyPage = page)
      )}
    {/if}
  {/if}
</div>
