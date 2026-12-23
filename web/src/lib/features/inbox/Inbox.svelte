<script lang="ts">
  import { goto } from '$app/navigation';
  import { onDestroy, tick } from 'svelte';
  import { createMutation, createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    Check,
    ChevronLeft,
    ChevronRight,
    CircleDot,
    FileText,
    Mail,
    MailOpen,
    RefreshCw,
    X
  } from '@lucide/svelte';
  import { ApiError, getInbox, readAll, updateInbox, type InboxItem } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import { relativeTime } from '$lib/relative-time';
  import { dated } from '$lib/features/issues/fields';
  import { useSession } from '$lib/state/session';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { description, destination } from './notifications';

  const session = useSession();
  const client = useQueryClient();
  const key = [...session.scope, 'inbox', null];
  let heading = $state<HTMLHeadingElement>();
  let list = $state<HTMLUListElement>();
  let unread = $state(false);
  let cursors = $state<string[]>([]);
  let active = true;
  onDestroy(() => (active = false));

  const inbox = createQuery(() => {
    const before = cursors.at(-1);
    const query = new URLSearchParams({ unread: String(unread), limit: '30' });
    if (before) query.set('before', String(before));
    return {
      queryKey: [...key, 'page', unread, before],
      queryFn: ({ signal }) => getInbox(query, signal),
      // Returning to a filter or cursor must re-check its live targets.
      gcTime: 0
    };
  });
  const data = $derived(inbox.isSuccess ? inbox.data : undefined);
  $effect(() => {
    if (data && !data.items.length && cursors.length) cursors.pop();
  });

  type Change =
    | { action: 'all'; through: string[] }
    | { action: 'read' | 'unread' | 'dismiss' | 'restore'; id: string; open?: string };
  type Attempt = { change: Change; key: string };
  const write = createMutation(() => ({
    gcTime: 0,
    mutationFn: ({ change, key }: Attempt) =>
      change.action === 'all'
        ? readAll({ through: change.through }, key)
        : updateInbox(change.id, { action: change.action }, key)
  }));
  let dismissed = $state('');
  let pending = $state(false);
  let error = $state('');
  let retry = $state.raw<Attempt>();
  const locked = $derived(pending || !!retry);

  async function refresh() {
    await client.cancelQueries({ queryKey: key });
    await client.invalidateQueries({ queryKey: key });
  }

  async function send(change: Change, retryKey = newRetryKey()) {
    if (pending) return;
    pending = true;
    error = '';
    retry = undefined;
    const previous =
      change.action === 'all' ? -1 : (data?.items.findIndex((item) => item.id === change.id) ?? -1);
    try {
      await write.mutateAsync({ change, key: retryKey });
    } catch (cause) {
      error = failure(cause);
      if (retryable(cause)) retry = { change, key: retryKey };
      if (cause instanceof ApiError && [403, 404, 410].includes(cause.status)) {
        if (change.action === 'restore') dismissed = '';
        error = 'This notification is no longer available.';
        await client.resetQueries({ queryKey: key });
      }
      pending = false;
      return;
    }
    if (change.action === 'dismiss') dismissed = change.id;
    if (change.action === 'restore') dismissed = '';
    if (change.action === 'all') cursors = [];
    await refresh();
    pending = false;
    if (!active) return;
    if (change.action !== 'all' && change.open) {
      try {
        await goto(change.open);
      } catch {
        error = 'Marked as read, but could not open the destination. Try opening it again.';
      }
    } else {
      // A dismissal, Undo or read in Unread can remove the focused control.
      await tick();
      if (active && document.activeElement === document.body) {
        const links = list?.querySelectorAll('a');
        const next =
          previous >= 0 && links ? links[Math.min(previous, links.length - 1)] : undefined;
        (next ?? heading)?.focus();
      }
    }
  }

  function open(event: MouseEvent, item: InboxItem) {
    if (event.defaultPrevented || event.button > 1) return;
    if (locked) {
      event.preventDefault();
      return;
    }
    if (item.read) return;
    const native =
      event.button === 1 || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey;
    if (!native) event.preventDefault();
    void send({ action: 'read', id: item.id, open: native ? undefined : destination(item) });
  }

  function filter(value: boolean) {
    if (value === unread) return;
    unread = value;
    cursors = [];
    error = '';
  }

  function turn(next?: string) {
    if (next) cursors.push(next);
    else cursors.pop();
    heading?.focus();
    heading?.scrollIntoView({ block: 'start' });
  }
</script>

<div class="relative min-h-0 flex-1 overflow-auto">
  <div class="mx-auto max-w-[760px] px-5 py-8 wrap-anywhere">
    <header class="mb-5 flex flex-wrap items-end gap-3">
      <div class="flex-[1_1_280px]">
        <h1
          bind:this={heading}
          tabindex="-1"
          class="scroll-mt-5 text-[20px] font-semibold tracking-[-0.02em]"
        >
          Inbox
        </h1>
        {#if data}<p class="mt-[3px] text-muted-foreground" aria-live="polite">
            {data.unread ? data.unread + ' unread' : 'You are all caught up.'}
          </p>{/if}
      </div>
      <div
        class="flex flex-wrap items-center gap-3 @max-[600px]:w-full @max-[600px]:flex-row-reverse @max-[600px]:justify-between"
      >
        <div class="flex items-center gap-1">
          <div role="group" aria-label="Filter notifications" class="inline-flex items-center">
            {#each ['All', 'Unread'] as label}
              <button
                type="button"
                aria-pressed={unread === (label === 'Unread')}
                disabled={locked}
                class="min-h-[28px] rounded-md px-2 text-xs text-muted-foreground hover:bg-hover aria-pressed:bg-hover aria-pressed:font-medium aria-pressed:text-foreground pointer-coarse:min-h-9"
                onclick={() => filter(label === 'Unread')}
              >
                {label}
              </button>
            {/each}
          </div>
          <Button
            variant="ghost"
            size="icon-sm"
            class="text-muted-foreground pointer-coarse:size-9"
            title="Refresh inbox"
            aria-label="Refresh inbox"
            disabled={pending || inbox.isFetching}
            onclick={refresh}
          >
            <RefreshCw />
          </Button>
        </div>
        <Button
          variant="outline"
          disabled={locked || !data?.unread}
          onclick={() => data && send({ action: 'all', through: data.through })}
        >
          <Check />Mark all as read
        </Button>
      </div>
    </header>
    {#if dismissed && data}
      <div class="flex flex-wrap items-center gap-2 mb-3 rounded-lg bg-muted px-3 py-2">
        <span role="status">Notification dismissed.</span>
        <Button
          size="sm"
          variant="outline"
          disabled={locked}
          onclick={() => send({ action: 'restore', id: dismissed })}
        >
          Undo
        </Button>
      </div>
    {/if}
    {#if pending}<p role="status" class="mb-3 text-muted-foreground">Updating inbox…</p>{/if}
    {#if error}
      <div class="mb-3 flex flex-wrap items-center gap-2">
        <p role="alert" class="text-destructive">{error}</p>
        {#if retry}
          <Button
            size="sm"
            variant="outline"
            onclick={() => retry && send(retry.change, retry.key)}
          >
            Retry
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onclick={() => {
              retry = undefined;
              error = '';
              void refresh();
            }}
          >
            Cancel
          </Button>
        {/if}
      </div>
    {/if}
    {#if inbox.isError}
      <p role="alert">
        {failure(inbox.error)}
        <Button size="sm" variant="outline" disabled={inbox.isFetching} onclick={refresh}>
          Retry loading inbox
        </Button>
      </p>
    {:else if inbox.isPending}
      <p role="status" class="text-muted-foreground">Loading inbox…</p>
    {:else if data}
      {#if !data.items.length}
        <p role="status" class="rounded-[9px] p-5 text-center text-muted-foreground shadow-raised">
          {unread ? 'No unread notifications.' : 'No notifications yet.'}
        </p>
      {:else}
        <ul
          aria-label="Notifications"
          bind:this={list}
          class="divide-y divide-border/70 rounded-[9px] shadow-raised"
        >
          {#each data.items as item (item.id)}
            <li
              class="notice relative flex items-start pr-2 first:rounded-t-[9px] last:rounded-b-[9px] hover:bg-hover"
            >
              <a
                href={destination(item)}
                class="flex flex-1 items-start gap-[9px] rounded-lg py-3 pr-1 pl-3.5"
                aria-disabled={locked}
                onclick={(e) => open(e, item)}
                onauxclick={(e) => open(e, item)}
              >
                <Avatar person={item.actor} size={28} />
                <span class="flex-1">
                  <span class={{ 'font-medium': !item.read }}>
                    {#if !item.read}<span class="sr-only">Unread: </span>{/if}
                    {item.actor.name}
                    {description(item.kind)}
                    {item.issueKey ?? item.projectKey + ' Docs'}
                  </span>
                  <time
                    class="text-muted-foreground"
                    datetime={item.createdAt}
                    title={dated(item.createdAt)}
                  >
                    · {relativeTime(item.createdAt)}
                  </time>
                  <span class="mt-1 flex items-start gap-[7px]">
                    <span
                      class="mt-px grid size-4 shrink-0 place-items-center rounded bg-muted text-secondary-foreground"
                    >
                      {#if item.docId}<FileText class="size-[11px]" />{:else}<CircleDot
                          class="size-[11px]"
                        />{/if}
                    </span>
                    <span>{item.title}</span>
                  </span>
                </span>
              </a>
              <div class="flex shrink-0 flex-col items-end pt-[18px]">
                <span
                  class={['mr-1.5 size-[7px] rounded-full', { 'bg-accent-foreground': !item.read }]}
                ></span>
                <div class="row-actions mt-1 flex">
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    class="text-muted-foreground pointer-coarse:size-9"
                    title={item.read ? 'Mark as unread' : 'Mark as read'}
                    aria-label={item.read ? 'Mark as unread' : 'Mark as read'}
                    disabled={locked}
                    onclick={() => send({ action: item.read ? 'unread' : 'read', id: item.id })}
                  >
                    {#if item.read}<Mail />{:else}<MailOpen />{/if}
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    class="text-muted-foreground pointer-coarse:size-9"
                    title="Dismiss"
                    aria-label="Dismiss"
                    disabled={locked}
                    onclick={() => send({ action: 'dismiss', id: item.id })}
                  >
                    <X />
                  </Button>
                </div>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
      {#if cursors.length || data.nextBefore}
        <nav aria-label="Inbox pages" class="mt-4 flex justify-end gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={locked || !cursors.length}
            onclick={() => turn()}
          >
            <ChevronLeft />Newer
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={locked || !data.nextBefore}
            onclick={() => turn(data?.nextBefore)}
          >
            Older<ChevronRight />
          </Button>
        </nav>
      {/if}
    {/if}
  </div>
</div>

<style>
  @media (hover: hover) and (pointer: fine) {
    .notice:not(:hover, :focus-within) .row-actions {
      opacity: 0;
    }
  }
</style>
