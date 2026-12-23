<script lang="ts" generics="T extends {id: string; name: string}">
  import type { Snippet } from 'svelte';
  import { Check } from '@lucide/svelte';
  import PropertyPopover from './PropertyPopover.svelte';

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
    search?: string;
  } = $props();

  let visible = $state(false);
  let query = $state('');
  const selected = $derived(options.find((item) => item.id === value));
  const name = $derived(selected?.name ?? 'Unavailable ' + label.toLowerCase());
  const find = $derived(search || (options.length > 12 ? 'Find ' + label.toLowerCase() : ''));
  const matches = $derived(
    query && find
      ? options.filter((item) => item.name.toLowerCase().includes(query.trim().toLowerCase()))
      : options
  );
  function choose(item: T) {
    select(item);
    visible = false;
  }
  $effect(() => {
    if (!visible) query = '';
  });
</script>

<PropertyPopover {label} {name} bind:open={visible}>
  {#snippet trigger()}
    {#if selected}{@render icon(selected)}{/if}
    <span class="truncate">{name}</span>
  {/snippet}
  {#if find}
    <input
      type="search"
      aria-label={find}
      placeholder={find}
      bind:value={query}
      onkeydown={(event) => {
        if (event.key === 'Enter' && !event.isComposing) {
          event.preventDefault();
          if (matches.length) choose(matches[0]);
        }
      }}
    />
  {/if}
  {#each matches as item (item.id)}
    <button type="button" data-choice aria-pressed={item.id === value} onclick={() => choose(item)}>
      {@render icon(item)}
      <span class="truncate" title={item.name}>{item.name}</span>
      {#if item.id === value}<Check class="ml-auto" />{/if}
    </button>
  {:else}
    <span role="status" class="block px-2 py-1 text-muted-foreground">No matches</span>
  {/each}
</PropertyPopover>
