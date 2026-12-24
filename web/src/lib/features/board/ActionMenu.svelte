<script lang="ts" module>
  export type { MenuItem as MenuAction } from '$lib/design-system';
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import { DropdownMenu, type MenuItem } from '$lib/design-system';

  let {
    label,
    class: className,
    items,
    children,
    align = 'end',
    expanded = $bindable(false),
    trigger = $bindable(null),
    restore,
    editing = false,
    onClosed
  }: {
    label: string;
    class: string;
    items: MenuItem[];
    children: Snippet;
    align?: 'start' | 'end';
    expanded?: boolean;
    trigger?: HTMLButtonElement | null;
    restore?: () => void;
    editing?: boolean;
    onClosed?: () => void;
  } = $props();
</script>

<DropdownMenu
  {label}
  {items}
  {align}
  {restore}
  {onClosed}
  {children}
  class={className}
  sideOffset={4}
  contentClass="max-h-[min(80dvh,var(--bits-dropdown-menu-content-available-height))] max-w-[min(320px,100vw_-_16px)]"
  triggerProps={{ 'data-board-editing': editing || undefined }}
  bind:open={expanded}
  bind:ref={trigger}
/>
