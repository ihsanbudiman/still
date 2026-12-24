<script lang="ts">
  import { untrack } from 'svelte';
  import type { IssueOptions } from '$lib/api/client';
  import { failure } from '$lib/state/requests';
  import { Button, Select } from '$lib/design-system';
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
  <Select
    label="Parent page"
    {disabled}
    options={[
      { value: '', label: 'Top level' },
      ...candidates.map((x) => ({ value: x.id, label: x.title }))
    ]}
    searchPlaceholder="Find a page"
    unavailableLabel="Parent outside loaded pages"
    bind:value={() => value ?? '', (parent) => choose(parent || null)}
  />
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
