<script lang="ts">
  import { createMutation } from '@tanstack/svelte-query';
  import { Undo2, X } from '@lucide/svelte';
  import { restoreBatch } from '$lib/api/client';
  import type { Deletion, Deletions } from '$lib/state/deletions.svelte';
  import { failure } from '$lib/state/requests';
  import { Button } from './ui/button';
  import { untrack } from 'svelte';

  let { notices, refresh }: { notices: Deletions; refresh: () => Promise<void> } = $props();
  const origin = untrack(() => ({ notices, refresh }));
  const restore = createMutation(() => ({
    mutationFn: (entry: Deletion) => restoreBatch(entry.id, entry.retryKey),
    onSuccess: async (_response, entry) => {
      origin.notices.dismiss(entry.id);
      await origin.refresh();
    },
    onError: (error, entry) => origin.notices.setStatus(entry.id, false, failure(error))
  }));
  function undo(entry: Deletion) {
    if (entry.pending || restore.isPending) return;
    notices.setStatus(entry.id, true);
    restore.mutate(entry);
  }
</script>

{#if notices.entries.length}
  <div class="max-h-36 overflow-y-auto shrink-0 border-b" aria-live="polite">
    {#each notices.entries as entry (entry.id)}
      <div class="flex flex-wrap items-center gap-2 px-3 py-1.5">
        <span role="status">
          Deleted {entry.count}
          {entry.count === 1 ? 'issue' : 'issues'} · {entry.firstKey}{entry.count > 1
            ? ' and others'
            : ''}
        </span>
        {#if entry.error}<span role="alert" class="text-destructive">{entry.error}</span>{/if}
        <Button
          size="sm"
          variant="outline"
          disabled={entry.pending || restore.isPending}
          onclick={() => undo(entry)}
        >
          <Undo2 />{entry.pending ? 'Restoring…' : 'Undo'}
        </Button>
        <Button
          variant="ghost"
          size="icon"
          aria-label="Dismiss deletion notice"
          disabled={entry.pending}
          onclick={() => notices.dismiss(entry.id)}
        >
          <X />
        </Button>
      </div>
    {/each}
  </div>
{/if}
