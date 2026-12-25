<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { AssistantStep } from './types';
  import Markdown from './Markdown.svelte';
  import StepLine from './StepLine.svelte';

  let {
    role,
    text,
    steps = [],
    waiting = false,
    children
  }: {
    role: 'user' | 'assistant';
    text: string;
    steps?: AssistantStep[];
    /** Nothing has arrived for this answer yet. */
    waiting?: boolean;
    children?: Snippet;
  } = $props();
</script>

{#if role === 'user'}
  <div class="question">{text}</div>
{:else}
  <div class="answer">
    <StepLine {steps} />
    {#if text}<Markdown {text} />
    {:else if waiting && !steps.length}<p class="waiting" aria-hidden="true">Thinking…</p>{/if}
    {@render children?.()}
  </div>
{/if}

<style>
  .question {
    align-self: flex-end;
    max-width: 86%;
    padding: 7px 11px;
    border-radius: 9px;
    background: var(--muted);
    line-height: 20px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .answer {
    display: grid;
    gap: 8px;
  }
  .waiting {
    color: var(--muted-foreground);
    line-height: 24px;
  }
</style>
