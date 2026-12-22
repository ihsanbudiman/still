<script lang="ts">
  import { untrack } from 'svelte';
  import { Eye, EyeOff } from '@lucide/svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getWatchers, setWatching, type IssueWatchers } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { useCollaborationWrite } from '../issues/write';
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
    useCollaborationWrite<never, IssueWatchers>(projectId, issueId, 'watch')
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

<div class="mt-3">
  {#if watchers.isError}
    <ReadError error={watchers.error} retry={() => watchers.refetch()} />
  {/if}
  {#if data}
    <div class="flex items-baseline flex-wrap gap-2">
      <Button size="sm" variant="outline" disabled={draft.pending || refreshing} onclick={toggle}>
        {#if data.watching}<EyeOff />Unwatch{:else}<Eye />Watch{/if}
      </Button>
      <details class="min-w-0 flex-1">
        <summary class="cursor-pointer text-muted-foreground py-1">
          {data.count}
          {data.count === 1 ? 'watcher' : 'watchers'}
        </summary>
        <p>
          {data.people.map((p) => p.name).join(', ') || 'No watchers yet.'}
          {#if data.count > data.people.length}
            and {data.count - data.people.length} more{/if}
        </p>
      </details>
    </div>
    {#if draft.error}<p role="alert">{failure(draft.error)}</p>{/if}
  {/if}
</div>
