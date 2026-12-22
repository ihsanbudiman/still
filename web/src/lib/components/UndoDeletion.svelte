<script lang="ts">
  import { createMutation } from '@tanstack/svelte-query';
  import { Undo2, X } from '@lucide/svelte';
  import { restoreBatch, type BatchResult } from '$lib/api/client';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import type { Deletion, Deletions } from '$lib/state/deletions.svelte';
  import { failure } from '$lib/state/requests';
  import { Button } from './ui/button';
  import { untrack } from 'svelte';

  let {
    notices,
    refresh,
    deleted,
    issueKey
  }: {
    notices: Deletions;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
    issueKey?: string;
  } = $props();
  const origin = untrack(() => ({ notices, refresh }));
  const remove = untrack(() => useDeleteIssues(notices, deleted));
  const attempts = $derived(
    notices.attempts.filter((attempt) => !issueKey || attempt.keys.includes(issueKey))
  );
  const entries = $derived(issueKey ? [] : notices.entries);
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

{#if attempts.length || entries.length}
  <div class="max-h-36 overflow-y-auto shrink-0 border-b" aria-live="polite">
    {#each attempts as attempt (attempt.retryKey)}
      <div
        role={attempt.pending ? 'status' : 'alert'}
        class="flex flex-wrap items-center gap-2 px-3 py-1.5"
      >
        <span>
          {attempt.pending
            ? 'Deleting'
            : attempt.canRetry
              ? 'Deletion not confirmed:'
              : 'Could not delete'}
          {attempt.keys.slice(0, 3).join(', ')}{attempt.keys.length > 3
            ? ` and ${attempt.keys.length - 3} more`
            : ''}{attempt.pending ? '…' : '.'}
          {#if attempt.error}<span class="text-destructive">{attempt.error}</span>{/if}
          {#if attempt.repeated}
            <span class="block">
              Review this deletion before submitting another for the same issues.
            </span>
          {/if}
        </span>
        {#if attempt.canRetry}
          <Button
            size="sm"
            variant="outline"
            onclick={() => {
              const next = notices.retry(attempt);
              if (next) remove.mutate(next);
            }}
          >
            Retry deletion
          </Button>
        {/if}
        {#if !attempt.pending}
          <Button size="sm" variant="ghost" onclick={() => notices.removeAttempt(attempt)}>
            Dismiss
          </Button>
        {/if}
      </div>
    {/each}
    {#each entries as entry (entry.id)}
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
