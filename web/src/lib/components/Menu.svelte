<script lang="ts">
  import type { Snippet } from 'svelte';
  import { DropdownMenu, type MenuItem } from '$lib/design-system';

  let {
    label,
    items,
    children,
    class: className,
    align = 'start'
  }: {
    /** Read before the visible content of the trigger. */
    label?: string;
    items: MenuItem[];
    children: Snippet;
    class?: string;
    align?: 'start' | 'end';
  } = $props();
</script>

<DropdownMenu {items} {align} class={className} triggerProps={{ title: label }}>
  {#if label}<span class="sr-only">{label}</span>{/if}
  {@render children()}
</DropdownMenu>
