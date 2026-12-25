<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Send, Square } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import { characterCount, MAX_MESSAGE, shouldSubmitOnEnter, showCounter } from './composer';

  let {
    value = $bindable(),
    ref = $bindable(null),
    disabled = false,
    canSubmit,
    answering,
    hint,
    send,
    stop,
    context
  }: {
    value: string;
    ref?: HTMLTextAreaElement | null;
    disabled?: boolean;
    canSubmit: boolean;
    answering: boolean;
    /** Why sending waits, such as an undecided action. */
    hint?: string;
    send: () => void;
    stop: () => void;
    context?: Snippet;
  } = $props();

  let composing = $state(false);
  const length = $derived(characterCount(value));

  function keydown(event: KeyboardEvent) {
    if (composing || !shouldSubmitOnEnter(event)) return;
    event.preventDefault();
    send();
  }
</script>

<div class="composer control-group">
  {@render context?.()}
  <textarea
    bind:this={ref}
    bind:value
    rows="2"
    placeholder="Ask anything…"
    aria-label="Message assistant"
    aria-invalid={length > MAX_MESSAGE}
    {disabled}
    onkeydown={keydown}
    oncompositionstart={() => (composing = true)}
    oncompositionend={() => (composing = false)}></textarea>
  <div class="tools">
    {#if showCounter(value)}
      <span class={['counter', { over: length > MAX_MESSAGE }]}>{length} / {MAX_MESSAGE}</span>
    {:else if hint}
      <p class="hint" role="status">{hint}</p>
    {/if}
    {#if answering}
      <Button variant="outline" size="sm" onclick={stop}><Square /><span>Stop</span></Button>
    {:else}
      <Button size="sm" disabled={!canSubmit} onclick={send}><Send /><span>Send</span></Button>
    {/if}
  </div>
</div>

<style>
  .composer {
    padding: 8px 8px 8px 12px;
    border-radius: 9px;
    background: var(--card);
  }
  textarea {
    display: block;
    width: 100%;
    min-height: 44px;
    max-height: 160px;
    padding: 2px 0;
    line-height: 20px;
    resize: none;
    field-sizing: content;
  }
  textarea:focus {
    outline: 0;
  }
  textarea:disabled {
    opacity: 0.6;
  }
  .tools {
    display: flex;
    align-items: end;
    justify-content: flex-end;
    gap: 12px;
    margin-top: 4px;
  }
  .tools :global([data-slot='button']) {
    line-height: 18px;
  }
  .tools :global(svg) {
    display: block;
    width: 13px;
    height: 13px;
  }
  .hint,
  .counter {
    margin-right: auto;
    padding-block: 4px;
    color: var(--muted-foreground);
    font-size: 11.5px;
    line-height: 18px;
  }
  .counter {
    font-variant-numeric: tabular-nums;
  }
  .counter.over {
    color: var(--destructive);
    font-weight: 500;
  }
</style>
