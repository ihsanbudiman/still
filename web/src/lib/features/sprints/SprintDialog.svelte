<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import type { BatchResult, IssueOptions, Sprint, SprintFields } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { Chip, DatePicker } from '$lib/design-system';
  import { sprintLabel } from '$lib/sprint-name';
  import { failure, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { unavailable } from '../board/configuration';
  import BoardDialog from '../board/BoardDialog.svelte';
  import PlacementSelect from '../board/PlacementSelect.svelte';
  import { useWrite } from '../issues/write';
  import {
    command,
    editFields,
    endOfWeeks,
    problems,
    restoreLockedStart,
    review,
    send,
    setDuration,
    titles,
    today,
    type Proposal
  } from './lifecycle';
  import type { Backlog } from './planning';

  let {
    initial,
    options,
    snapshot,
    revision,
    stale,
    scheduled,
    refresh,
    close
  }: {
    initial: Proposal;
    options: IssueOptions;
    snapshot: Backlog;
    revision: number;
    stale: boolean;
    scheduled: boolean;
    refresh: () => Promise<void>;
    close: (id?: string) => void;
  } = $props();

  const session = useSession();
  const { project, action, id, reload } = untrack(() => ({
    project: options.project,
    action: initial.action,
    id: initial.original?.id,
    reload: refresh
  }));
  const editing = action === 'edit';
  const { draft, save } = useWrite<Proposal, Sprint | BatchResult>(
    project.id,
    'sprint:' + action + ':' + (id ?? '')
  );
  const resumed = untrack(() => draft.watchPending());
  $effect(() => {
    if (resumed?.()) close();
  });
  const title = titles[action];
  const weekdays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
  const impactful = action === 'start' || action === 'complete' || action === 'delete';
  const group = $derived(id ? snapshot.groups.get(id) : undefined);
  const current = $derived(group?.sprint);
  let editForm = $state.raw<Proposal | undefined>(untrack(() => (editing ? initial : undefined)));
  let savedFields = $state<SprintFields | undefined>(
    untrack(() =>
      editing
        ? { ...initial.fields, nonWorkingDays: [...initial.fields.nonWorkingDays] }
        : undefined
    )
  );
  let attempted = $state('');
  let version = $state(0);
  let timer: ReturnType<typeof setTimeout> | undefined;
  let active = true;
  onDestroy(() => {
    active = false;
    clearTimeout(timer);
  });
  const base = $derived(editing ? (editForm ?? initial) : (draft.value ?? initial));
  const saved = $derived(base);
  const retry = $derived(draft.retrying(command(base)));
  const form = $derived(retry || scheduled ? base : restoreLockedStart(base, current));
  const { original, fields, impact } = $derived(form);
  const activeSprint = $derived(original?.state === 'active');
  const required = $derived(action === 'start' || activeSprint);
  const planned = $derived(
    options.sprints
      .filter((s) => s.state === 'planned')
      .map(({ id, name }) => ({ id, name: sprintLabel(name) }))
  );
  const missing = $derived(!!id && (!current || current.state !== original?.state));
  const changed = $derived(
    !!id && (current?.version !== original?.version || (impactful && revision !== form.revision))
  );
  const error = $derived(problems(form, options.sprints, !scheduled));
  const dirty = $derived(
    editing &&
      !!savedFields &&
      JSON.stringify(fields) !== JSON.stringify(savedFields) &&
      !!fields.name.trim()
  );
  const firstDate = $derived.by(() => {
    if (fields.startDate) return fields.startDate;
    try {
      return today(fields.timezone.trim());
    } catch {
      return null;
    }
  });
  let refreshing = $state(false);
  const busy = $derived(draft.pending || refreshing);
  const disabled = $derived(
    !session.me.permissions.includes('sprint.manage') ||
      (!retry &&
        ((stale && !!id) ||
          missing ||
          changed ||
          !!error ||
          (action !== 'delete' && action !== 'complete' && !fields.name.trim())))
  );

  function change(next: Proposal) {
    if (editing) {
      editForm = next;
      version++;
      return;
    }
    if (draft.error && !retryable(draft.error)) draft.reapply(next);
    else draft.value = next;
  }
  function update(patch: Partial<SprintFields>) {
    change(editFields(form, patch));
  }
  function toggle(day: number) {
    const days = fields.nonWorkingDays;
    update({
      nonWorkingDays: days.includes(day) ? days.filter((v) => v !== day) : [...days, day].sort()
    });
  }
  function duration(weeks: number) {
    if (firstDate) change(setDuration(form, firstDate, weeks));
  }
  async function fetchLatest() {
    refreshing = true;
    try {
      await reload();
    } finally {
      refreshing = false;
    }
  }
  function savedFieldsOf(sprint: Sprint): SprintFields {
    return {
      name: sprint.name,
      goal: sprint.goal,
      startDate: sprint.startDate,
      endDate: sprint.endDate,
      timezone: sprint.timezone,
      nonWorkingDays: [...sprint.nonWorkingDays]
    };
  }
  async function saveEdit(retryExact = false) {
    if (!editing || !dirty || error || busy || changed || stale) return;
    const data = command(form);
    const inputKey = JSON.stringify(data);
    if (draft.error && !retryExact && inputKey === attempted) return;
    const snapshotVersion = version;
    const snapshotFields = {
      ...fields,
      nonWorkingDays: [...fields.nonWorkingDays]
    };
    attempted = inputKey;
    const result = await save(data, (token) => send(project.key, data, token));
    if (!result) {
      if (draft.conflict || unavailable(draft.error)) await fetchLatest();
      return;
    }
    const saved = result as Sprint;
    await fetchLatest();
    if (!active) return;
    attempted = '';
    const same = version === snapshotVersion;
    savedFields = savedFieldsOf(saved);
    editForm = {
      ...(editForm ?? form),
      original: saved,
      fields: same ? savedFieldsOf(saved) : snapshotFields,
      dates: same ? {} : form.dates
    };
  }
  function finish() {
    if (editing) void saveEdit();
    draft.reset();
    close();
  }
  function reviewLatest() {
    if (!group) return;
    const next = review(form, revision, group!, !scheduled);
    draft.reset();
    attempted = '';
    if (editing) {
      editForm = next;
      savedFields = next.original ? savedFieldsOf(next.original) : savedFields;
      version++;
    } else draft.reapply(next);
  }
  async function submit() {
    if (busy || disabled) return;
    const data = command(form);
    draft.value = form;
    const result = await save(data, (token) => send(project.key, data, token));
    if (result || draft.conflict || unavailable(draft.error)) await fetchLatest();
    if (result) close('state' in result ? result.id : undefined);
  }
  $effect(() => {
    if (!editing) return;
    const data = command(form);
    const inputKey = JSON.stringify(data);
    const ready = dirty && !error && !changed && !busy && !stale && !draft.conflict;
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && inputKey === attempted) return;
    timer = setTimeout(() => void saveEdit(), 400);
    return () => clearTimeout(timer);
  });
</script>

<BoardDialog
  {title}
  width={action === 'complete' || action === 'delete' ? 440 : 480}
  locked={busy}
  disabled={editing ? false : disabled}
  submit={editing ? saveEdit : submit}
  auto={editing}
  failed={!!draft.error}
  close={finish}
  dismiss={editing ? finish : () => close()}
  destructive={action === 'delete'}
  label={retry ? 'Retry' : title}
>
  {#if impactful && original}
    <div class="rounded-lg bg-muted p-3 grid gap-1">
      <strong class="font-semibold whitespace-pre-wrap wrap-anywhere">
        <bdi>{original.name}</bdi>
      </strong>
      <p class="tabular-nums">
        {impact.count}
        {impact.count === 1 ? 'issue' : 'issues'} · {impact.points}
        {impact.points === 1 ? 'point' : 'points'}
      </p>
      {#if action === 'start'}
        <p>
          Start with all {impact.count} issues, including {impact.done} done. The timezone and non-working
          days will be locked.
        </p>
      {:else if action === 'complete'}
        <p>
          {impact.done} done will stay in this sprint. {impact.count - impact.done} unfinished will move.
          This cannot be undone.
        </p>
      {:else}
        <p>
          All issues will return to the backlog. No issues will be deleted. This cannot be undone.
        </p>
      {/if}
    </div>
  {/if}
  {#if action === 'complete'}
    <PlacementSelect
      label="Move unfinished issues to"
      empty="Backlog"
      options={planned}
      value={form.carryToSprintId ?? ''}
      disabled={busy}
      unavailable="Unavailable sprint"
      choose={(id) => change({ ...form, carryToSprintId: id || null })}
    />
  {:else if action !== 'delete'}
    <label class="field">
      Name
      <input
        aria-required="true"
        maxlength="100"
        autocomplete="off"
        value={fields.name}
        oninput={(e) => update({ name: e.currentTarget.value })}
        onblur={() => void saveEdit()}
      />
    </label>
    {#if !activeSprint}
      <div class="grid gap-1.5">
        <span class="font-medium text-secondary-foreground" aria-hidden="true">Length</span>
        <div class="flex flex-wrap gap-[5px]" role="group" aria-label="Set sprint length">
          {#each [1, 2, 3, 4] as weeks}
            <Chip
              active={!!fields.startDate && fields.endDate === endOfWeeks(fields.startDate, weeks)}
              disabled={!firstDate}
              onclick={() => duration(weeks)}
            >
              {weeks}
              {weeks === 1 ? 'week' : 'weeks'}
            </Chip>
          {/each}
        </div>
      </div>
    {/if}
    <div class="grid grid-cols-2 gap-3">
      <label class="field">
        Start date
        <DatePicker
          label="Start date"
          {required}
          disabled={activeSprint && !scheduled}
          bind:value={() => fields.startDate ?? '', (date) => update({ startDate: date || null })}
        />
      </label>
      <label class="field">
        End date
        <DatePicker
          label="End date"
          {required}
          min={fields.startDate ?? undefined}
          bind:value={() => fields.endDate ?? '', (date) => update({ endDate: date || null })}
        />
      </label>
    </div>
    {#if form !== saved}
      <p role="status">The sprint has started. The start date was restored and is now locked.</p>
    {/if}
    {#if !required}
      <p class="-mt-1 text-xs text-muted-foreground">Leave both dates blank to schedule later.</p>
    {/if}
    <label class="field">
      Goal
      <textarea
        rows="2"
        maxlength="2000"
        placeholder="What should be true when the sprint ends?"
        value={fields.goal}
        oninput={(e) => update({ goal: e.currentTarget.value })}
        onblur={() => void saveEdit()}></textarea>
    </label>
    <label class="field">
      Timezone
      <input
        aria-required="true"
        maxlength="100"
        placeholder="Europe/Paris"
        value={fields.timezone}
        disabled={activeSprint}
        oninput={(e) => update({ timezone: e.currentTarget.value })}
        onblur={() => void saveEdit()}
      />
    </label>
    <fieldset disabled={activeSprint} class="grid gap-1.5">
      <legend class="mb-1.5 font-medium text-secondary-foreground">Non-working days</legend>
      <div class="flex flex-wrap gap-[5px]">
        {#each weekdays as day, i}
          <Chip active={fields.nonWorkingDays.includes(i + 1)} onclick={() => toggle(i + 1)}>
            {day}
          </Chip>
        {/each}
      </div>
    </fieldset>
  {/if}
  {#if !busy}
    {#if retry}
      <div role="alert" class="flex flex-wrap items-center gap-2 text-destructive">
        {failure(draft.error)}
        {#if editing}
          <Button size="sm" variant="outline" onclick={() => void saveEdit(true)}>Retry</Button>
        {/if}
      </div>
      <p>Retry to check the result of this exact request. Cancel discards the retry.</p>
    {:else if stale && id}
      <p role="alert">Refresh the backlog to verify the latest sprint and issue counts.</p>
      <Button variant="outline" onclick={fetchLatest}>Refresh</Button>
    {:else if missing}
      <p role="alert">The sprint is no longer available for this action.</p>
    {:else if changed && current && group}
      <div class="rounded-lg border p-3 grid gap-2">
        <p role="alert">The project changed. Review the latest values before confirming.</p>
        <p class="whitespace-pre-wrap wrap-anywhere">
          Current name · <strong><bdi>{current.name}</bdi></strong>
        </p>
        <p>
          {group.cards.length}
          {group.cards.length === 1 ? 'issue' : 'issues'} · {group.done} done · {group.points}
          {group.points === 1 ? 'point' : 'points'}
        </p>
        {#if current.version !== original?.version}
          <p class="whitespace-pre-wrap wrap-anywhere">
            Current goal · {current.goal || 'No goal'}
          </p>
          <p>{current.startDate ?? 'Unscheduled'} {current.endDate ?? ''} · {current.timezone}</p>
          <p>
            Non-working days · {current.nonWorkingDays.map((d) => weekdays[d - 1]).join(', ') ||
              'None'}
          </p>
        {/if}
        <Button variant="outline" onclick={reviewLatest}>Review latest</Button>
      </div>
    {:else if error}
      <p role="alert" class="text-destructive">{error}</p>
    {:else if draft.error && !retryable(draft.error) && form === saved}
      <p role="alert" class="text-destructive">{failure(draft.error)}</p>
    {/if}
  {/if}
</BoardDialog>
