<script lang="ts">
  import { Bot, X } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import type { AgentTriggerResult } from '$lib/api/client';

  let { result, dismiss }: { result: AgentTriggerResult; dismiss: () => void } = $props();
  const skipped = $derived(result.status === 'skipped');
  // Nothing happened after a skipped mention, so keep the reason until dismissed.
  $effect(() => {
    if (skipped) return;
    const timer = setTimeout(dismiss, 8000);
    return () => clearTimeout(timer);
  });
</script>

<div class={['notice', { skipped }]}>
  <Bot class="size-3.5 flex-none" aria-hidden="true" />
  <span class="grow min-w-0 wrap-anywhere" role="status">{result.message}</span>
  <Button variant="ghost" size="icon-sm" aria-label="Dismiss agent message" onclick={dismiss}>
    <X />
  </Button>
</div>

<style>
  .notice {
    --notice-color: var(--green);
    display: flex;
    align-items: center;
    gap: 8px;
    margin-block: 6px;
    padding: 2px 4px 2px 10px;
    border-radius: 7px;
    background: color-mix(in oklab, var(--notice-color) 12%, var(--card));
    font-size: 12.5px;
  }
  .skipped {
    --notice-color: var(--amber);
  }
</style>
