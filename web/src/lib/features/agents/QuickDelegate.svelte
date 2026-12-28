<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { Check } from '@lucide/svelte';
  import { request, type Issue, type ProjectAgent } from '$lib/api/client';
  import { Button } from '$lib/design-system';
  import { failure } from '$lib/state/requests';
  import { useProjectRefresh } from '$lib/state/board-updates';
  import { useWrite } from '../issues/write';
  import AgentAvatar from './AgentAvatar.svelte';
  import AgentPrompt from './AgentPrompt.svelte';
  import {
    delegateInput,
    promptProblem,
    type DelegateIssueInput,
    type IssueDelegation
  } from './delegation';

  let {
    projectId,
    issue,
    agents,
    close,
    feedback
  }: {
    projectId: string;
    issue: Issue;
    agents: ProjectAgent[];
    close: () => void;
    feedback: (message: string) => void;
  } = $props();
  const { draft, save, refresh } = untrack(() => ({
    ...useWrite<DelegateIssueInput, IssueDelegation>(projectId, issue.id, 'delegation-delegate'),
    refresh: useProjectRefresh(projectId)
  }));
  let chosen = $state(untrack(() => agents[0]?.id));
  const agent = $derived(agents.find((item) => item.id === chosen) ?? agents[0]);
  let prompt = $state('');
  let error = $state('');
  let open = true;
  onDestroy(() => (open = false));

  async function delegate() {
    if (!agent || draft.pending) return;
    error = promptProblem(prompt);
    if (error) return;
    const { id } = issue;
    const name = agent.name;
    const report = feedback;
    const input = delegateInput(agent.id, prompt);
    const result = await save(input, (retryKey) =>
      request<IssueDelegation>('/api/v1/issues/{id}/delegation', {
        method: 'POST',
        path: { id },
        data: input,
        retryKey
      })
    );
    if (!result) {
      error = failure(draft.error);
      return;
    }
    // The menu may have closed, or another one opened, while the request ran.
    if (open) close();
    report(`${issue.key} delegated to ${name}.`);
    await refresh();
  }
</script>

<div role="group" aria-label="Agent">
  {#each agents as item (item.id)}
    <button
      type="button"
      class="ds-option"
      aria-pressed={item.id === agent?.id}
      disabled={draft.pending}
      onclick={() => (chosen = item.id)}
    >
      <AgentAvatar name={item.name} color={item.avatarColor} size={18} />
      <span class="min-w-0 wrap-anywhere">{item.name}</span>
      {#if item.id === agent?.id}<Check class="ml-auto" />{/if}
    </button>
  {:else}
    <p class="p-2" role="status">No active agents</p>
  {/each}
</div>
<form
  class="grid gap-2 p-2"
  onsubmit={(event) => {
    event.preventDefault();
    void delegate();
  }}
>
  <div><AgentPrompt bind:value={prompt} disabled={draft.pending} /></div>
  {#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
  <div class="flex justify-end gap-2">
    <Button variant="ghost" onclick={close}>Cancel</Button>
    <Button type="submit" disabled={!agent || draft.pending}>
      {draft.pending ? 'Delegating…' : 'Delegate'}
    </Button>
  </div>
</form>
