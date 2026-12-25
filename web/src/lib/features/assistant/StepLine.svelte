<script lang="ts">
  import { Check, ChevronRight, CircleX, LoaderCircle } from '@lucide/svelte';
  import type { AssistantStep } from './types';

  let { steps }: { steps: AssistantStep[] } = $props();
  const failed = $derived(steps.filter((step) => step.status === 'failed').length);
  const running = $derived(steps.findLast((step) => step.status === 'running'));
</script>

{#snippet mark(status: AssistantStep['status'])}
  {#if status === 'failed'}<CircleX class="failed" />
  {:else if status === 'running'}<LoaderCircle class="animate-spin" />
  {:else}<Check />{/if}
{/snippet}

{#snippet step(item: AssistantStep)}
  {@render mark(item.status)}
  <span class="title">{item.title}</span>
  {#if item.status === 'failed'}<span class="failed">Failed</span>
  {:else}<span class="sr-only">{item.status === 'running' ? 'Running' : 'Done'}</span>{/if}
{/snippet}

{#if steps.length === 1}
  <p class="line">{@render step(steps[0])}</p>
{:else if steps.length}
  <details>
    <summary class="line">
      {#if running}{@render mark('running')}{:else}<ChevronRight class="chevron" />{/if}
      <span class="title">{running ? running.title : `${steps.length} steps`}</span>
      {#if failed}<span class="failed">{failed} failed</span>{/if}
    </summary>
    <ul>
      {#each steps as item, index (index)}<li class="line">{@render step(item)}</li>{/each}
    </ul>
  </details>
{/if}

<style>
  .line {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 24px;
    color: var(--muted-foreground);
    line-height: 18px;
  }
  .line :global(svg) {
    display: block;
    width: 14px;
    height: 14px;
  }
  .line :global(.chevron) {
    transition: transform 0.14s;
  }
  summary {
    width: fit-content;
    max-width: 100%;
    list-style: none;
    border-radius: 6px;
    cursor: pointer;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  summary:hover {
    color: var(--foreground);
  }
  details[open] .line :global(.chevron) {
    transform: rotate(90deg);
  }
  .title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  span.failed {
    flex: none;
  }
  .line :global(.failed) {
    color: var(--destructive);
  }
  ul {
    padding-left: 22px;
  }
</style>
