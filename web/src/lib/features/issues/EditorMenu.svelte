<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import { Check } from '@lucide/svelte';
  import type { Snippet } from 'svelte';
  import { buttonVariants } from '$lib/components/ui/button';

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
    items: { name: string; icon?: typeof Check; active?: boolean; run: () => void }[];
    children: Snippet;
  } = $props();
  let selected = false;
  let holdingFocus = $state(false);
  const option =
    'flex min-h-[30px] items-center gap-[9px] cursor-pointer rounded-md px-2 py-1 outline-none data-highlighted:bg-hover-strong';
  function choose(item: (typeof items)[number]) {
    selected = true;
    item.run();
  }
</script>

<DropdownMenu.Root
  onOpenChange={(open) => {
    if (open) holdingFocus = true;
  }}
>
  <DropdownMenu.Trigger
    {disabled}
    data-formatting-menu={holdingFocus || undefined}
    type="button"
    aria-label={label}
    title={label}
    class={buttonVariants({
      variant: 'ghost',
      size: text ? 'sm' : 'icon-sm',
      class: text ? 'pl-[7px] pr-[5px] gap-[3px]' : 'w-[25px]'
    })}
  >
    {@render children()}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content
      align="start"
      loop
      sideOffset={5}
      collisionPadding={8}
      onCloseAutoFocus={(event) => {
        // Formatting commands return the caret to the editor. Escape returns to the trigger.
        if (selected) event.preventDefault();
        selected = false;
        holdingFocus = false;
      }}
      class="z-[70] min-w-[196px] max-h-[min(360px,var(--bits-dropdown-menu-content-available-height))] overflow-y-auto rounded-[10px] bg-popover p-1 shadow-popup outline-none"
    >
      {#each items as item}
        {#snippet content()}
          {#if item.icon}<item.icon class="text-muted-foreground" />{/if}
          {item.name}
          {#if item.active}<Check class="ml-auto" />{/if}
        {/snippet}
        {#if item.active === undefined}
          <DropdownMenu.Item textValue={item.name} onSelect={() => choose(item)} class={option}>
            {@render content()}
          </DropdownMenu.Item>
        {:else}
          <DropdownMenu.CheckboxItem
            textValue={item.name}
            checked={item.active}
            closeOnSelect
            onSelect={() => choose(item)}
            class={option}
          >
            {@render content()}
          </DropdownMenu.CheckboxItem>
        {/if}
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
