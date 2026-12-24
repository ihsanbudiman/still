<script lang="ts">
  import type { Snippet } from 'svelte';
  import { cn } from '$lib/utils.js';

  const TONES = new Set([
    'destructive',
    'orange',
    'amber',
    'blue',
    'green',
    'violet',
    'teal',
    'gray',
    'primary',
    'accent-foreground'
  ]);

  let {
    variant = 'outline',
    tone,
    dot = false,
    class: className,
    children
  }: {
    variant?: 'outline' | 'solid' | 'tinted';
    tone?: string;
    dot?: boolean;
    class?: string;
    children?: Snippet;
  } = $props();

  const toneValue = $derived(
    tone
      ? TONES.has(tone)
        ? `var(--${tone})`
        : tone === 'red'
          ? 'var(--destructive)'
          : tone
      : undefined
  );
</script>

<span
  class={cn(
    'ds-badge',
    variant === 'solid' && 'ds-badge-solid',
    variant === 'tinted' && 'ds-badge-tinted',
    className
  )}
  style:--tone={toneValue}
>
  {#if dot}<i aria-hidden="true"></i>{/if}
  {@render children?.()}
</span>
