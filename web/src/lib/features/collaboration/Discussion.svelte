<script lang="ts">
  import { untrack } from 'svelte';
  import { Portal } from 'bits-ui';
  import Avatar from '$lib/components/Avatar.svelte';
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { ArrowDown, ArrowUp } from '@lucide/svelte';
  import { ApiError, getComments, getDocComments, type IssueComment } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RichDraft from '../issues/RichDraft.svelte';
  import { pageParams, reveal, type DiscussionProps } from './discussion';
  import Thread from './Thread.svelte';
  import ReadError from './ReadError.svelte';
  import Pager from './Pager.svelte';

  let {
    options,
    target,
    refresh,
    issueKey,
    activeComment,
    footer,
    onPosting,
    count = $bindable(0),
    selectComment,
    onThreads,
    direction = $bindable('desc')
  }: DiscussionProps & {
    activeComment?: string;
    footer?: HTMLElement;
    onPosting?: () => void;
    count?: number;
    onThreads?: (items: IssueComment[]) => void;
    direction?: 'asc' | 'desc';
  } = $props();
  const session = useSession();
  const doc = $derived(target.kind === 'doc');
  const linked = $derived(page.url.searchParams.get('comment')?.toLowerCase());
  const linkedRoot = $derived(page.url.searchParams.get('root')?.toLowerCase());
  const requested = $derived(activeComment ?? linked);
  const targetId = $derived(target.id);
  // Explicit paging/sorting takes precedence until a new navigation or highlight selection.
  let cursor = $derived({
    id: targetId,
    direction,
    page: 1,
    around: requested,
    root: requested === linked ? linkedRoot : undefined
  });
  function go(number: number) {
    cursor = { id: target.id, direction, page: number, around: undefined, root: undefined };
  }
  const comments = createQuery(() => {
    const { id, around, root } = cursor;
    const params = pageParams(cursor.page, around);
    params.set('direction', direction);
    const read = doc ? getDocComments : getComments;
    return {
      queryKey: [
        ...session.scope,
        doc ? 'docComments' : 'comments',
        options.project.id,
        id,
        params.toString(),
        root
      ],
      queryFn: async ({ signal }) => {
        const result = await read(id, params, signal);
        // A bare ?comment= may refer to a reply. The same ranked query with
        // a one-item window identifies its root without probing other threads.
        let focusRoot = around;
        if (around && !result.items.some((c) => c.id === around)) {
          focusRoot = root;
          if (!focusRoot) {
            const one = new URLSearchParams(params);
            one.set('limit', '1');
            focusRoot = (await read(id, one, signal)).items[0]?.id;
          }
        }
        return { ...result, focusRoot };
      }
    };
  });
  const data = $derived(comments.isError && !retryable(comments.error) ? undefined : comments.data);
  const denied = $derived(
    comments.error instanceof ApiError && [401, 403, 404].includes(comments.error.status)
  );
  const unavailable = $derived(
    cursor.around &&
      ((comments.error instanceof ApiError && [400, 404, 422].includes(comments.error.status)) ||
        (data && !data.items.some((c) => c.id === data.focusRoot)))
  );
  $effect(() => {
    if (data && !cursor.around && data.page > Math.max(1, data.pageCount))
      go(Math.max(1, data.pageCount));
  });
  $effect(() => {
    count = data?.total ?? 0;
    const items = data?.items;
    untrack(() => onThreads?.(items ?? []));
  });
</script>

{#snippet composer()}
  {#key target.kind + target.id}
    <RichDraft
      {options}
      {target}
      {refresh}
      posting={() => {
        if (!onPosting) return;
        direction = 'desc';
        go(1);
        onPosting();
      }}
      posted={(comment) => {
        if (onPosting || (comment.docId ?? comment.issueId) !== target.id) return;
        direction = 'desc';
        go(1);
      }}
    />
  {/key}
{/snippet}

<div class="min-w-0 wrap-anywhere">
  {#if unavailable}
    <div role="alert" tabindex="-1" {@attach reveal}>
      This comment is unavailable.
      <Button size="sm" variant="outline" onclick={() => go(1)}>Show all comments</Button>
    </div>
  {:else if comments.isError}
    <ReadError error={comments.error} retry={() => comments.refetch()} />
  {/if}
  {#if comments.isPending}
    <p role="status">Loading comments…</p>
  {:else if data && !unavailable}
    <div class="flex items-center flex-wrap justify-between gap-1">
      <h4 class={doc ? 'font-medium text-muted-foreground' : 'sr-only'}>Comments ({data.total})</h4>
      {#if doc}
        <Button
          variant="ghost"
          size="sm"
          onclick={() => {
            direction = direction === 'desc' ? 'asc' : 'desc';
            go(1);
          }}
        >
          {#if direction === 'desc'}<ArrowDown />Newest first{:else}<ArrowUp />Oldest first{/if}
        </Button>
      {/if}
    </div>
    {#each data.items as root (root.id)}
      <Thread
        {root}
        {options}
        {target}
        {issueKey}
        {selectComment}
        {refresh}
        active={data.focusRoot === root.id ? cursor.around : undefined}
      />
    {:else}
      <p class="text-muted-foreground mt-1">No comments yet.</p>
    {/each}
    <Pager name="comments" page={data.page} total={data.pageCount} {go} />
  {/if}
  {#if !denied && session.me.permissions.includes('comment.write')}
    {#snippet input()}
      <div class="mt-[7px] flex"><Avatar person={session.me.user} /></div>
      <div class="grow">{@render composer()}</div>
    {/snippet}
    {#if doc}
      <div class="flex items-start gap-2.5 mt-4">{@render input()}</div>
    {:else if footer}
      <Portal to={footer}><div class="composer">{@render input()}</div></Portal>
    {/if}
  {/if}
</div>

<style>
  .composer {
    display: flex;
    gap: 9px;
    align-items: flex-start;
    padding: 10px 12px;
    border-top: 1px solid var(--border);
  }
  @container issue (min-width:780px) {
    .composer {
      padding: 12px 36px;
      padding-inline-end: 414px;
    }
  }
</style>
