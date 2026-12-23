<script lang="ts" module>
  export type BoardAction = 'add' | 'duplicate' | 'edit' | 'delete';
</script>

<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { RefreshCw, SquareKanban } from '@lucide/svelte';
  import {
    createBoard,
    deleteBoard,
    updateBoard,
    type BoardKind,
    type BoardSummary,
    type DeletedBoard,
    type BoardScope,
    type Board,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { useWrite } from '../issues/write';
  import { useBoardUpdates } from '$lib/state/board-updates';
  import { failure } from '$lib/state/requests';
  import ParentPicker from '../issues/ParentPicker.svelte';
  import BoardDialog from './BoardDialog.svelte';
  import {
    boardOptions,
    boardScope,
    scopes,
    unavailable,
    useParentReference
  } from './configuration';
  import { personNames } from './lanes';

  let {
    board,
    options,
    action,
    refresh,
    selectBoard,
    close
  }: {
    board: Board;
    options: IssueOptions;
    action: BoardAction;
    refresh: () => Promise<void>;
    selectBoard: (id: string) => void;
    close: () => void;
  } = $props();

  const titles = {
    add: 'Add board',
    duplicate: 'Duplicate board',
    edit: 'Board settings',
    delete: 'Delete board'
  };
  const modes = [
    {
      id: 'sprint',
      name: 'In sprints',
      detail: 'Show the active sprint, or all work between sprints.',
      icon: RefreshCw
    },
    {
      id: 'flow',
      name: 'Continuous (Kanban)',
      detail: 'Show all matching work across sprints.',
      icon: SquareKanban
    }
  ] as const;
  const directory = $derived(boardOptions(board, options));
  const origin = untrack(() => ({ board, project: options.project, action, refresh }));
  const creating = origin.action === 'add' || origin.action === 'duplicate';
  const deleting = origin.action === 'delete';
  const isDefault = !creating && origin.board.isDefault;
  const updates = useBoardUpdates(origin.project.id);
  const { draft, save } = useWrite<never, BoardSummary | DeletedBoard>(
    origin.project.id,
    'board',
    origin.board.id,
    origin.action
  );

  const initial = origin.action === 'add' ? undefined : origin.board;
  let name = $state(
    origin.action === 'duplicate'
      ? origin.board.name.slice(0, 93) + ' (copy)'
      : (initial?.name ?? '')
  );
  let kind = $state<BoardKind>(initial?.kind ?? 'flow');
  let scope = $state<BoardScope['kind']>(initial?.scope.kind ?? 'all');
  let type = $state<BoardScope['type']>(initial?.scope.type ?? 'bug');
  let epic = $state.raw<IssueRef | null>(
    initial?.scopeAvailable ? (initial.scopeEpic ?? null) : null
  );
  let assignee = $state(initial?.scopeAvailable ? (initial.scope.assigneeId ?? '') : '');
  let label = $state(initial?.scopeAvailable ? (initial.scope.labelId ?? '') : '');
  const resolveEpic = useParentReference(() => ({
    board,
    parent: scope === 'epic' && !deleting ? epic : null
  }));
  const currentEpic = $derived(resolveEpic());
  const { people, labels } = $derived(directory);
  const personName = $derived(personNames(people));
  const selected = $derived(
    boardScope(scope, type, currentEpic ?? null, assignee, label, directory)
  );
  const missing = $derived(
    !selected &&
      currentEpic !== undefined &&
      ((scope === 'epic' && epic) ||
        (scope === 'assignee' && assignee) ||
        (scope === 'label' && label) ||
        (initial && !board.scopeAvailable && scope === board.scope.kind))
  );
  const input = $derived.by(() => {
    const expectedVersion = origin.board.version;
    if (deleting) return isDefault ? undefined : { expectedVersion };
    if (!selected || !name.trim()) return;
    const data = { name: name.trim(), kind, scope: selected };
    return creating ? data : { ...data, expectedVersion };
  });
  const retry = $derived(!!input && draft.retrying(input));
  const stale = $derived(!creating && !retry && board.version !== origin.board.version);
  const disabled = $derived(stale || !input);
  let active = true;
  onDestroy(() => (active = false));
  function cancel() {
    draft.reset();
    close();
  }

  async function submit() {
    const data = input;
    if (disabled || draft.pending || !data) return;
    const { id } = origin.board;
    const { key, defaultBoardId } = origin.project;
    const result = await save(data, (token) => {
      if (!('name' in data)) return deleteBoard(key, id, data, token);
      return 'expectedVersion' in data
        ? updateBoard(key, id, data, token)
        : createBoard(key, data, token);
    });
    if (result && active && board.id === id) {
      await close();
      if (creating || deleting) selectBoard(deleting ? defaultBoardId : result.id);
    }
    if (result) await updates.configured(result);
    if (result || draft.conflict || unavailable(draft.error)) await origin.refresh();
  }
</script>

<BoardDialog
  title={titles[action]}
  width={deleting ? 440 : 520}
  description={creating
    ? 'A board shows the same issues in its own way. Nothing is copied.'
    : undefined}
  close={cancel}
  {submit}
  {disabled}
  locked={draft.pending}
  destructive={deleting}
  label={retry ? 'Retry' : deleting ? 'Delete board' : creating ? 'Add board' : 'Save'}
>
  {#if deleting}
    <p>
      Delete <strong>{origin.board.name}</strong> for everyone? Only the board is removed. Issues and
      columns stay in this project.
    </p>
  {:else}
    <label class="field">
      Name
      <input
        aria-label="Board name"
        required
        maxlength="100"
        autocomplete="off"
        bind:value={name}
        placeholder="Such as Design or Bug triage"
      />
    </label>
    <fieldset class="grid gap-[9px]">
      <legend class="font-medium pb-1.5">How the team works</legend>
      {#each modes as mode}
        <label class="mode">
          <span class="grid shrink-0 size-9 place-items-center rounded-[9px] bg-card shadow-raised">
            <mode.icon class="size-[18px]" />
          </span>
          <span class="grow">
            <span class="block font-medium">{mode.name}</span>
            <span class="text-muted-foreground" id={'about-' + mode.id}>{mode.detail}</span>
          </span>
          <input
            type="radio"
            name="board-kind"
            value={mode.id}
            bind:group={kind}
            aria-label={mode.name}
            aria-describedby={'about-' + mode.id}
          />
        </label>
      {/each}
    </fieldset>
    {#if isDefault}
      <p class="text-muted-foreground">
        The default board always includes all cards and can’t be deleted.
      </p>
    {:else}
      {#if missing}<p role="status">
          This scope is unavailable. Choose a new target or show all cards.
        </p>{/if}
      <div class="scope">
        <label class="field">
          Scope
          <select bind:value={scope}>
            {#each Object.entries(scopes) as [id, text]}<option value={id}>{text}</option>{/each}
          </select>
        </label>
        {#if scope === 'type'}
          <label class="field">
            Issue type
            <select bind:value={type}>
              <option value="story">Story</option>
              <option value="task">Task</option>
              <option value="bug">Bug</option>
            </select>
          </label>
        {:else if scope === 'epic'}
          <div class="grid gap-1">
            <span class="font-medium">Epic</span>
            <ParentPicker
              project={origin.project}
              type="task"
              parent={currentEpic ?? null}
              choose={(value) => (epic = value)}
            />
          </div>
        {:else if scope === 'assignee'}
          <label class="field">
            Assignee
            <select bind:value={assignee} required>
              <option value="">Select a person</option>
              {#each people as person (person.id)}<option value={person.id}>
                  {personName(person)}
                </option>{/each}
            </select>
          </label>
        {:else if scope === 'label'}
          <label class="field">
            Label
            <select bind:value={label} required>
              <option value="">{labels.length ? 'Select a label' : 'No labels yet'}</option>
              {#each labels as item (item.id)}<option value={item.id}>
                  {item.name}
                </option>{/each}
            </select>
          </label>
        {/if}
      </div>
    {/if}
  {/if}
  {#if stale}
    <p role="alert">The board changed. Close and reopen to review the latest settings.</p>
  {:else if draft.error}
    <p role="alert" class="text-destructive">{failure(draft.error)}</p>
  {/if}
</BoardDialog>

<style>
  .scope {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr));
    gap: 14px;
  }
  .mode {
    display: flex;
    gap: 13px;
    align-items: center;
    padding: 13px 14px;
    border-radius: 10px;
    box-shadow: 0 0 0 1px var(--border);
    cursor: pointer;
  }
  .mode:hover {
    box-shadow: 0 0 0 1px var(--input);
  }
  .mode:has(:checked) {
    box-shadow:
      0 0 0 1.5px var(--accent-foreground),
      0 0 0 4px color-mix(in oklab, var(--accent-foreground) 13%, transparent);
  }
  .mode input {
    flex: none;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    cursor: inherit;
  }
  @media (forced-colors: none) {
    .mode input {
      appearance: none;
      box-shadow: inset 0 0 0 1.4px var(--input);
    }
    .mode input:checked {
      box-shadow: inset 0 0 0 5px var(--accent-foreground);
    }
  }
</style>
