<script lang="ts">
  import { untrack } from 'svelte';
  import { Link2, SmilePlus } from '@lucide/svelte';
  import { setReaction, setResolution, type BatchResult, type IssueComment } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import RichDraft from '../issues/RichDraft.svelte';
  import { useWrite } from '../issues/write';
  import { dated } from '../issues/fields';
  import { commentPath, reveal, type DiscussionProps } from './discussion';

  let {
    options,
    target,
    refresh,
    issueKey,
    comment,
    active,
    revealActive = reveal,
    reply,
    selectComment
  }: DiscussionProps & {
    comment: IssueComment;
    active: boolean;
    revealActive?: (node: HTMLElement) => void;
    reply?: () => void;
  } = $props();
  const session = useSession();
  const writable = $derived(session.me.permissions.includes('comment.write'));
  const canResolve = $derived(
    comment.author.id === session.me.user.id || session.me.permissions.includes('doc.write')
  );
  const anchor = $derived(comment.anchor);
  const placed = $derived(anchor?.currentStart !== undefined && anchor.currentEnd !== undefined);
  const { draft, save } = untrack(() =>
    useWrite<never, BatchResult>(
      options.project.id,
      target.kind === 'issue' ? target.id : 'doc:' + target.id,
      'comment-action',
      comment.id
    )
  );
  const emojis = ['👍', '❤️', '🎉', '😄', '👀', '🚀'];
  let choosing = $state(false);
  let copyStatus = $state('');
  let refreshing = $state(false);
  const busy = $derived(draft.pending || refreshing);

  async function change(emoji?: string) {
    if (busy || (comment.deleted && emoji)) return;
    const { id } = comment;
    let result;
    if (emoji && writable) {
      const input = {
        emoji,
        active: !comment.reactions?.find((item) => item.emoji === emoji)?.mine
      };
      result = await save(input, (key) => setReaction(id, input, key));
      if (result) choosing = false;
    } else if (anchor && canResolve) {
      const input = { expected: anchor.resolved, resolved: !anchor.resolved };
      result = await save(input, (key) => setResolution(id, input, key));
    }
    if (result || draft.conflict) {
      refreshing = true;
      try {
        await refresh();
      } finally {
        refreshing = false;
      }
    }
  }

  async function copy() {
    const path = target.kind === 'doc' ? '/docs/' + target.id : '/issue/' + issueKey;
    try {
      await navigator.clipboard.writeText(location.origin + commentPath(path, comment));
      copyStatus = 'Link copied.';
    } catch {
      copyStatus = 'Could not copy the link. Check clipboard permissions.';
    }
  }
</script>

<div
  id={'comment-' + comment.id}
  class={['flex items-start gap-2 py-2 rounded-md scroll-my-4', active && 'bg-muted']}
  tabindex="-1"
  role="group"
  aria-label={comment.deleted
    ? 'Deleted comment'
    : (comment.parentId ? 'Reply by ' : 'Comment by ') + comment.author.name}
  {@attach active ? revealActive : undefined}
>
  {#if !comment.deleted}<Avatar person={comment.author} size={comment.parentId ? 20 : 28} />{/if}
  <div class="grow min-w-0">
    {#if comment.deleted}
      <p class="italic text-muted-foreground">Comment deleted.</p>
    {:else}
      <div class="flex items-baseline gap-x-2 flex-wrap mb-1">
        <b class="font-medium">{comment.author.name}</b>
        <time datetime={comment.createdAt} class="text-xs text-muted-foreground">
          {dated(comment.createdAt)}{comment.editedAt ? ' · Edited' : ''}
        </time>
      </div>
    {/if}
    {#if anchor}
      <div class="border-s-2 border-amber ps-2 mb-2">
        <blockquote class="whitespace-pre-wrap line-clamp-3" title={anchor.quote}>
          {anchor.quote}
        </blockquote>
        <div class="flex flex-wrap items-center gap-1 text-xs">
          {#if placed && selectComment}
            <Button variant="ghost" size="sm" onclick={() => selectComment?.(comment.id)}>
              Show passage
            </Button>
          {:else if !placed}
            <span class="text-muted-foreground">Unplaced ·</span>
          {/if}
          <span class="text-muted-foreground">
            {anchor.resolved ? 'Resolved' : 'Open'}{anchor.resolvedBy
              ? ' by ' + anchor.resolvedBy.name
              : ''}
          </span>
          {#if canResolve}
            <Button variant="outline" size="sm" disabled={busy} onclick={() => change()}>
              {anchor.resolved ? 'Reopen thread' : 'Resolve thread'}
            </Button>
          {/if}
        </div>
      </div>
    {/if}
    {#if !comment.deleted}
      <RichDraft {options} {target} {refresh} {comment}>
        {#snippet actions()}
          {#each comment.reactions ?? [] as reaction (reaction.emoji)}
            <button
              type="button"
              class="ds-reaction disabled:pointer-events-none disabled:opacity-45"
              aria-pressed={reaction.mine}
              disabled={busy || !writable}
              onclick={() => change(reaction.emoji)}
            >
              {reaction.emoji}
              {reaction.count}
            </button>
          {/each}
          {#if writable}
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label="Add reaction"
              title="Add reaction"
              aria-expanded={choosing}
              onclick={() => (choosing = !choosing)}
            >
              <SmilePlus />
            </Button>
            {#if choosing}
              <div
                role="group"
                aria-label="Reactions"
                class="inline-flex flex-wrap gap-px rounded-md border"
              >
                {#each emojis as emoji}
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label={emoji}
                    disabled={busy}
                    aria-pressed={!!comment.reactions?.some(
                      (item) => item.emoji === emoji && item.mine
                    )}
                    onclick={() => change(emoji)}
                  >
                    {emoji}
                  </Button>
                {/each}
              </div>
            {/if}
            {#if reply}<Button size="sm" variant="ghost" onclick={reply}>Reply</Button>{/if}
          {/if}
          {#if issueKey || target.kind === 'doc'}
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label="Copy link"
              title="Copy link"
              onclick={copy}
            >
              <Link2 />
            </Button>
          {/if}
        {/snippet}
      </RichDraft>
      {#if copyStatus}<p class="text-muted-foreground" role="status">{copyStatus}</p>{/if}
    {/if}
    {#if draft.error}
      <p role="alert">
        {failure(draft.error)}
        <Button size="sm" variant="ghost" onclick={() => draft.reset()}>Dismiss</Button>
      </p>
    {/if}
  </div>
</div>
