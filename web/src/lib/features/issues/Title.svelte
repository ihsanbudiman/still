<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { editIssue, type Issue } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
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
  let input = $state<HTMLTextAreaElement>();
  let width = $state(0);
  let trigger = $state<HTMLButtonElement>();
  const changed = $derived(!!draft.value && draft.value.expected !== issue.title);
  // Let long titles wrap at the same width in both reading and editing mode.
  $effect(() => {
    if (!input || !width || !draft.value) return;
    input.style.height = 'auto';
    input.style.height = input.scrollHeight + 'px';
  });
  async function reset() {
    draft.reset();
    await tick();
    trigger?.focus();
  }
  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const form = e.currentTarget as HTMLFormElement;
    if (!draft.value || !draft.value.value.trim() || changed || draft.pending) return;
    const change = {
      field: 'title' as const,
      expected: draft.value.expected,
      value: draft.value.value.trim()
    };
    if (change.expected === change.value) return reset();
    const data = { changes: [change] };
    const result = await save(data, (key) => editIssue(issue.id, data, key));
    if (result) {
      await tick();
      if (document.activeElement === document.body || form.contains(document.activeElement))
        trigger?.focus({ preventScroll: true });
      await saved(result);
    } else if (draft.conflict) await refresh();
  }
</script>

{#if writable && draft.value}
  <form class="mb-3" onsubmit={submit}>
    <textarea
      aria-label="Issue title"
      rows="1"
      required
      maxlength="255"
      bind:this={input}
      bind:clientWidth={width}
      value={draft.value.value}
      onkeydown={(event) => {
        if (event.isComposing || draft.pending || !['Escape', 'Enter'].includes(event.key)) return;
        event.preventDefault();
        event.stopPropagation();
        if (event.key === 'Enter') event.currentTarget.form?.requestSubmit();
        else void reset();
      }}
      oninput={(e) => {
        const field = e.currentTarget;
        if (field.value.includes('\n')) {
          const caret = field.selectionStart;
          field.value = field.value.replaceAll('\n', ' ');
          field.setSelectionRange(caret, caret);
        }
        draft.value = { expected: draft.value!.expected, value: field.value };
      }}
      disabled={draft.pending}
      class="title editing inline-title"></textarea>
    <Conflict
      pending={draft.pending}
      {refresh}
      {changed}
      error={draft.error}
      conflict={draft.conflict}
      reapply={() => draft.reapply({ expected: issue.title, value: draft.value!.value })}
    >
      Current title: {issue.title}
    </Conflict>
    <div class="flex gap-1 mt-2.5 justify-end">
      <Button variant="ghost" size="sm" disabled={draft.pending} onclick={reset}>Cancel</Button>
      <Button
        size="sm"
        type="submit"
        disabled={draft.pending || changed || !draft.value.value.trim()}
      >
        Save title
      </Button>
    </div>
  </form>
{:else}
  <svelte:element this={direct ? 'h1' : 'h2'} aria-label={issue.title} class="title mb-3.5">
    {#if writable}
      <button
        type="button"
        bind:this={trigger}
        class="trigger"
        aria-label="Edit title: {issue.title}"
        onclick={async () => {
          draft.value = { value: issue.title, expected: issue.title };
          await tick();
          input?.focus();
        }}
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
  .editing:focus {
    box-shadow: 0 0 0 1px var(--accent-foreground);
  }
  .editing {
    resize: none;
    max-height: 38dvh;
    overflow-wrap: anywhere;
  }
</style>
