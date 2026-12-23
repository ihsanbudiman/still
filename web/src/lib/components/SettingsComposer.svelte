<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getIssueOptions, type Issue, type Project } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { useProjectRefresh } from '$lib/state/board-updates';
  import CreateIssue from '$lib/features/board/CreateIssue.svelte';
  import { defaultBoard } from '$lib/features/board/configuration';
  import { effectiveSprint } from '$lib/features/board/filters';
  import { Button } from './ui/button';
  import * as Dialog from './ui/dialog';

  let { project, done }: { project: Project; done: (issue: Issue) => void } = $props();
  const session = useSession();
  const { id, key } = untrack(() => project);
  const refresh = useProjectRefresh(id);
  const directory = createQuery(() => ({
    queryKey: [...session.scope, 'issueOptions', id],
    queryFn: ({ signal }) => getIssueOptions(key, signal)
  }));
  const options = $derived(
    directory.data?.project.id === id && (!directory.isError || retryable(directory.error))
      ? directory.data
      : undefined
  );
  const board = $derived(options && defaultBoard(options));
  const initial = $derived(board?.columns.find((c) => c.category !== 'done') ?? board?.columns[0]);
  const sprint = $derived(board && options ? effectiveSprint(board, options, {}) : 'all');
  let active = true;
  onDestroy(() => (active = false));
  async function created(issue: Issue, another = false) {
    await refresh();
    if (active && !another) done(issue);
  }
</script>

{#if board && initial && options}
  <CreateIssue {board} {initial} {options} {created} sprintId={sprint === 'all' ? null : sprint} />
{:else}
  <Dialog.Content class="w-[min(440px,100%_-_32px)] p-5">
    <Dialog.Title>New issue</Dialog.Title>
    {#if directory.isPending}
      <p class="text-muted-foreground mt-2" role="status">Loading issue fields…</p>
    {:else}
      <p class="mt-2" role="alert">
        {directory.isError ? failure(directory.error) : 'Project fields unavailable.'}
      </p>
      <Button
        class="mt-3"
        variant="outline"
        disabled={directory.isFetching}
        onclick={() => directory.refetch()}
      >
        Retry
      </Button>
    {/if}
  </Dialog.Content>
{/if}
