<script lang="ts">
  import { untrack } from 'svelte';
  import type { IssueOptions } from '$lib/api/client';
  import { failure } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import { useDirectory } from './queries';
  import { possibleParents } from './pages';

  let {
    options,
    id,
    value,
    disabled,
    choose
  }: {
    options: IssueOptions;
    id: string;
    value: string | null;
    disabled: boolean;
    choose: (parent: string | null) => void;
  } = $props();
  const directory = untrack(() => useDirectory(options.project));
  const candidates = $derived(
    possibleParents(directory.data?.pages.flatMap((batch) => batch.items) ?? [], id)
  );
</script>

<label class="field">
  Parent page
  <select
    {disabled}
    value={value ?? ''}
    onchange={(event) => choose(event.currentTarget.value || null)}
  >
    <option value="">Top level</option>
    {#if value && !candidates.some((item) => item.id === value)}<option disabled {value}>
        Parent outside loaded pages
      </option>{/if}
    {#each candidates as item (item.id)}<option value={item.id}>{item.title}</option>{/each}
  </select>
</label>
{#if directory.isError}
  <p role="alert">
    {failure(directory.error)}
    <Button
      variant="outline"
      disabled={directory.isFetching}
      onclick={() =>
        directory.isFetchNextPageError ? directory.fetchNextPage() : directory.refetch()}
    >
      Retry
    </Button>
  </p>
{:else if directory.isFetching}
  <p role="status">Loading pages…</p>
{:else if directory.hasNextPage}
  <Button variant="outline" onclick={() => directory.fetchNextPage()}>Load more pages</Button>
{/if}
