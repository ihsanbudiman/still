<script lang="ts">
  import type { Snippet } from 'svelte';
  import { cn } from '$lib/utils.js';

  let {
    title,
    description,
    icon,
    actions,
    card = false,
    class: className
  }: {
    title: string;
    description?: string;
    icon?: Snippet;
    actions?: Snippet;
    card?: boolean;
    class?: string;
  } = $props();
</script>

<div class={cn('ds-empty', card && 'ds-empty-card', className)}>
  {#if icon}
    <div class="ds-empty-icon">{@render icon()}</div>
  {/if}
  <h2 class="ds-empty-title">{title}</h2>
  {#if description}<p class="ds-empty-description">{description}</p>{/if}
  {#if actions}
    <div class="ds-empty-actions">{@render actions()}</div>
  {/if}
</div>
