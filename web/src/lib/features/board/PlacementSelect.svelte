<script lang="ts" generics="T extends { id: string; name: string }">
  import type { Snippet } from 'svelte';
  import { Select, type SelectOption, type SelectVariant } from '$lib/design-system';

  let {
    label,
    options,
    value,
    empty,
    emptyId = '',
    compact = false,
    variant = compact ? 'compact' : 'field',
    unavailable,
    disabled = false,
    choose,
    class: className,
    triggerContent,
    optionContent
  }: {
    label: string;
    options: T[];
    value: string;
    /** The choice for no destination, such as "Backlog". */
    empty: string;
    emptyId?: string;
    compact?: boolean;
    variant?: SelectVariant;
    unavailable?: string;
    disabled?: boolean;
    choose: (value: string) => void;
    class?: string;
    triggerContent?: Snippet<[SelectOption<T> | undefined]>;
    optionContent?: Snippet<[SelectOption<T>, boolean]>;
  } = $props();

  const choices = $derived<SelectOption<T>[]>([
    { value: emptyId, label: empty },
    ...options.map((item) => ({ value: item.id, label: item.name, data: item }))
  ]);
</script>

{#snippet control()}
  <Select
    {label}
    {variant}
    {disabled}
    options={choices}
    unavailableLabel={unavailable}
    class={className}
    {triggerContent}
    {optionContent}
    bind:value={() => value, choose}
  />
{/snippet}

{#if variant === 'field'}
  <label class="field min-w-0 grid-cols-1">
    <span>{label}</span>
    {@render control()}
  </label>
{:else}{@render control()}{/if}
