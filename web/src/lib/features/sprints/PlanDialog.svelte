<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import { failure } from '$lib/state/requests';
  import BoardDialog from '../board/BoardDialog.svelte';
  import PlacementSelect from '../board/PlacementSelect.svelte';
  import { placementState, resetPosition, type Backlog, type Plan } from './planning';

  let {
    plan,
    snapshot,
    stale,
    busy,
    retry,
    error,
    change,
    submit,
    close,
    dismiss,
    refresh
  }: {
    plan: Plan;
    snapshot: Backlog;
    stale: boolean;
    busy: boolean;
    retry: boolean;
    error: unknown;
    change: (plan: Plan) => void;
    submit: (plan: Plan) => void;
    close: () => void;
    dismiss: () => void;
    refresh: () => Promise<void>;
  } = $props();
  const issue = $derived(snapshot.cards.get(plan.id));
  const state = $derived(placementState(snapshot, plan));
  const input = $derived(plan.input);
  const destinations = $derived(
    Array.from(snapshot.groups.values()).flatMap(({ sprint, name }) =>
      sprint ? [{ id: sprint.id, name }] : []
    )
  );
  const items = $derived(snapshot.groups.get(input.sprintId)?.cards ?? []);
  const positions = $derived(
    items
      .filter((i) => i.id !== plan.id)
      .map((item) => ({
        id: item.id,
        name: 'Before ' + item.key + ' · ' + item.title
      }))
  );
  function update(sprintId: string | null, beforeId?: string) {
    const before = beforeId && snapshot.cards.get(beforeId);
    change({
      ...plan,
      input: {
        expectedPositionVersion: input.expectedPositionVersion,
        expectedSprintId: input.expectedSprintId,
        sprintId,
        ...(before ? { beforeId: before.id, beforePositionVersion: before.positionVersion } : {})
      }
    });
  }
  function reset() {
    const next = resetPosition(snapshot, plan);
    if (next) change(next);
  }
</script>

<BoardDialog
  title={'Move ' + plan.key}
  {close}
  {dismiss}
  locked={busy}
  label={retry ? 'Retry' : 'Move issue'}
  disabled={!retry && (stale || state !== 'ready')}
  submit={() => submit(plan)}
>
  {#if issue}<p class="text-muted-foreground">{issue.title}</p>{/if}
  <PlacementSelect
    label="Destination"
    empty="Backlog"
    options={destinations}
    value={input.sprintId ?? ''}
    disabled={busy}
    unavailable="Unavailable sprint"
    choose={(id) => update(id || null)}
  />
  {#key input.sprintId}
    <PlacementSelect
      label="Position"
      empty="At end"
      options={positions}
      value={input.beforeId ?? ''}
      disabled={busy}
      unavailable="Unavailable position"
      choose={(id) => update(input.sprintId, id)}
    />
  {/key}
  <p class="text-xs text-muted-foreground">
    Positions include all statuses and issues hidden by search.
  </p>
  {#if !busy}
    {#if retry}
      <p role="alert" class="text-destructive">{failure(error)}</p>
      <p>Retry to check this move without submitting a new one.</p>
    {:else if stale}
      <p role="alert">Refresh the backlog before moving this issue.</p>
      <Button variant="outline" onclick={refresh}>Refresh</Button>
    {:else if state === 'stale'}
      <p role="alert">
        {issue
          ? 'The issue or destination changed. Reset position or choose a new placement.'
          : 'This issue is no longer available to plan.'}
      </p>
      {#if issue}<Button variant="outline" onclick={reset}>Reset position</Button>{/if}
    {:else if error}
      <p role="alert" class="text-destructive">{failure(error)}</p>
    {/if}
  {/if}
</BoardDialog>
