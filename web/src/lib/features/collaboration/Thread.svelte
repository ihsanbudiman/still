<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { ApiError, getReplies, type IssueComment } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import RichDraft from '../issues/RichDraft.svelte';
  import { draftFor } from '../issues/drafts';
  import { pageParams, reveal, type DiscussionProps } from './discussion';
  import Comment from './Comment.svelte';
  import Pager from './Pager.svelte';
  import ReadError from './ReadError.svelte';

  let {
    options,
    target,
    refresh,
    issueKey,
    root,
    active,
    selectComment
  }: DiscussionProps & {
    root: IssueComment;
    active?: string;
  } = $props();
  const session = useSession();
  const replyDraft = untrack(() =>
    draftFor(
      session.scope,
      options.project.id,
      target.kind === 'issue' ? target.id : 'doc:' + target.id,
      'reply',
      root.id
    )
  );
  const count = $derived(root.replyCount ?? 0);
  const rootId = $derived(root.id);
  const deleted = $derived(root.deleted);
  let around = $derived(active && active !== rootId ? active : undefined);
  let expanded = $derived(!!around || !!deleted || untrack(() => !!replyDraft.value));
  let replying = $state(untrack(() => !!replyDraft.value));
  let composer = $state<HTMLDivElement>();
  let page = $state(1);
  const replies = createQuery(() => {
    const params = pageParams(page, around);
    const id = root.id;
    return {
      queryKey: [...session.scope, 'replies', options.project.id, id, params.toString()],
      queryFn: ({ signal }) => getReplies(id, params, signal),
      enabled: expanded && (count > 0 || !!around)
    };
  });
  const data = $derived(replies.isError && !retryable(replies.error) ? undefined : replies.data);
  $effect(() => {
    if (data && !around && page > Math.max(1, data.pageCount)) page = Math.max(1, data.pageCount);
  });
  async function reply() {
    expanded = true;
    replying = true;
    await tick();
    composer?.querySelector<HTMLElement>('[role="textbox"]')?.focus();
  }
  function go(n: number) {
    page = n;
    around = undefined;
    expanded = true;
  }
</script>

<Comment
  {options}
  {target}
  {issueKey}
  {refresh}
  {selectComment}
  comment={root}
  active={active === root.id}
  reply={root.deleted ? undefined : reply}
/>
{#if count || around || replying}
  <div class="ms-3 ps-3 border-s sm:ms-6">
    {#if count}
      <Button
        size="sm"
        variant="ghost"
        aria-expanded={expanded}
        onclick={() => (expanded = !expanded)}
      >
        {expanded ? 'Hide' : 'Show'}
        {count}
        {count === 1 ? 'reply' : 'replies'}
      </Button>
    {/if}
    {#if expanded && (count || around)}
      {#if around && replies.error instanceof ApiError && [400, 404, 422].includes(replies.error.status)}
        <div role="alert" tabindex="-1" {@attach reveal}>
          This reply is unavailable.
          <Button size="sm" variant="outline" onclick={() => go(1)}>Show replies</Button>
        </div>
      {:else if replies.isError}
        <ReadError error={replies.error} retry={() => replies.refetch()} />
      {/if}
      {#if replies.isPending}
        <p role="status">Loading replies…</p>
      {:else if data}
        {#each data.items as comment (comment.id)}
          <Comment
            {options}
            {target}
            {issueKey}
            {refresh}
            {comment}
            active={around === comment.id}
            reply={root.deleted ? undefined : reply}
          />
        {/each}
        <Pager name="replies" page={data.page} total={data.pageCount} {go} />
      {/if}
    {/if}
    {#if replying && !root.deleted && session.me.permissions.includes('comment.write')}
      <div class="py-2" bind:this={composer}>
        <RichDraft
          {options}
          {target}
          {refresh}
          parentId={root.id}
          cancelled={() => (replying = false)}
          posted={(comment) => {
            replying = false;
            around = comment.id;
            expanded = true;
          }}
        />
      </div>
    {/if}
  </div>
{/if}
