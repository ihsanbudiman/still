<script lang="ts">
  import { untrack } from 'svelte';
  import type { BatchResult, IssueOptions, Sprint, SprintFields } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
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
  const saved = $derived(draft.value ?? initial);
  // Never change the payload of an ambiguous write, even across the baseline.
  const retry = $derived(draft.retrying(command(saved)));
  const form = $derived(retry || scheduled ? saved : restoreLockedStart(saved, current));
  const { original, fields, impact } = $derived(form);
  const active = $derived(original?.state === 'active');
  const required = $derived(action === 'start' || active);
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
  async function submit() {
    if (busy || disabled) return;
    const data = command(form);
    draft.value = form;
    const result = await save(data, (token) => send(project.key, data, token));
    if (result || draft.conflict || unavailable(draft.error)) await fetchLatest();
    if (result) close('state' in result ? result.id : undefined);
  }
</script>

<BoardDialog
  {title}
  locked={busy}
  {disabled}
  {submit}
  close={() => {
    draft.reset();
    close();
  }}
  dismiss={() => close()}
  destructive={action === 'delete'}
  label={retry ? 'Retry' : action === 'edit' ? 'Save changes' : title}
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
        required
        maxlength="100"
        autocomplete="off"
        value={fields.name}
        oninput={(e) => update({ name: e.currentTarget.value })}
      />
    </label>
    <label class="field">
      Goal
      <textarea
        rows="2"
        maxlength="2000"
        class="resize-y rounded-lg bg-card shadow-control font-normal px-2 py-1.5"
        placeholder="What should be true when the sprint ends?"
        value={fields.goal}
        oninput={(e) => update({ goal: e.currentTarget.value })}></textarea>
    </label>
    {#if !active}
      <div class="flex flex-wrap gap-1" role="group" aria-label="Set sprint length">
        {#each [1, 2, 3, 4] as weeks}
          <Button variant="outline" size="sm" disabled={!firstDate} onclick={() => duration(weeks)}>
            {weeks}
            {weeks === 1 ? 'week' : 'weeks'}
          </Button>
        {/each}
      </div>
    {/if}
    <div class="grid grid-cols-2 gap-3">
      <label class="field">
        Start date
        <input
          type="date"
          {required}
          disabled={active && !scheduled}
          min="0001-01-01"
          max="9999-12-31"
          value={fields.startDate ?? ''}
          onchange={(e) => update({ startDate: e.currentTarget.value || null })}
        />
      </label>
      <label class="field">
        End date
        <input
          type="date"
          {required}
          min={fields.startDate ?? '0001-01-01'}
          max="9999-12-31"
          value={fields.endDate ?? ''}
          onchange={(e) => update({ endDate: e.currentTarget.value || null })}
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
      Timezone
      <input
        required
        maxlength="100"
        placeholder="Europe/Paris"
        value={fields.timezone}
        disabled={active}
        oninput={(e) => update({ timezone: e.currentTarget.value })}
      />
    </label>
    <fieldset disabled={active} class="grid gap-1.5">
      <legend class="mb-1.5 font-medium">Non-working days</legend>
      <div class="flex flex-wrap gap-1.5">
        {#each weekdays as day, i}
          <Button
            size="sm"
            variant={fields.nonWorkingDays.includes(i + 1) ? 'default' : 'outline'}
            aria-pressed={fields.nonWorkingDays.includes(i + 1)}
            onclick={() => toggle(i + 1)}
          >
            {day}
          </Button>
        {/each}
      </div>
    </fieldset>
  {/if}
  {#if !busy}
    {#if retry}
      <p role="alert" class="text-destructive">{failure(draft.error)}</p>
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
        <Button
          variant="outline"
          onclick={() => draft.reapply(review(form, revision, group!, !scheduled))}
        >
          Review latest
        </Button>
      </div>
    {:else if error}
      <p role="alert" class="text-destructive">{error}</p>
    {:else if draft.error && !retryable(draft.error) && form === saved}
      <p role="alert" class="text-destructive">{failure(draft.error)}</p>
    {/if}
  {/if}
</BoardDialog>
