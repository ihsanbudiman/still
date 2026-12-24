<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Popover, buttonVariants } from '$lib/design-system';

  let {
    label,
    name,
    chip = true,
    open = $bindable(false),
    trigger: value,
    children
  }: {
    label: string;
    name: string;
    chip?: boolean;
    open?: boolean;
    trigger: Snippet;
    children: Snippet;
  } = $props();
</script>

<Popover
  {label}
  {children}
  triggerClass={chip
    ? buttonVariants({
        variant: 'outline',
        size: 'sm',
        class: 'max-w-full aria-expanded:bg-muted'
      })
    : 'ds-cell'}
  triggerProps={{ title: label }}
  bind:open
>
  {#snippet trigger()}
    {#if label !== name}<span class="sr-only">{label}: </span>{/if}
    {@render value()}
  {/snippet}
</Popover>
