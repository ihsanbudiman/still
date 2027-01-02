<script lang="ts">
  import { sprintLabel } from '$lib/sprint-name';
  import { tick, untrack } from 'svelte';
  import {
    ArrowUpDown,
    Bot,
    Calendar,
    Check,
    CircleDot,
    CircleUserRound,
    Copy,
    Flag,
    Hash,
    Link,
    Maximize2,
    PanelRight,
    Pause,
    Play,
    Plus,
    RefreshCw,
    Trash2,
    User
  } from '@lucide/svelte';
  import { request, type IssueOptions, type IssueRef, type ScalarValue } from '$lib/api/client';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { Avatar, Button, DatePicker } from '$lib/design-system';
  import { priorities, label } from '$lib/features/board/options';
  import PriorityMark from '$lib/features/board/PriorityMark.svelte';
  import StatusMark from '$lib/features/board/StatusMark.svelte';
  import {
    canPlan,
    currentValue,
    fieldNames,
    type Target,
    type Action,
    type Field,
    type Picker
  } from './rows';
  import QuickDelegate from '$lib/features/agents/QuickDelegate.svelte';
  import Popup from './Popup.svelte';

  let {
    target,
    options,
    userId,
    canWrite,
    openIssue,
    createIssue,
    move,
    refresh,
    close,
    submit,
    feedback
  }: {
    target: Target;
    options: IssueOptions;
    userId: string;
    canWrite: boolean;
    openIssue: (key: string) => void;
    createIssue?: (parent?: IssueRef) => void;
    move?: () => void;
    refresh: () => Promise<void>;
    close: () => void;
    submit: (action: Action) => void;
    feedback: (message: string) => void;
  } = $props();
  const { issues, anchor, bulk } = untrack(() => target);
  const first = issues[0];
  const subject = bulk ? `${issues.length} selected` : first.key;
  let picker = $state(untrack(() => target.picker));
  const title = $derived(
    (picker === 'more'
      ? 'Actions'
      : picker === 'delete'
        ? 'Delete'
        : picker === 'delegate'
          ? 'Delegate'
          : fieldNames[picker]) +
      ' · ' +
      subject
  );
  const agents = $derived((options.agents ?? []).filter((agent) => !agent.paused));
  let date = $state(issues.every((i) => i.dueDate === first.dueDate) ? (first.dueDate ?? '') : '');
  let search = $state('');
  let holding = $state(false);
  let panel = $state<HTMLDivElement>();
  const path = '/issue/' + encodeURIComponent(first.key);
  function all(field: Field, value: ScalarValue) {
    return issues.every((i) => currentValue(i, field) === value);
  }
  function edit(field: Field, value: ScalarValue) {
    if (all(field, value)) close();
    else submit({ kind: 'edit', change: { field, value } });
  }
  async function show(next: Picker) {
    picker = next;
    await tick();
    panel?.querySelector<HTMLElement>('input,button')?.focus();
  }
  async function copy(text: string, message: string) {
    close();
    try {
      await navigator.clipboard.writeText(text);
      feedback(message);
    } catch {
      feedback('Could not copy. Check clipboard access.');
    }
  }
  async function launch(action: () => void) {
    close();
    await tick();
    action();
  }
  async function toggleHold() {
    if (bulk || holding) return;
    holding = true;
    try {
      const held = !first.agentHeld;
      await request('/api/v1/issues/{id}/agent-hold', {
        method: 'PUT',
        path: { id: first.id },
        data: { held },
        retryKey: newRetryKey()
      });
      close();
      feedback(held ? `Held agents on ${first.key}.` : `Released agent hold on ${first.key}.`);
      await refresh();
    } catch (error) {
      feedback(failure(error));
    } finally {
      holding = false;
    }
  }
</script>

<Popup {anchor} {title} {close}>
  <div bind:this={panel}>
    {#if picker === 'more'}
      <button class="ds-option" onclick={() => launch(() => openIssue(first.key))}>
        <PanelRight />Open
      </button>
      <a class="ds-option" href={path}><Maximize2 />Open full view</a>
      {#if canWrite}
        <hr />
        {#if move}
          <button class="ds-option" onclick={() => launch(move)}><ArrowUpDown />Move</button>
        {/if}
        <button class="ds-option" onclick={() => show('columnId')}><CircleDot />Status</button>
        <button class="ds-option" onclick={() => show('assigneeId')}><User />Assignee</button>
        {#if canPlan(first)}
          <button class="ds-option" onclick={() => show('sprintId')}><RefreshCw />Sprint</button>
        {/if}
        <button class="ds-option" onclick={() => show('priority')}><Flag />Priority</button>
        <button class="ds-option" onclick={() => show('dueDate')}><Calendar />Due date</button>
        {#if first.assignee?.id !== userId}
          <button class="ds-option" onclick={() => edit('assigneeId', userId)}>
            <CircleUserRound />Assign to me
          </button>
        {/if}
        <button class="ds-option" onclick={() => edit('flagged', !first.flagged)}>
          <Flag />{first.flagged ? 'Remove flag' : 'Add flag'}
        </button>
        {#if !bulk}
          <button class="ds-option" disabled={holding} onclick={() => void toggleHold()}>
            {#if first.agentHeld}<Play />{:else}<Pause />{/if}
            {first.agentHeld ? 'Release agent hold' : 'Hold for agents'}
          </button>
        {/if}
        {#if !bulk && agents.length}
          <button class="ds-option" onclick={() => show('delegate')}>
            <Bot />Delegate to agent
          </button>
        {/if}
        {#if createIssue && first.type !== 'subtask'}
          <button class="ds-option" onclick={() => launch(() => createIssue?.(first))}>
            <Plus />Add child issue
          </button>
        {/if}
      {/if}
      <hr />
      <button class="ds-option" onclick={() => copy(first.key, 'Key copied')}>
        <Hash />Copy key
      </button>
      <button class="ds-option" onclick={() => copy(location.origin + path, 'Link copied')}>
        <Link />Copy link
      </button>
      {#if canWrite}
        <button class="ds-option" onclick={() => submit({ kind: 'duplicate' })}>
          <Copy />Duplicate
        </button>
        <button
          class="ds-option text-destructive [&_svg]:text-destructive"
          onclick={() => show('delete')}
        >
          <Trash2 />Delete
        </button>
      {/if}
    {:else if picker === 'delegate'}
      <QuickDelegate projectId={options.project.id} issue={first} {agents} {close} {feedback} />
    {:else if picker === 'delete'}
      <p class="p-2 wrap-anywhere">
        Delete {bulk
          ? `${issues.length} selected ${issues.length === 1 ? 'issue' : 'issues'}`
          : first.key} and all their child issues, including those hidden by filters?
      </p>
      <div class="flex justify-end gap-2 p-2">
        <Button variant="ghost" onclick={close}>Cancel</Button>
        <Button variant="destructive" onclick={() => submit({ kind: 'delete' })}>Delete</Button>
      </div>
    {:else if picker === 'dueDate'}
      <form
        class="p-2"
        onsubmit={(e) => {
          e.preventDefault();
          edit('dueDate', date || null);
        }}
      >
        <label class="field">
          Due date
          <DatePicker label="Due date" bind:value={date} required clearable={false} />
        </label>
        <div class="mt-3 flex justify-end gap-2">
          <Button variant="ghost" onclick={() => edit('dueDate', null)}>Clear date</Button>
          <Button type="submit">Apply</Button>
        </div>
      </form>
    {:else if picker === 'columnId'}
      {#each options.columns as column (column.id)}
        <button
          class="ds-option"
          aria-pressed={all('columnId', column.id)}
          onclick={() => edit('columnId', column.id)}
        >
          <StatusMark {column} />{column.name}{#if all('columnId', column.id)}<Check
              class="ml-auto"
            />{/if}
        </button>
      {/each}
    {:else if picker === 'priority'}
      {#each priorities as priority}
        <button
          class="ds-option"
          aria-pressed={all('priority', priority)}
          onclick={() => edit('priority', priority)}
        >
          <PriorityMark {priority} />{label(priority)}{#if all('priority', priority)}<Check
              class="ml-auto"
            />{/if}
        </button>
      {/each}
    {:else if picker === 'sprintId'}
      <input
        type="search"
        aria-label="Search sprints"
        bind:value={search}
        class="ds-popover-search"
        placeholder="Search sprints"
      />
      {#each [null, ...options.sprints.filter((s) => s.state !== 'completed')].filter( (s) => (s?.name ?? 'Backlog')
            .toLowerCase()
            .includes(search.trim().toLowerCase()) ) as sprint (sprint?.id)}
        {const id = $derived(sprint?.id ?? null)}
        <button
          class="ds-option"
          aria-pressed={all('sprintId', id)}
          onclick={() => edit('sprintId', id)}
        >
          <RefreshCw /><span class="min-w-0 wrap-anywhere">
            {sprint ? sprintLabel(sprint.name) : 'Backlog'}
          </span>
          {#if sprint?.state === 'active'}<span class="text-muted-foreground text-xs">
              Active
            </span>{/if}
          {#if all('sprintId', id)}<Check class="ml-auto" />{/if}
        </button>
      {:else}
        <p class="p-2" role="status">No matching sprints</p>
      {/each}
    {:else if picker === 'assigneeId'}
      <input
        type="search"
        aria-label="Search people"
        bind:value={search}
        class="ds-popover-search"
        placeholder="Search people"
      />
      {#each [null, ...options.people].filter((p) => (p?.name ?? 'Unassigned')
          .toLowerCase()
          .includes(search.trim().toLowerCase())) as person (person?.id)}
        {const id = $derived(person?.id ?? null)}
        <button
          class="ds-option"
          aria-pressed={all('assigneeId', id)}
          onclick={() => edit('assigneeId', id)}
        >
          <Avatar {person} />{person?.name ?? 'Unassigned'}{#if all('assigneeId', id)}<Check
              class="ml-auto"
            />{/if}
        </button>
      {:else}
        <p class="p-2" role="status">No matching people</p>
      {/each}
    {/if}
  </div>
</Popup>

<style>
  button,
  a {
    overflow-wrap: anywhere;
  }
</style>
