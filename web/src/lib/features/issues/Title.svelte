<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import { editIssue, type Issue } from '$lib/api/client';
  import { unavailable } from '../board/configuration';
  import { useWrite } from './write';
  import Conflict from './Conflict.svelte';
  let {
    issue,
    direct,
    projectId,
    writable,
    refresh,
    saved
  }: {
    issue: Issue;
    direct: boolean;
    projectId: string;
    writable: boolean;
    refresh: () => Promise<void>;
    saved: (result: Issue) => Promise<void>;
  } = $props();
  const { draft, save } = untrack(() =>
    useWrite<{ value: string; expected: string }, Issue>(projectId, issue.id, 'title')
  );
  let editing = $state(false);
  let value = $state('');
  let expected = $state('');
  let version = $state(0);
  let attempted = $state('');
  let syncing = $state(false);
  let active = true;
  let timer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => {
    clearTimeout(timer);
    if (editing && data && trimmed && !changed && !draft.pending && !syncing && writable)
      void flush();
    active = false;
  });
  let input = $state<HTMLTextAreaElement>();
  let width = $state(0);
  let trigger = $state<HTMLButtonElement>();
  const trimmed = $derived(value.trim());
  const change = $derived(
    editing && trimmed ? { field: 'title' as const, expected, value: trimmed } : undefined
  );
  const data = $derived(change ? { changes: [change] } : undefined);
  const key = $derived(data ? JSON.stringify(data) : '');
  const retry = $derived(!!data && draft.retrying(data));
  const changed = $derived(
    editing && !syncing && expected !== issue.title && !(data && draft.retrying(data))
  );
  // Let long titles wrap at the same width in both reading and editing mode.
  $effect(() => {
    void value;
    if (!input || !width || !editing) return;
    input.style.height = 'auto';
    input.style.height = input.scrollHeight + 'px';
  });
  // Leaving by clicking elsewhere keeps focus and scroll where the click put them.
  async function close(refocus = true) {
    editing = false;
    draft.reset();
    attempted = '';
    await tick();
    if (refocus) trigger?.focus({ preventScroll: true });
  }
  async function flush(retryExact = false, leaving = false) {
    if (!editing || !data || !trimmed || changed || draft.pending || syncing || !writable) return;
    if (trimmed === expected) {
      await close(!leaving);
      return;
    }
    if (draft.error && !retryExact && key === attempted) return;
    const snapshotVersion = version;
    const request = data;
    attempted = key;
    const result = await save(request, (token) => editIssue(issue.id, request, token));
    if (!active) {
      // The panel closed while saving. Other views still show the previous title.
      if (result) await saved(result);
      return;
    }
    if (result) {
      attempted = '';
      if (version === snapshotVersion) {
        editing = false;
        await tick();
        if (document.activeElement === document.body) trigger?.focus({ preventScroll: true });
        await saved(result);
      } else {
        expected = result.title;
        syncing = true;
        try {
          await saved(result);
        } finally {
          syncing = false;
        }
      }
    } else if (draft.conflict || unavailable(draft.error)) await refresh();
  }
  $effect(() => {
    const inputKey = key;
    const ready =
      editing &&
      !!data &&
      trimmed !== expected &&
      !changed &&
      !draft.pending &&
      !syncing &&
      writable;
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (inputKey === attempted || draft.conflict)) return;
    timer = setTimeout(() => void flush(), 500);
    return () => clearTimeout(timer);
  });
  function reapply() {
    if (draft.pending) return;
    draft.reset();
    attempted = '';
    expected = issue.title;
    version++;
  }
  async function start() {
    editing = true;
    value = issue.title;
    expected = issue.title;
    version++;
    attempted = '';
    await tick();
    input?.focus();
  }
</script>

{#if writable && editing}
  <form
    class="mb-3"
    onsubmit={(event) => {
      event.preventDefault();
      void flush();
    }}
  >
    <textarea
      aria-label="Issue title"
      rows="1"
      required
      maxlength="255"
      bind:this={input}
      bind:clientWidth={width}
      {value}
      onkeydown={(event) => {
        if (event.isComposing || !['Escape', 'Enter'].includes(event.key)) return;
        event.preventDefault();
        event.stopPropagation();
        if (event.key === 'Enter') void flush();
        else if (!draft.pending) void close();
      }}
      oninput={(event) => {
        const field = event.currentTarget;
        if (field.value.includes('\n')) {
          const caret = field.selectionStart;
          field.value = field.value.replaceAll('\n', ' ');
          field.setSelectionRange(caret, caret);
        }
        value = field.value;
        version++;
      }}
      onblur={() => {
        if (draft.pending) return;
        if (!value.trim()) void close(false);
        else void flush(false, true);
      }}
      class="title editing inline-title-framed"></textarea>
    {#if draft.pending}<p role="status" class="sr-only">Saving…</p>{/if}
    <Conflict
      pending={draft.pending}
      {refresh}
      {changed}
      error={draft.error}
      conflict={draft.conflict}
      retry={retry ? () => void flush(true) : undefined}
      {reapply}
    >
      Current title: {issue.title}
    </Conflict>
  </form>
{:else}
  <svelte:element this={direct ? 'h1' : 'h2'} aria-label={issue.title} class="title mb-3.5">
    {#if writable}
      <button
        type="button"
        bind:this={trigger}
        class="trigger"
        aria-label="Edit title: {issue.title}"
        onclick={() => void start()}
      >
        {issue.title}
      </button>
    {:else}{issue.title}{/if}
  </svelte:element>
{/if}

<style>
  .title {
    font-size: var(--issue-title, 18px);
    font-weight: 600;
    line-height: 1.35;
    letter-spacing: -0.015em;
    text-wrap: pretty;
  }
  .trigger,
  .editing {
    display: block;
    width: calc(100% + 12px);
    padding: 3px 6px;
    margin: -3px -6px;
    border-radius: 6px;
  }
  .trigger:hover {
    background: var(--hover);
    cursor: text;
  }
  .editing {
    resize: none;
    max-height: 38dvh;
    overflow-wrap: anywhere;
  }
</style>
