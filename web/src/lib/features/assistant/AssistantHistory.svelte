<script lang="ts">
  import { createInfiniteQuery, useQueryClient } from '@tanstack/svelte-query';
  import { ArrowLeft } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { deleteConversation, listConversations } from './api';
  import type { ConversationPage } from './types';
  import HistoryRow from './HistoryRow.svelte';

  let {
    onOpen,
    onDeleted,
    onBack
  }: {
    onOpen: (id: string) => void;
    onDeleted: (id: string) => void;
    onBack: () => void;
  } = $props();

  const session = useSession();
  const client = useQueryClient();
  const conversationsKey = [...session.scope, 'assistant', 'conversations'];
  const query = createInfiniteQuery(() => ({
    queryKey: conversationsKey,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => listConversations(pageParam, 20, signal),
    getNextPageParam: (last: ConversationPage) => last.nextBefore
  }));
  const items = $derived(query.data?.pages.flatMap((page) => page.items) ?? []);
  let confirming = $state<string | undefined>(undefined);
  let pending = $state(false);
  let error = $state('');
  let failed = $state<{ id: string; key: string } | undefined>(undefined);

  async function remove(id: string, key = newRetryKey()) {
    if (pending) return;
    pending = true;
    error = '';
    failed = undefined;
    try {
      await deleteConversation(id, key);
    } catch (cause) {
      error = failure(cause);
      if (retryable(cause)) failed = { id, key };
      pending = false;
      return;
    }
    pending = false;
    confirming = undefined;
    onDeleted(id);
    await client.invalidateQueries({ queryKey: conversationsKey });
  }
</script>

<section class="history" aria-label="Conversation history">
  <div class="history-head">
    <Button variant="ghost" size="sm" class="history-back" onclick={onBack}>
      <ArrowLeft /><span>Back to conversation</span>
    </Button>
  </div>
  {#if error}
    <p role="alert" class="history-error">
      {error}
      {#if failed}
        <button
          type="button"
          class="ds-text-button"
          onclick={() => remove(failed!.id, failed!.key)}
        >
          Retry
        </button>
      {/if}
    </p>
  {/if}
  {#if query.isPending}
    <p role="status" class="history-state">Loading conversations…</p>
  {:else if query.isError && !items.length}
    <div role="alert" class="history-state">
      <p>{failure(query.error)}</p>
      <Button variant="outline" size="sm" onclick={() => void query.refetch()}>Retry</Button>
    </div>
  {:else if !items.length}
    <p class="history-state">No conversations yet.</p>
  {:else}
    <ul class="history-list">
      {#each items as item (item.id)}
        <HistoryRow
          {item}
          {pending}
          confirming={confirming === item.id}
          open={() => {
            onOpen(item.id);
            onBack();
          }}
          confirm={() => (confirming = item.id)}
          cancel={() => (confirming = undefined)}
          remove={() => void remove(item.id)}
        />
      {/each}
    </ul>
    {#if query.isError}
      <p role="alert" class="history-error">
        {failure(query.error)}
        <button type="button" class="ds-text-button" onclick={() => void query.refetch()}>
          Retry
        </button>
      </p>
    {/if}
    {#if query.hasNextPage}
      <div class="history-more">
        <Button
          variant="outline"
          size="sm"
          disabled={query.isFetchingNextPage}
          onclick={() => void query.fetchNextPage()}
        >
          {query.isFetchingNextPage ? 'Loading…' : 'Load more'}
        </Button>
      </div>
    {/if}
  {/if}
</section>

<style>
  .history {
    display: flex;
    flex: 1;
    flex-direction: column;
    overflow: auto;
    padding: 8px var(--assistant-inset) 16px;
  }
  .history-head {
    display: flex;
    margin-bottom: 4px;
  }
  .history-head :global(.history-back) {
    margin-left: -8px;
    color: var(--muted-foreground);
    line-height: 18px;
  }
  .history-head :global(.history-back svg) {
    display: block;
    width: 14px;
    height: 14px;
  }
  .history-state {
    display: grid;
    justify-items: start;
    gap: 8px;
    color: var(--muted-foreground);
    line-height: 34px;
  }
  .history-state > p {
    line-height: 20px;
  }
  .history-error {
    margin-block: 4px 8px;
    color: var(--destructive);
    line-height: 20px;
  }
  .history-more {
    padding-top: 8px;
  }
</style>
