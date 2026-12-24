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
  import { Select } from '$lib/design-system';
  import { Button } from '$lib/components/ui/button';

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
      detail: 'Opens on the active sprint. You can complete it from the board.',
      icon: RefreshCw
    },
    {
      id: 'flow',
      name: 'Continuous (Kanban)',
      detail: 'Opens on the active sprint if there is one, or all work.',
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
  let baselineVersion = $state(initial?.version ?? 0);
  let name = $state(
    origin.action === 'duplicate'
      ? origin.board.name.slice(0, 93) + ' (copy)'
      : (initial?.name ?? '')
  );
  let kind = $state<BoardKind>(initial?.kind ?? 'flow');
  let scope = $state<BoardScope['kind']>(initial?.scope.kind ?? 'all');
  let type = $state<NonNullable<BoardScope['type']>>(initial?.scope.type ?? 'bug');
  let epic = $state.raw<IssueRef | null>(
    initial?.scopeAvailable ? (initial.scopeEpic ?? null) : null
  );
  let assignee = $state(initial?.scopeAvailable ? (initial.scope.assigneeId ?? '') : '');
  let label = $state(initial?.scopeAvailable ? (initial.scope.labelId ?? '') : '');
  let baseline = $state.raw<{
    name: string;
    kind: BoardKind;
    scope: BoardScope['kind'];
    type: NonNullable<BoardScope['type']>;
    epic: IssueRef | null;
    assignee: string;
    label: string;
  }>({
    name:
      origin.action === 'duplicate'
        ? origin.board.name.slice(0, 93) + ' (copy)'
        : (initial?.name ?? ''),
    kind: initial?.kind ?? 'flow',
    scope: initial?.scope.kind ?? 'all',
    type: initial?.scope.type ?? 'bug',
    epic: initial?.scopeAvailable ? (initial.scopeEpic ?? null) : null,
    assignee: initial?.scopeAvailable ? (initial.scope.assigneeId ?? '') : '',
    label: initial?.scopeAvailable ? (initial.scope.labelId ?? '') : ''
  });
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let active = true;
  onDestroy(() => {
    active = false;
    clearTimeout(timer);
  });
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
  const values = $derived({
    name: name.trim(),
    kind,
    scope,
    type,
    epic: epic?.id ?? null,
    assignee,
    label
  });
  const original = $derived({
    name: baseline.name,
    kind: baseline.kind,
    scope: baseline.scope,
    type: baseline.type,
    epic: baseline.epic?.id ?? null,
    assignee: baseline.assignee,
    label: baseline.label
  });
  const changed = $derived(JSON.stringify(values) !== JSON.stringify(original));
  // A new scope reloads the board behind this dialog, so it saves on the way out.
  const rescoped = $derived(
    (['scope', 'type', 'epic', 'assignee', 'label'] as const).some(
      (field) => values[field] !== original[field]
    )
  );
  const input = $derived.by(() => {
    const expectedVersion = baselineVersion;
    if (deleting) return isDefault ? undefined : { expectedVersion };
    if (!selected || !name.trim()) return;
    const data = { name: name.trim(), kind, scope: selected };
    return creating ? data : { ...data, expectedVersion };
  });
  const retry = $derived(!!input && draft.retrying(input));
  const stale = $derived(!creating && !retry && board.version > baselineVersion);
  const disabled = $derived(stale || !input);

  async function cancel() {
    if (origin.action === 'edit' && changed && input && !draft.pending && !stale) {
      if (rescoped && !draft.error) {
        await saveEdit(true);
        return;
      }
      void saveEdit();
    }
    draft.reset();
    close();
  }

  async function saveEdit(closing = false) {
    if (origin.action !== 'edit' || !input || !changed || stale || draft.pending) return;
    const data = input as {
      name: string;
      kind: BoardKind;
      scope: BoardScope;
      expectedVersion: number;
    };
    const inputKey = JSON.stringify(data);
    const snapshot = {
      name: name.trim(),
      kind,
      scope,
      type,
      epic,
      assignee,
      label
    };
    attempted = inputKey;
    const projectKey = origin.project.key;
    const id = origin.board.id;
    const result = await save(data, (token) => updateBoard(projectKey, id, data, token));
    if (!result) {
      if (draft.conflict || unavailable(draft.error)) await origin.refresh();
      return;
    }
    if (!active) {
      await updates.configured(result);
      await origin.refresh();
      return;
    }
    // Close before the board reloads, so it can return focus to the switcher.
    if (closing) await close();
    attempted = '';
    baseline = snapshot;
    baselineVersion = (result as BoardSummary).version;
    if (
      name.trim() === snapshot.name &&
      kind === snapshot.kind &&
      scope === snapshot.scope &&
      type === snapshot.type &&
      epic?.id === snapshot.epic?.id &&
      assignee === snapshot.assignee &&
      label === snapshot.label
    ) {
      name = snapshot.name;
      epic = snapshot.epic;
    }
    await updates.configured(result);
    await origin.refresh();
  }

  $effect(() => {
    if (origin.action !== 'edit') return;
    const data = input;
    const inputKey = data ? JSON.stringify(data) : '';
    const ready = !!data && changed && !rescoped && !stale && !draft.pending && !draft.conflict;
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && inputKey === attempted) return;
    timer = setTimeout(() => void saveEdit(), 350);
    return () => clearTimeout(timer);
  });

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
  submit={origin.action === 'edit' ? () => void saveEdit() : submit}
  {disabled}
  locked={draft.pending}
  destructive={deleting}
  auto={origin.action === 'edit'}
  failed={!!draft.error}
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
        onblur={() => {
          if (!rescoped) void saveEdit();
        }}
        placeholder="Such as Design or Bug triage"
      />
    </label>
    <fieldset class="grid gap-[9px]">
      <legend class="font-medium pb-1.5">How the team works</legend>
      {#each modes as mode}
        <label class="mode ds-radio-card">
          <span class="ds-icon-tile">
            <mode.icon />
          </span>
          <span>
            <b>{mode.name}</b>
            <span class="text-muted-foreground" id={'about-' + mode.id}>{mode.detail}</span>
          </span>
          <input
            type="radio"
            name="board-kind"
            value={mode.id}
            bind:group={kind}
            class="ds-radio-indicator"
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
          <Select
            label="Scope"
            options={Object.entries(scopes).map(([value, label]) => ({ value, label }))}
            bind:value={() => scope, (id) => (scope = id as BoardScope['kind'])}
          />
        </label>
        {#if scope === 'type'}
          <label class="field">
            Issue type
            <Select
              label="Issue type"
              options={[
                { value: 'story', label: 'Story' },
                { value: 'task', label: 'Task' },
                { value: 'bug', label: 'Bug' }
              ]}
              bind:value={() => type ?? '', (id) => (type = id as NonNullable<BoardScope['type']>)}
            />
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
            <Select
              label="Assignee"
              required
              placeholder="Select a person"
              searchPlaceholder="Find a person"
              options={people.map((x) => ({ value: x.id, label: personName(x) }))}
              bind:value={assignee}
            />
          </label>
        {:else if scope === 'label'}
          <label class="field">
            Label
            <Select
              label="Label"
              required
              placeholder={labels.length ? 'Select a label' : 'No labels yet'}
              emptyMessage="No labels yet"
              options={labels.map((x) => ({ value: x.id, label: x.name }))}
              bind:value={label}
            />
          </label>
        {/if}
      </div>
    {/if}
  {/if}
  {#if stale}
    <p role="alert">The board changed. Close and reopen to review the latest settings.</p>
  {:else if draft.error}
    <div role="alert" class="flex flex-wrap items-center gap-2 text-destructive">
      {failure(draft.error)}
      {#if retry && origin.action === 'edit'}
        <Button size="sm" variant="outline" onclick={() => void saveEdit()}>Retry</Button>
      {/if}
    </div>
  {/if}
</BoardDialog>

<style>
  .scope {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr));
    gap: 14px;
  }
  .mode input {
    appearance: none;
    margin: 0;
    background: none;
    cursor: pointer;
  }
  @media (forced-colors: active) {
    .mode input {
      appearance: auto;
    }
  }
</style>
