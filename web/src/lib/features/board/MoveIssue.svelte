<script lang="ts">
  import { tick } from 'svelte';
  import { Button } from '$lib/components/ui/button';
  import ParentPicker from '../issues/ParentPicker.svelte';
  import type { Board, Issue, IssueRef } from '$lib/api/client';
  import { useParentReference } from './configuration';
  import { inScope, type BoardGroup } from './filters';
  import { epicName, personNames } from './lanes';
  import { laneId, nextIssue, placement, type Move } from './move';
  import PlacementSelect from './PlacementSelect.svelte';
  import StatusMark from './StatusMark.svelte';
  import { Select } from '$lib/design-system';

  let {
    board,
    issue,
    pending,
    move,
    dismiss,
    group = 'none'
  }: {
    board: Board;
    issue: Issue;
    pending: boolean;
    move: (request: Move) => void;
    dismiss: () => void;
    group?: BoardGroup;
  } = $props();

  let findingEpic = $state(false);
  let epicSearch = $state<HTMLDivElement>();
  let findButton = $state<HTMLButtonElement | null>(null);
  let found = $state.raw<IssueRef>();
  const resolveEpic = useParentReference(() => ({
    board,
    parent: group === 'epic' && found ? found : null
  }));
  const epic = $derived(resolveEpic());

  const source = $derived(laneId(issue, group));
  const cards = $derived(board.cards.filter((item) => inScope(board, item)));
  const next = $derived(nextIssue(cards, issue, group));
  const rows = $derived.by(() => {
    if (group === 'assignee') {
      const name = personNames(board.people);
      return board.people.map((person) => ({ id: person.id, name: name(person) }));
    }
    const epics = new Map<string, string>();
    if (group === 'epic') {
      if (epic) epics.set(epic.id, epicName(epic));
      for (const { parent } of cards) {
        if (parent && parent.id !== found?.id && !epics.has(parent.id))
          epics.set(parent.id, epicName(parent));
      }
    }
    return [...epics].map(([id, name]) => ({ id, name }));
  });

  // Pin expected IDs and versions when an intent is first edited. A
  // background read may change independent fields, but must not silently
  // retarget a move to a different row, position or board configuration.
  const identity = $derived(
    JSON.stringify([board.id, board.version, issue.id, issue.positionVersion, group, source])
  );
  let draft = $state.raw<{
    origin: string;
    columnId: string;
    row: string | null;
    before?: Issue;
  }>();
  const columnId = $derived(draft?.columnId ?? issue.columnId);
  const row = $derived(draft ? draft.row : source);
  const before = $derived(draft ? draft.before : next);
  const destinations = $derived(
    cards.filter(
      (item) => item.columnId === columnId && item.id !== issue.id && laneId(item, group) === row
    )
  );
  const positions = $derived(
    destinations.map((item) => ({
      id: item.id,
      name: 'Before ' + item.key + ' · ' + item.title
    }))
  );
  // Keep the intended ID selected, never silently fall back to “No epic”.
  const missingRow = $derived(row !== null && !rows.some((option) => option.id === row));
  const checking = $derived(epic === undefined && row === found?.id);
  const rowOptions = $derived(
    group === 'epic' && missingRow && row !== null
      ? [{ id: row, name: checking ? 'Checking epic…' : 'Unavailable epic' }, ...rows]
      : rows
  );
  const invalid = $derived(
    (draft && draft.origin !== identity) ||
      !board.columns.some((column) => column.id === columnId) ||
      !cards.some(
        (card) =>
          card.id === issue.id &&
          card.positionVersion === issue.positionVersion &&
          laneId(card, group) === source
      ) ||
      missingRow ||
      (before &&
        !destinations.some(
          (item) => item.id === before.id && item.positionVersion === before.positionVersion
        ))
  );
  const unchanged = $derived(
    columnId === issue.columnId && row === source && before?.id === next?.id
  );
  const leaves = $derived(row !== source && board.scope.kind === group);

  function change(columnId: string, row: string | null, before?: Issue) {
    dismiss();
    draft = { origin: draft?.origin ?? identity, columnId, row, before };
  }

  async function toggleSearch() {
    findingEpic = !findingEpic;
    await tick();
    if (findingEpic) epicSearch?.querySelector('input')?.focus();
    else findButton?.focus();
  }

  function selectEpic(epic: IssueRef | null) {
    if (!epic || pending || epic.type !== 'epic' || !epic.key.startsWith(board.project.key + '-'))
      return;
    found = epic;
    change(columnId, epic.id);
    void toggleSearch();
  }

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (pending || invalid || unchanged || findingEpic) return;
    const request = placement(issue, columnId, before, board, group, row);
    if (group === 'epic' && epic?.id === row) request.destinationEpic = epic;
    move(request);
  }
</script>

<form class="mt-4 grid grid-cols-1 gap-3 rounded-[9px] bg-card p-3 shadow-raised" onsubmit={submit}>
  <label class="field grid-cols-1">
    Move to
    <Select
      label="Move to"
      disabled={pending}
      options={board.columns.map((x) => ({ value: x.id, label: x.name, data: x }))}
      bind:value={() => columnId, (id) => change(id, row)}
    >
      {#snippet triggerContent(option)}
        {#if option?.data}<StatusMark column={option.data} />{/if}
        <span class="truncate" title={option?.label}>{option?.label ?? ''}</span>
      {/snippet}
      {#snippet optionContent(option)}
        {#if option.data}<StatusMark column={option.data} />{/if}
        <span class="truncate" title={option.label}>{option.label}</span>
      {/snippet}
    </Select>
  </label>
  {#if group !== 'none'}
    <PlacementSelect
      label={group === 'assignee' ? 'Assignee row' : 'Epic row'}
      empty={group === 'assignee' ? 'Unassigned' : 'No epic'}
      options={rowOptions}
      value={row ?? ''}
      disabled={pending}
      choose={(id) => change(columnId, id || null)}
    />
  {/if}
  {#if group === 'epic'}
    <div class="min-w-0">
      <Button
        variant="ghost"
        size="sm"
        class="-mt-1"
        bind:ref={findButton}
        aria-expanded={findingEpic}
        disabled={pending}
        onclick={toggleSearch}
      >
        {findingEpic ? 'Cancel epic search' : 'Find another epic'}
      </Button>
      {#if findingEpic}
        <div bind:this={epicSearch} class="ds-box mt-1 p-1">
          <ParentPicker
            project={board.project}
            type={issue.type}
            current={issue.id}
            parent={null}
            choose={selectEpic}
          />
        </div>
      {/if}
    </div>
  {/if}
  {#key columnId + ':' + row}
    <PlacementSelect
      label="Position"
      empty="At end"
      options={positions}
      value={before?.id ?? ''}
      disabled={pending}
      choose={(id) =>
        change(
          columnId,
          row,
          destinations.find((item) => item.id === id)
        )}
    />
  {/key}
  {#if checking}
    <p role="status">Checking epic…</p>
  {:else if group === 'epic' && missingRow && !pending}
    <p role="alert">Epic is unavailable. Choose another epic or No epic.</p>
  {:else if invalid && !pending}
    <p role="alert">
      The order changed. <button
        class="underline"
        type="button"
        onclick={() => {
          draft = undefined;
          dismiss();
        }}
      >
        Reset position
      </button>
    </p>
  {:else if leaves}
    <p class="text-muted-foreground">This issue will leave this board but stay in the project.</p>
  {/if}
  <Button
    class="justify-self-end"
    type="submit"
    disabled={pending || invalid || unchanged || findingEpic}
  >
    {pending ? 'Moving…' : 'Move issue'}
  </Button>
</form>
