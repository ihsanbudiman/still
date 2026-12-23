<script lang="ts">
  import { untrack } from 'svelte';
  import { Eye } from '@lucide/svelte';
  import { Popover } from 'bits-ui';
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
  <div class={['watchers', { watching: data.watching }]}>
    <button
      type="button"
      title={data.watching ? 'Unwatch' : 'Watch'}
      aria-label={data.watching ? 'Unwatch' : 'Watch'}
      disabled={draft.pending || refreshing}
      onclick={toggle}
    >
      <Eye />
    </button>
    <Popover.Root>
      <Popover.Trigger
        class="h-[30px] pr-[7px] pl-1.5 rounded-md hover:bg-hover-strong"
        aria-label={data.count + (data.count === 1 ? ' watcher' : ' watchers')}
        title="Watchers"
      >
        {data.count}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="end"
          sideOffset={4}
          collisionPadding={8}
          aria-label="Watchers"
          class="z-[60] w-56 max-h-52 overflow-auto rounded-lg p-3 bg-popover shadow-popup wrap-anywhere"
        >
          <p class="font-medium mb-1">{data.count} {data.count === 1 ? 'watcher' : 'watchers'}</p>
          <p class="text-secondary-foreground">
            {data.people.map((p) => p.name).join(', ') || 'No watchers yet.'}
            {#if data.count > data.people.length}
              and {data.count - data.people.length} more{/if}
          </p>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  </div>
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
    display: flex;
    flex: none;
    align-items: center;
    color: var(--secondary-foreground);
    border-radius: 7px;
    font-weight: 500;
  }
  .watchers.watching {
    color: var(--accent-foreground);
    background: var(--accent);
  }
  .watchers button {
    padding: 0 2px 0 7px;
    height: 30px;
    border-radius: 6px;
  }
  .watchers button:hover {
    background: var(--hover-strong);
  }
</style>
