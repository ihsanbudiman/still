<script lang="ts">
  import type { Snippet } from 'svelte';
  import { DropdownMenu, buttonVariants, type MenuItem } from '$lib/design-system';

  let {
    label,
    disabled,
    text = false,
    items,
    children
  }: {
    label: string;
    disabled: boolean;
    text?: boolean;
    items: MenuItem[];
    children: Snippet;
  } = $props();
  // Tells the editor that the open menu still belongs to it.
  let holdingFocus = $state(false);
</script>

<DropdownMenu
  {label}
  {disabled}
  {items}
  {children}
  class={buttonVariants({
    variant: 'ghost',
    size: text ? 'sm' : 'icon-sm',
    class: text ? 'pl-[7px] pr-[5px] gap-[3px]' : 'w-[25px]'
  })}
  contentClass="max-h-[min(360px,var(--bits-dropdown-menu-content-available-height))]"
  triggerProps={{ 'data-formatting-menu': holdingFocus || undefined }}
  onOpenChange={(open) => {
    if (open) holdingFocus = true;
  }}
  onClosed={() => (holdingFocus = false)}
/>
