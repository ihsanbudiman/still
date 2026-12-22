<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { Pencil } from '@lucide/svelte';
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
  let input = $state<HTMLInputElement>();
  let trigger = $state<HTMLButtonElement>();
  const changed = $derived(!!draft.value && draft.value.expected !== issue.title);
  async function reset() {
    draft.reset();
    await tick();
    trigger?.focus();
  }
  async function submit(e: SubmitEvent) {
    e.preventDefault();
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
      trigger?.focus();
      await saved(result);
    } else if (draft.conflict) await refresh();
  }
</script>

{#if writable && draft.value}
  <form class="mb-3" onsubmit={submit}>
    <input
      aria-label="Issue title"
      required
      maxlength="255"
      bind:this={input}
      value={draft.value.value}
      oninput={(e) =>
        (draft.value = { expected: draft.value!.expected, value: e.currentTarget.value })}
      disabled={draft.pending}
      class="w-full border rounded-md p-1 text-lg font-semibold"
    />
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
    <div class="flex gap-1 mt-1 justify-end">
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
  <svelte:element
    this={direct ? 'h1' : 'h2'}
    aria-label={issue.title}
    class="mb-3.5 text-[18px] font-semibold leading-[1.35] tracking-[-.015em] text-pretty"
  >
    {#if writable}
      <button
        type="button"
        bind:this={trigger}
        class="group flex items-start gap-2 w-full rounded-md hover:bg-hover py-1"
        aria-label="Edit title: {issue.title}"
        onclick={async () => {
          draft.value = { value: issue.title, expected: issue.title };
          await tick();
          input?.focus();
        }}
      >
        <span class="grow">{issue.title}</span><Pencil class="mt-1 text-muted-foreground" />
      </button>
    {:else}{issue.title}{/if}
  </svelte:element>
{/if}
