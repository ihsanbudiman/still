<script lang="ts">
  import { tick } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { LoaderCircle } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import {
    approveBlocked,
    confirmQuestion,
    isDecidedStatus,
    presentChanges,
    riskLabel
  } from './action-card';
  import type { ActionDecision, AssistantAction } from './types';
  import ActionOutcome from './ActionOutcome.svelte';
  import ChangeList from './ChangeList.svelte';

  let {
    action,
    busy = false,
    error,
    onDecide,
    onRetry
  }: {
    action: AssistantAction;
    busy?: boolean;
    error?: string;
    onDecide: (actionId: string, decision: ActionDecision) => Promise<boolean>;
    onRetry: () => void;
  } = $props();

  const id = $props.id();
  const shown = new SvelteSet<string>();
  let references = $state(false);
  let deciding = $state<ActionDecision | null>(null);
  let confirming = $state(false);
  let approveButton = $state<HTMLButtonElement | null>(null);
  let cancelButton = $state<HTMLButtonElement | null>(null);

  const high = $derived(action.risk === 'high');
  const pending = $derived(action.status === 'pending');
  const working = $derived(busy || deciding !== null);
  // Another tab may still be running it, or the server stopped halfway.
  const unfinished = $derived(action.status === 'running' && !working);
  const blocked = $derived(approveBlocked(action, shown));
  const changes = $derived(presentChanges(action));

  async function decide(decision: ActionDecision) {
    if (working || !(pending || unfinished)) return;
    deciding = decision;
    try {
      await onDecide(action.id, decision);
    } finally {
      deciding = null;
    }
  }

  async function approve() {
    if (working || blocked) return;
    if (high) {
      confirming = true;
      await tick();
      cancelButton?.focus();
      return;
    }
    await decide('approve');
  }

  async function cancelConfirm() {
    confirming = false;
    await tick();
    approveButton?.focus();
  }
</script>

{#snippet referenceToggle()}
  {#if changes.references.length}
    <button
      type="button"
      class="ds-text-button quiet"
      aria-expanded={references}
      onclick={() => (references = !references)}
    >
      {references ? 'Hide' : 'Show'} IDs and versions
    </button>
  {/if}
{/snippet}

<article aria-label={'Proposed action: ' + action.title}>
  {#if isDecidedStatus(action.status)}
    <ActionOutcome {action} {changes} {shown} />
  {:else}
    <div class="card">
      <header>
        <h4>{action.title}</h4>
        {#if pending}<span class={['risk', { high }]}>{riskLabel(action)}</span>{/if}
      </header>
      {#if changes.target}<p class="target">{changes.target}</p>{/if}
      {#if changes.rows.length || (references && changes.references.length)}
        <div class="changes"><ChangeList {changes} {shown} {references} /></div>
      {/if}
      {#if error}
        <p role="alert" class="error">
          {error}
          <button type="button" class="ds-text-button" onclick={onRetry}>Retry</button>
        </p>
      {/if}
      {#if unfinished}
        <p class="note blocked">
          This change did not report back. It may still be running, or it was interrupted.
        </p>
        <div class="footer">
          {@render referenceToggle()}
          <span class="buttons">
            <Button variant="outline" size="sm" onclick={() => decide('reject')}>Close</Button>
            <Button size="sm" onclick={() => decide('approve')}>Check again</Button>
          </span>
        </div>
      {:else if !pending}
        <div class="footer">
          {@render referenceToggle()}
          <p role="status" class="running"><LoaderCircle class="animate-spin" />Running…</p>
        </div>
      {:else if confirming}
        <div class="confirm" role="group" aria-label="Confirm high impact action">
          <p class="question">{confirmQuestion(action)}</p>
          <p class="note">This is hard to undo.</p>
          <div class="footer">
            {@render referenceToggle()}
            <span class="buttons">
              <Button
                variant="outline"
                size="sm"
                bind:ref={cancelButton}
                disabled={working}
                onclick={cancelConfirm}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                size="sm"
                disabled={working || blocked}
                onclick={() => decide('approve')}
              >
                {deciding === 'approve' ? 'Approving…' : 'Confirm'}
              </Button>
            </span>
          </div>
        </div>
      {:else}
        {#if blocked}
          <p id={id + '-blocked'} class="note blocked">Show all of the text to approve.</p>
        {/if}
        <div class="footer">
          {@render referenceToggle()}
          <span class="buttons">
            <Button variant="outline" size="sm" disabled={working} onclick={() => decide('reject')}>
              {deciding === 'reject' ? 'Rejecting…' : 'Reject'}
            </Button>
            <Button
              variant={high ? 'destructive' : 'default'}
              size="sm"
              bind:ref={approveButton}
              disabled={working || blocked}
              title={blocked ? 'Show every shortened change first' : undefined}
              aria-describedby={blocked ? id + '-blocked' : undefined}
              onclick={approve}
            >
              {deciding === 'approve' ? 'Approving…' : 'Approve'}
            </Button>
          </span>
        </div>
      {/if}
    </div>
  {/if}
</article>

<style>
  /* Decided actions read as one list. */
  article:has(> :global(.outcome)) + :global(article:has(> .outcome)) {
    margin-top: -6px;
  }
  .card {
    margin-top: 4px;
    padding: 12px 14px;
    border-radius: 9px;
    background: var(--card);
    box-shadow: var(--raised);
  }
  header {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
  }
  h4 {
    font-weight: 600;
    line-height: 20px;
  }
  .risk {
    flex: none;
    font-size: 11.5px;
    font-weight: 500;
    line-height: 20px;
    color: var(--muted-foreground);
  }
  .risk.high {
    color: var(--destructive);
  }
  .target {
    color: var(--secondary-foreground);
    line-height: 20px;
    overflow-wrap: anywhere;
  }
  .changes,
  .confirm {
    margin-top: 10px;
    padding-top: 10px;
    border-top: 1px solid var(--border-subtle);
  }
  .question {
    font-weight: 600;
    line-height: 20px;
    overflow-wrap: anywhere;
  }
  .note {
    color: var(--muted-foreground);
    line-height: 20px;
  }
  .blocked {
    margin-top: 10px;
  }
  .error {
    margin-top: 10px;
    color: var(--destructive);
    overflow-wrap: anywhere;
  }
  .footer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    min-height: 26px;
    margin-top: 12px;
  }
  .blocked + .footer {
    margin-top: 6px;
  }
  .buttons {
    display: flex;
    gap: 8px;
    margin-left: auto;
  }
  .running {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
    color: var(--muted-foreground);
    line-height: 18px;
  }
  .running :global(svg) {
    width: 13px;
    height: 13px;
  }
</style>
