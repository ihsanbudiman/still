<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { Portal } from 'bits-ui';
  import BoardDialog from '../board/BoardDialog.svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { Clock, Pencil, Trash2 } from '@lucide/svelte';
  import {
    createWorklog,
    deleteWorklog,
    editWorklog,
    getWorklogs,
    setEstimate,
    type BatchResult,
    type Worklog
  } from '$lib/api/client';
  import { Button, DatePicker } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { dayLabel } from '../timeline/calendar';
  import Conflict from '../issues/Conflict.svelte';
  import { useWrite } from '../issues/write';
  import { duration, minutesOf, timeFields, worklogInput } from './time';
  import Pager from './Pager.svelte';
  import ReadError from './ReadError.svelte';

  let {
    projectId,
    issueId,
    issueKey,
    refresh,
    timeCell,
    showTime,
    compact
  }: {
    projectId: string;
    issueId: string;
    issueKey: string;
    refresh: () => Promise<void>;
    compact: boolean;
    timeCell?: HTMLElement;
    showTime: () => void;
  } = $props();

  type Form =
    | { kind: 'estimate'; expected: number | null; duration: string }
    | { kind: 'delete'; id: string; version: number }
    | ({ kind: 'log'; id?: string; version?: number } & ReturnType<typeof timeFields>);

  const session = useSession();
  const writable = $derived(session.me.permissions.includes('worklog.write'));
  const { draft, save } = untrack(() =>
    useWrite<Form, Worklog | BatchResult>(projectId, issueId, 'time')
  );
  const form = $derived(draft.value);
  let first = $state<HTMLInputElement>();
  let page = $state(1);
  const logs = createQuery(() => {
    const params = new URLSearchParams({ page: String(page), limit: '10' });
    return {
      queryKey: [...session.scope, 'worklogs', projectId, issueId, params.toString()],
      queryFn: ({ signal }) => getWorklogs(issueId, params, signal)
    };
  });
  const data = $derived(logs.isError && !retryable(logs.error) ? undefined : logs.data);
  const estimate = $derived(data?.estimateMinutes ?? null);
  $effect(() => {
    if (data && page > Math.max(1, data.pageCount)) page = Math.max(1, data.pageCount);
  });
  const editable = (entry: Worklog) =>
    writable && (entry.author.id === session.me.user.id || session.me.role === 'admin');
  const selectedId = $derived(form && form.kind !== 'estimate' ? form.id : undefined);
  const current = $derived(data?.items.find((item) => item.id === selectedId));
  const proposal = $derived.by(() => {
    if (!form) return;
    if (form.kind === 'estimate') {
      const minutes = minutesOf(form.duration, 'estimate');
      if (minutes === undefined) return;
      const input = { expected: form.expected, minutes };
      return { input, send: (key: string) => setEstimate(issueId, input, key) };
    }
    if (form.kind === 'delete') {
      const { id, version: expectedVersion } = form;
      const input = { expectedVersion };
      return { input, send: (key: string) => deleteWorklog(id, input, key) };
    }
    const { id, version } = form;
    const body = worklogInput(form);
    if (!body) return;
    if (id && version !== undefined) {
      const input = { expectedVersion: version, ...body };
      return { input, send: (key: string) => editWorklog(id, input, key) };
    }
    return { input: body, send: (key: string) => createWorklog(issueId, body, key) };
  });
  // A lost response can be followed by a read of our committed change.
  // Only an exact retry of that request may reuse its old expectation.
  const retry = $derived(!!proposal && draft.retrying(proposal.input));
  const missing = $derived(form && form.kind !== 'estimate' && form.id && !current && !retry);
  const changed = $derived(
    !retry &&
      !!form &&
      (form.kind === 'estimate'
        ? form.expected !== estimate
        : !!current && form.version !== current.version)
  );
  const blocked = $derived(
    !writable ||
      !data ||
      draft.pending ||
      !!missing ||
      changed ||
      !proposal ||
      (!!current && !editable(current))
  );

  let dialog = $state(false);
  let fromProperty = false;
  let confirmation = $state<HTMLParagraphElement>();
  let heading = $state<HTMLHeadingElement>();
  let readError = $state<HTMLDivElement>();
  async function openTime() {
    if (data && writable) {
      await start(form ?? { kind: 'log', ...timeFields() }, true);
      return;
    }
    showTime();
    await tick();
    (heading ?? readError)?.focus();
    heading?.scrollIntoView({ block: 'nearest' });
  }
  async function returnFocus() {
    dialog = false;
    await tick();
    const property = timeCell?.querySelector('button');
    (fromProperty ? property : (heading ?? property))?.focus({ preventScroll: true });
  }
  async function start(value: Form, property = false) {
    if (!form) draft.value = value;
    fromProperty = property;
    dialog = true;
    await tick();
    (first ?? confirmation)?.focus();
  }
  function reapply() {
    if (form?.kind === 'estimate') draft.reapply({ ...form, expected: estimate });
    else if (form?.kind === 'log' && current) draft.reapply({ ...form, version: current.version });
  }
  async function submit() {
    if (blocked || !proposal) return;
    const creating = form?.kind === 'log' && !form.id;
    const result = await save(proposal.input, proposal.send);
    if (result && creating) page = 1;
    if (result) void returnFocus();
    if (result || draft.conflict) await refresh();
  }
</script>

{#if timeCell}
  <Portal to={timeCell}>
    <button
      type="button"
      onclick={openTime}
      disabled={!data && !logs.isError}
      title={writable ? 'Log time' : 'View time entries'}
      class="flex items-center gap-2 min-h-[26px] px-1.5 -ml-1.5 w-full rounded-md hover:bg-hover-strong"
    >
      <span class="sr-only">View time entries · </span>
      {#if data && (data.totalMinutes || estimate)}
        <span class="tabular-nums">
          {duration(data.totalMinutes)}{estimate ? ' of ' + duration(estimate) : ''}
        </span>
        {#if estimate}
          <span
            class="tmb"
            role="progressbar"
            aria-label="Time logged against estimate"
            aria-valuemin={0}
            aria-valuemax={estimate}
            aria-valuenow={Math.min(estimate, data.totalMinutes)}
          >
            <i style:width={Math.min(100, (data.totalMinutes / estimate) * 100) + '%'}></i>
          </span>
        {/if}
      {:else}
        <span class="text-muted-foreground">{writable && data ? 'Log time' : 'View time'}</span>
      {/if}
    </button>
  </Portal>
{/if}
{#if logs.isError}
  <div bind:this={readError} tabindex="-1">
    <ReadError error={logs.error} retry={() => logs.refetch()} />
  </div>
{:else if logs.isPending && !compact}
  <p role="status">Loading time…</p>
{/if}
{#if data && (!compact || data.total > 0 || estimate !== null || form)}
  <div class="mt-4">
    <div class="flex items-center gap-2 flex-wrap">
      <h4 tabindex="-1" bind:this={heading} class="font-medium text-muted-foreground">
        Time ({data.total})
      </h4>
      <span class="grow">
        {duration(data.totalMinutes)} logged · {estimate === null
          ? 'No estimate'
          : duration(estimate) + ' estimated'}
      </span>
      {#if writable && !form}
        <Button
          size="sm"
          variant="ghost"
          onclick={() =>
            start({ kind: 'estimate', expected: estimate, duration: duration(estimate) })}
        >
          <Pencil />Edit estimate
        </Button>
        <Button size="sm" variant="outline" onclick={() => start({ kind: 'log', ...timeFields() })}>
          <Clock />Log time
        </Button>
      {:else if writable && form}
        <Button size="sm" variant="outline" onclick={() => form && start(form)}>
          Resume {form.kind === 'estimate' ? 'estimate' : 'time entry'}
        </Button>
      {/if}
    </div>
    {#if writable && form && dialog}
      <BoardDialog
        width={460}
        title={form.kind === 'delete'
          ? 'Delete time entry'
          : form.kind === 'estimate'
            ? 'Edit estimate'
            : form.id
              ? 'Edit time'
              : 'Log time'}
        description={issueKey +
          ' · ' +
          duration(data.totalMinutes) +
          ' logged' +
          (estimate ? ' of ' + duration(estimate) : '')}
        locked={draft.pending}
        disabled={blocked}
        destructive={form.kind === 'delete'}
        label={form.kind === 'delete'
          ? 'Confirm delete'
          : form.kind === 'estimate'
            ? 'Save estimate'
            : 'Save time'}
        close={() => {
          draft.reset();
          void returnFocus();
        }}
        dismiss={() => {
          if (form?.kind === 'delete') draft.reset();
          void returnFocus();
        }}
        {submit}
      >
        {#if form.kind === 'delete'}
          <p tabindex="-1" bind:this={confirmation}>
            Delete this time entry? This cannot be undone.
          </p>
          {#if current}<p>
              {current.author.name} · {duration(current.minutes)} · {dayLabel(current.workedOn)}
            </p>{/if}
          {#if draft.error}<p role="alert">{failure(draft.error)}</p>{/if}
          {#if changed && !draft.pending}<p role="alert">
              This entry changed. Cancel and review it before deleting.
            </p>{/if}
        {:else}
          <div class="flex flex-wrap gap-2">
            <label class="field flex-1 basis-32">
              {form.kind === 'log' ? 'Duration' : 'Estimate'}
              <input
                type="text"
                bind:this={first}
                placeholder="2h 30m"
                value={form.duration}
                disabled={draft.pending}
                maxlength="64"
                oninput={(event) => {
                  draft.value = { ...form, duration: event.currentTarget.value };
                }}
              />
            </label>
            {#if form.kind === 'log'}
              <label class="field flex-1 basis-36">
                Date
                <DatePicker
                  label="Date"
                  required
                  clearable={false}
                  disabled={draft.pending}
                  bind:value={
                    () => (form?.kind === 'log' ? form.workedOn : ''),
                    (workedOn) => {
                      if (form?.kind === 'log') draft.value = { ...form, workedOn };
                    }
                  }
                />
              </label>
            {/if}
          </div>
          <p class="text-xs text-muted-foreground">
            Use whole minutes, e.g. 2h 30m. Numbers alone mean hours. 1d = 8h, 1w = 5d.
            {form.kind === 'estimate' ? 'Leave blank to clear.' : ''}
          </p>
          {#if form.kind === 'log'}
            <label class="field">
              Note
              <textarea
                rows="2"
                value={form.note}
                disabled={draft.pending}
                oninput={(event) => {
                  if (form?.kind === 'log')
                    draft.value = { ...form, note: event.currentTarget.value };
                }}></textarea>
            </label>
            {#if Array.from(form.note).length > 2000}<p role="alert">
                Use at most 2,000 characters.
              </p>{/if}
          {/if}
          {#if (form.duration || form.kind === 'estimate') && minutesOf(form.duration, form.kind) === undefined}
            <p role="alert">
              Enter {form.kind === 'estimate' ? '0–5,256,000' : '1–525,600'} minutes, using m for minutes.
            </p>
          {/if}
          <Conflict
            pending={draft.pending}
            {refresh}
            {changed}
            error={draft.error}
            conflict={draft.conflict}
            {reapply}
          >
            {#if form.kind === 'estimate'}
              <p>Current estimate: {duration(estimate) || 'None'}</p>
            {:else if current}
              <p>Current entry: {duration(current.minutes)} · {dayLabel(current.workedOn)}</p>
              <p class="whitespace-pre-wrap">{current.note}</p>
            {/if}
          </Conflict>
        {/if}
        {#if missing}
          <p role="alert">This entry is no longer on this page. Check other pages or cancel.</p>
        {/if}
      </BoardDialog>
    {/if}
    <div class="divide-y">
      {#each data.items as entry (entry.id)}
        <div class="py-2">
          <div class="flex items-center flex-wrap gap-2">
            <Avatar person={entry.author} />
            <span class="font-medium">{entry.author.name}</span>
            <time datetime={entry.workedOn} class="text-muted-foreground">
              {dayLabel(entry.workedOn)}
            </time>
            <span class="grow">{duration(entry.minutes)}</span>
            {#if editable(entry) && !form}
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="Edit time"
                title="Edit time"
                onclick={() =>
                  start({
                    kind: 'log',
                    id: entry.id,
                    version: entry.version,
                    ...timeFields(entry)
                  })}
              >
                <Pencil />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="Delete time"
                title="Delete time"
                onclick={() => start({ kind: 'delete', id: entry.id, version: entry.version })}
              >
                <Trash2 />
              </Button>
            {/if}
          </div>
          {#if entry.note}<p class="whitespace-pre-wrap">{entry.note}</p>{/if}
        </div>
      {:else}
        <p class="mt-2 text-muted-foreground">No time logged yet.</p>
      {/each}
    </div>
    <Pager name="time entries" {page} total={data.pageCount} go={(n) => (page = n)} />
  </div>
{/if}

<style>
  .tmb {
    flex: 1;
    max-width: 120px;
    height: 5px;
    border-radius: 3px;
    background: var(--muted);
    overflow: hidden;
  }
  .tmb i {
    display: block;
    height: 100%;
    background: var(--blue);
    border-radius: 3px;
  }
</style>
