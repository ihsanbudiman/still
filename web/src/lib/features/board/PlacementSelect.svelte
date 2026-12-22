<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import { chunk } from './lanes';

  let {
    label,
    options,
    value,
    empty,
    disabled,
    choose
  }: {
    label: string;
    options: { id: string; name: string }[];
    value: string;
    empty: string;
    disabled: boolean;
    choose: (value: string) => void;
  } = $props();

  let query = $state('');
  let offset = $state(0);
  const search = $derived(options.length > chunk ? query.trim().toLowerCase() : '');
  const matches = $derived(
    search ? options.filter((item) => item.name.toLowerCase().includes(search)) : options
  );
  const start = $derived(offset < matches.length ? offset : 0);
  const page = $derived(matches.slice(start, start + chunk));
  // Keep the selected value in the native control when searching or paging.
  // Otherwise the browser would display a different destination on submit.
  const pinned = $derived(
    value && !page.some((item) => item.id === value)
      ? options.find((item) => item.id === value)
      : undefined
  );
</script>

<div class="grid min-w-0 gap-1.5">
  {#if options.length > chunk}
    <label class="field min-w-0">
      Search {label.toLowerCase()}
      <input
        type="search"
        class="min-w-0"
        {disabled}
        bind:value={query}
        oninput={() => (offset = 0)}
        onkeydown={(event) => {
          if (event.key === 'Enter' && !event.isComposing) event.preventDefault();
        }}
      />
    </label>
    <div class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      <span aria-live="polite" class="mr-auto tabular-nums">
        {matches.length
          ? start + 1 + '–' + (start + page.length) + ' of ' + matches.length
          : 'No matches'}
      </span>
      {#if matches.length > chunk}
        <Button
          size="sm"
          variant="ghost"
          aria-label={'Previous ' + label.toLowerCase() + ' options'}
          disabled={disabled || !start}
          onclick={() => (offset = start - chunk)}
        >
          Previous
        </Button>
        <Button
          size="sm"
          variant="ghost"
          aria-label={'Next ' + label.toLowerCase() + ' options'}
          disabled={disabled || start + chunk >= matches.length}
          onclick={() => (offset = start + chunk)}
        >
          Next
        </Button>
      {/if}
    </div>
  {/if}
  <label class="field min-w-0 grid-cols-1">
    {label}
    <select
      class="min-w-0"
      aria-label={label}
      {value}
      {disabled}
      onchange={(event) => choose(event.currentTarget.value)}
    >
      <option value="">{empty}</option>
      {#if pinned}
        <option value={pinned.id}>{pinned.name}</option>
      {/if}
      {#each page as option (option.id)}
        <option value={option.id}>{option.name}</option>
      {/each}
    </select>
  </label>
</div>
