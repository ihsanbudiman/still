<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getProjectBoard, type Board, type IssueOptions, type Sprint } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import BoardDialog from '../board/BoardDialog.svelte';
  import { reveal } from '../board/focus';
  import { draftFor, draftOwners } from '../issues/drafts';
  import { proposal, type Proposal } from './lifecycle';
  import { backlog } from './planning';
  import { sprintClock } from './schedule.svelte';
  import SprintDialog from './SprintDialog.svelte';

  let {
    board,
    options,
    sprint,
    stale,
    refresh
  }: {
    board: Board;
    options: IssueOptions;
    sprint?: Sprint;
    stale: boolean;
    refresh: () => Promise<void>;
  } = $props();
  const session = useSession();
  const project = untrack(() => board.project);
  const manage = $derived(session.me.permissions.includes('sprint.manage'));
  const clock = sprintClock(() => (sprint?.state === 'active' ? sprint : undefined));
  let origin: { trigger: HTMLElement; region: Element | null } | undefined;
  let requested = $state<string>();
  let initial = $state.raw<Proposal>();
  const saving = $derived(
    [...draftOwners(session.scope, project.id)].some(
      (key) =>
        (key === 'backlog-move' || key.startsWith('sprint:')) &&
        draftFor(session.scope, project.id, key).pending
    )
  );
  const split = $derived(board.project.revision !== options.project.revision);
  const blocked = $derived(stale || split);
  // A named or filtered board can hide work. Completion always accounts for
  // the entire sprint, including issues outside the current board's scope.
  const completeBoard = createQuery(() => ({
    notifyOnChangeProps: 'all',
    queryKey: [...session.scope, 'board', project.id, project.defaultBoardId],
    enabled: !!requested && manage && !board.isDefault,
    queryFn: ({ signal }) => getProjectBoard(project.id, project.defaultBoardId, signal)
  }));
  const source = $derived(board.isDefault ? board : completeBoard.data);
  const loading = $derived(!board.isDefault && completeBoard.isFetching);
  const failed = $derived(!board.isDefault && completeBoard.isError);
  const snapshot = $derived(requested && source ? backlog(source, options.sprints) : undefined);
  const revision = $derived(source?.project.revision ?? 0);
  const outdated = $derived(
    blocked || failed || loading || snapshot?.incomplete || revision !== options.project.revision
  );

  $effect(() => {
    if (!requested || initial || outdated) return;
    const group = snapshot?.groups.get(requested);
    if (group?.sprint?.state === 'active')
      initial = proposal('complete', revision, group, session.me.timezone);
  });
  async function close() {
    const control = origin?.trigger;
    const region = origin?.region;
    requested = undefined;
    initial = undefined;
    origin = undefined;
    await tick();
    if (!region?.isConnected || document.querySelector('[role="dialog"],[role="menu"]')) return;
    reveal(
      control?.isConnected && !control.matches(':disabled')
        ? control
        : region.querySelector<HTMLElement>('[role="combobox"][aria-label="Sprint"]')
    );
  }
</script>

{#if manage && sprint?.state === 'active'}
  {#if split && !stale}
    <span role="status" class="ml-auto flex flex-wrap items-center gap-2 text-muted-foreground">
      Sprint data changed.
      <Button size="sm" variant="outline" onclick={refresh}>Refresh sprint</Button>
    </span>
  {/if}
  <Button
    class={split && !stale ? '' : 'ml-auto'}
    variant="outline"
    disabled={blocked || saving || clock.scheduled}
    title={clock.scheduled
      ? 'Scheduled for ' + sprint.startDate + ' · ' + sprint.timezone
      : undefined}
    onclick={(e) => {
      clock.update();
      origin = { trigger: e.currentTarget, region: e.currentTarget.closest('[data-board-id]') };
      requested = sprint?.id;
    }}
  >
    Complete sprint
  </Button>
{/if}
{#if manage && requested}
  {#if initial && snapshot}
    <SprintDialog
      {initial}
      {options}
      {snapshot}
      {revision}
      stale={outdated}
      scheduled={clock.scheduled}
      {refresh}
      {close}
    />
  {:else}
    <BoardDialog title="Complete sprint" {close}>
      {#if loading || (!outdated && snapshot?.groups.get(requested)?.sprint?.state === 'active')}
        <p role="status">Checking the whole sprint…</p>
      {:else if !outdated && !snapshot?.groups.get(requested)}
        <p role="status">This sprint is no longer active.</p>
      {:else}
        <p role="alert">
          {failed
            ? failure(completeBoard.error)
            : 'Refresh the board before completing this sprint.'}
        </p>
        <Button variant="outline" onclick={refresh}>Refresh</Button>
      {/if}
    </BoardDialog>
  {/if}
{/if}
