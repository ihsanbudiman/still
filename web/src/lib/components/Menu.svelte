<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { Check } from '@lucide/svelte';
  import Avatar from './Avatar.svelte';
  import type { Person } from '$lib/api/client';
  import { buttonVariants } from './ui/button';

  type Choice = {
    name: string;
    icon?: typeof Check;
    person?: Person;
    selected?: boolean;
    run: () => void;
  };

  let {
    label,
    items,
    children,
    class: className = buttonVariants({ variant: 'ghost' }),
    align = 'start'
  }: {
    label?: string;
    items: Choice[];
    children: Snippet;
    class?: string;
    align?: 'start' | 'end';
  } = $props();

  const itemClass =
    'flex min-h-[30px] cursor-pointer items-center gap-[9px] rounded-md px-2 py-1 outline-none data-highlighted:bg-hover-strong';
</script>

{#snippet choice(item: Choice)}
  {#if item.icon}<item.icon class="text-muted-foreground" />{/if}
  {#if item.person}<Avatar person={item.person} />{/if}
  {item.name}
  {#if item.selected}<Check class="ml-auto" />{/if}
{/snippet}

<DropdownMenu.Root>
  <DropdownMenu.Trigger title={label} class={className}>
    {#if label}<span class="sr-only">{label}</span>{/if}
    {@render children()}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content
      {align}
      loop
      sideOffset={5}
      collisionPadding={8}
      class="z-[60] max-h-[min(400px,var(--bits-dropdown-menu-content-available-height))] min-w-[196px] max-w-[calc(100vw_-_16px)] wrap-anywhere overflow-y-auto rounded-[10px] bg-popover p-1 shadow-popup outline-none"
    >
      {#each items as item}
        {#if item.selected === undefined}
          <DropdownMenu.Item onSelect={item.run} textValue={item.name} class={itemClass}>
            {@render choice(item)}
          </DropdownMenu.Item>
        {:else}
          <DropdownMenu.CheckboxItem
            checked={item.selected}
            onSelect={item.run}
            textValue={item.name}
            class={itemClass}
          >
            {@render choice(item)}
          </DropdownMenu.CheckboxItem>
        {/if}
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
