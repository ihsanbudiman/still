<script lang="ts">
  import type { Snippet } from 'svelte';
  import { cn } from '$lib/utils.js';

  let {
    tone = 'blue',
    compact = false,
    icon,
    children,
    class: className
  }: {
    tone?: 'blue' | 'amber' | 'green' | 'destructive';
    compact?: boolean;
    icon?: Snippet;
    children?: Snippet;
    class?: string;
  } = $props();
</script>

<div
  class={cn('ds-callout', compact && 'ds-callout-compact', className)}
  style:--tone={`var(--${tone})`}
>
  {#if icon}{@render icon()}{/if}
  <div class="ds-callout-body">{@render children?.()}</div>
</div>
