<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import type { Board, Issue } from '$lib/api/client';
  import { nextIssue, placement, type Move } from './move';
  let {
    board,
    issue,
    pending,
    move,
    dismiss
  }: {
    board: Board;
    issue: Issue;
    pending: boolean;
    move: (request: Move) => void;
    dismiss: () => void;
  } = $props();
  let target = $state<string>();
  let anchor = $state.raw<Issue | null>();
  const columnId = $derived(target ?? issue.columnId);
  const next = $derived(nextIssue(board.cards, issue));
  const options = $derived(
    board.cards.filter((item) => item.columnId === columnId && item.id !== issue.id)
  );
  const before = $derived(anchor === undefined ? next : (anchor ?? undefined));
  const invalid = $derived(
    before &&
      !options.some(
        (item) => item.id === before.id && item.positionVersion === before.positionVersion
      )
  );
  const unchanged = $derived(columnId === issue.columnId && before?.id === next?.id);

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (pending || invalid || unchanged) return;
    move(placement(issue, columnId, before));
  }
</script>

<form class="mt-4 grid gap-3 rounded-[10px] border p-3" onsubmit={submit}>
  <label class="field">
    Move to
    <select
      aria-label="Move to"
      value={columnId}
      disabled={pending}
      onchange={(event) => {
        dismiss();
        target = event.currentTarget.value;
        anchor = null;
      }}
    >
      {#each board.columns as column (column.id)}
        <option value={column.id}>{column.name}</option>
      {/each}
    </select>
  </label>
  <label class="field">
    Position
    <select
      aria-label="Position"
      value={before?.id ?? ''}
      disabled={pending}
      onchange={(event) => {
        dismiss();
        anchor = options.find((item) => item.id === event.currentTarget.value) ?? null;
      }}
    >
      <option value="">At end</option>
      {#each options as item (item.id)}
        <option value={item.id}>Before {item.key} · {item.title}</option>
      {/each}
    </select>
  </label>
  {#if invalid}
    <p role="alert">
      The order changed. <button
        class="underline"
        type="button"
        onclick={() => {
          anchor = undefined;
          target = undefined;
          dismiss();
        }}
      >
        Reset position
      </button>
    </p>
  {/if}
  <Button class="justify-self-end" type="submit" disabled={pending || invalid || unchanged}>
    {pending ? 'Moving…' : 'Move issue'}
  </Button>
</form>
