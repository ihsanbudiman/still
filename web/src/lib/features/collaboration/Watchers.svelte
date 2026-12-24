<script lang="ts">
  import { untrack } from 'svelte';
  import { Eye } from '@lucide/svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getWatchers, setWatching, type IssueWatchers } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { useWrite } from '../issues/write';
  import ReadError from './ReadError.svelte';

  let {
    projectId,
    issueId,
    refresh
  }: { projectId: string; issueId: string; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const watchers = createQuery(() => ({
    queryKey: [...session.scope, 'watchers', projectId, issueId],
    queryFn: ({ signal }) => getWatchers(issueId, signal)
  }));
  const { draft, save } = untrack(() =>
    useWrite<never, IssueWatchers>(projectId, issueId, 'watch')
  );
  const data = $derived(watchers.isError && !retryable(watchers.error) ? undefined : watchers.data);
  let refreshing = $state(false);
  async function toggle() {
    if (!data || draft.pending || refreshing) return;
    const input = { watching: !data.watching };
    if (await save(input, (key) => setWatching(issueId, input, key))) {
      refreshing = true;
      try {
        await refresh();
      } finally {
        refreshing = false;
      }
    }
  }
</script>

{#if data}
  <button
    type="button"
    class={['watchers', { watching: data.watching }]}
    title={data.watching ? 'Unwatch' : 'Watch'}
    aria-label={`${data.watching ? 'Unwatch' : 'Watch'}, ${data.count} watching`}
    disabled={draft.pending || refreshing}
    onclick={toggle}
  >
    <Eye />
    <span>{data.count}</span>
  </button>
{/if}
{#if watchers.isError || draft.error}
  <div class="watch-error order-last basis-full">
    {#if watchers.isError}
      <ReadError error={watchers.error} retry={() => watchers.refetch()} />
    {/if}
    {#if draft.error}
      <p role="alert">
        {failure(draft.error)}
        <button type="button" class="underline" onclick={() => draft.reset()}>Dismiss</button>
      </p>
    {/if}
  </div>
{/if}

<style>
  .watchers {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 5px;
    height: 30px;
    padding: 0 7px;
    color: var(--secondary-foreground);
    border-radius: 7px;
    font-weight: 500;
    transition: background 0.12s;
  }
  .watchers:hover {
    background: var(--hover-strong);
  }
  .watchers.watching {
    color: var(--accent-foreground);
    background: var(--accent);
  }
  .watchers.watching:hover {
    background: color-mix(in oklab, var(--accent), var(--accent-foreground) 8%);
  }
  .watchers :global(svg) {
    width: 15px;
    height: 15px;
  }
</style>
