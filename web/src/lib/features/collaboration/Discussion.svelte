<script lang="ts">
  import { untrack } from 'svelte';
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
    selectComment,
    onThreads,
    direction = $bindable('desc')
  }: DiscussionProps & {
    activeComment?: string;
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
    const items = data?.items;
    untrack(() => onThreads?.(items ?? []));
  });
</script>

<div class="min-w-0 wrap-anywhere">
  {#if !denied && session.me.permissions.includes('comment.write')}
    <div class="my-3">
      {#key target.kind + target.id}
        <RichDraft
          {options}
          {target}
          {refresh}
          posted={(comment) => {
            if ((comment.docId ?? comment.issueId) !== target.id) return;
            direction = 'desc';
            go(1);
          }}
        />
      {/key}
    </div>
  {/if}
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
      <h4 class="font-medium text-muted-foreground">Comments ({data.total})</h4>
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
</div>
