<script lang="ts" generics="T extends {id: string; name: string}">
  import type { Snippet } from 'svelte';
  import { Select, type SelectOption } from '$lib/design-system';

  let {
    label,
    options,
    value,
    select,
    icon,
    search
  }: {
    label: string;
    options: T[];
    value: string;
    select: (item: T) => void;
    icon: Snippet<[T]>;
    /** Always offer search, with this placeholder. */
    search?: string;
  } = $props();

  const choices = $derived<SelectOption<T>[]>(
    options.map((item) => ({ value: item.id, label: item.name, data: item }))
  );
  const unavailable = $derived('Unavailable ' + label.toLowerCase());
</script>

{#snippet content(option?: SelectOption<T>)}
  {#if option?.data}{@render icon(option.data)}{/if}
  <span class="truncate">{option?.label ?? unavailable}</span>
{/snippet}

<Select
  variant="chip"
  {label}
  title={label}
  options={choices}
  searchable={search ? true : 'auto'}
  searchPlaceholder={search}
  unavailableLabel={unavailable}
  triggerContent={content}
  optionContent={content}
  bind:value={
    () => value,
    (id) => {
      const item = options.find((option) => option.id === id);
      if (item) select(item);
    }
  }
/>
