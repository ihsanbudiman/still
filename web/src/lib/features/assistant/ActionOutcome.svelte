<script lang="ts">
  import type { SvelteSet } from 'svelte/reactivity';
  import { Check, ChevronRight, CircleAlert, CircleMinus, X } from '@lucide/svelte';
  import { actionOutcome, outcomeTarget, type ActionChanges } from './action-card';
  import { stepName } from './change-values';
  import type { AssistantAction } from './types';
  import ChangeList from './ChangeList.svelte';

  let {
    action,
    changes,
    shown
  }: { action: AssistantAction; changes: ActionChanges; shown: SvelteSet<string> } = $props();
  const id = $props.id();
  let open = $state(false);
  let references = $state(false);
  const target = $derived(outcomeTarget(action));
  const outcome = $derived(actionOutcome(action));
  const problem = $derived(outcome.state === 'partial' || outcome.state === 'failed');
</script>

{#snippet list(label: string, items: string[])}
  <li>
    <h5>{label}</h5>
    {#if items.length}
      <ul>
        {#each items as item, index (index)}<li>{stepName(item)}</li>{/each}
      </ul>
    {:else}<span class="muted">None</span>{/if}
  </li>
{/snippet}

<div class={['outcome', outcome.state]}>
  <button
    type="button"
    class="line"
    aria-expanded={open}
    aria-controls={id}
    onclick={() => (open = !open)}
  >
    {#if outcome.state === 'done'}<Check class="mark" />
    {:else if outcome.state === 'partial'}<CircleMinus class="mark" />
    {:else if outcome.state === 'failed'}<CircleAlert class="mark" />
    {:else}<X class="mark" />{/if}
    <h4>{action.title}</h4>
    {#if target}<span class="target">{target}</span>{/if}
    <span class="state">{outcome.title}</span>
    <ChevronRight class="chevron" />
  </button>
  <div role="status" class={problem ? 'result' : 'sr-only'}>
    {#if outcome.message}<p>{outcome.message}</p>
    {:else if outcome.state === 'done'}<p>Saved.</p>
    {:else if outcome.state === 'failed'}<p>The action failed.</p>{/if}
    {#if outcome.state === 'partial' || (problem && (outcome.completed.length || outcome.notRun.length))}
      <ul class="split">
        {@render list('Saved', outcome.completed)}
        {@render list('Not saved', outcome.notRun)}
      </ul>
    {/if}
  </div>
  <div {id} class="details" hidden={!open}>
    {#if changes.target && changes.target !== target}<p class="muted">{changes.target}</p>{/if}
    {#if !problem && outcome.message}<p class="muted">{outcome.message}</p>{/if}
    <ChangeList {changes} {shown} {references} />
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
  </div>
</div>

<style>
  .outcome {
    --mark: 22px;
  }
  .line {
    display: flex;
    align-items: center;
    gap: 8px;
    width: calc(100% + 16px);
    height: 28px;
    margin-inline: -8px;
    padding-inline: 8px;
    border-radius: 7px;
    line-height: 18px;
  }
  .line:hover {
    background: var(--hover);
  }
  .line :global(svg) {
    display: block;
    width: 14px;
    height: 14px;
    color: var(--muted-foreground);
  }
  .done .line > :global(.mark) {
    color: var(--green);
  }
  .partial .line > :global(.mark) {
    color: var(--amber);
  }
  .failed .line > :global(.mark) {
    color: var(--destructive);
  }
  .line > :global(.chevron) {
    width: 13px;
    height: 13px;
    margin-left: -3px;
    transition: transform 0.14s;
  }
  .line[aria-expanded='true'] > :global(.chevron) {
    transform: rotate(90deg);
  }
  h4 {
    flex: 0 1 auto;
    overflow: hidden;
    font-weight: 500;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rejected h4,
  .target,
  .state,
  .muted {
    color: var(--muted-foreground);
  }
  .target {
    flex: 1 1 40%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .state {
    flex: none;
    margin-left: auto;
    font-size: 11.5px;
    font-weight: 500;
  }
  .partial .state,
  .failed .state {
    color: var(--foreground);
  }
  .result:not(:empty),
  .details {
    padding: 2px 0 6px var(--mark);
    line-height: 20px;
    overflow-wrap: anywhere;
  }
  .result {
    color: var(--secondary-foreground);
  }
  .split {
    display: grid;
    gap: 6px;
    margin-top: 6px;
  }
  .split > li {
    display: grid;
    grid-template-columns: min(112px, 34%) minmax(0, 1fr);
  }
  h5 {
    color: var(--muted-foreground);
  }
  .split > li:last-child {
    color: var(--foreground);
  }
  .split > li:last-child h5 {
    font-weight: 500;
    color: inherit;
  }
  .details {
    display: grid;
    gap: 8px;
  }
  .details > button {
    justify-self: start;
  }
</style>
