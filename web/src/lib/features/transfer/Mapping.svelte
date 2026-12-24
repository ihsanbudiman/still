<script lang="ts">
  import type { Column, CsvImportInput, CsvPreview } from '$lib/api/client';
  import { Button, Select } from '$lib/design-system';
  import { mapField, mapStatus } from './csv';

  let {
    mappingId,
    file,
    preview,
    columns,
    change,
    refresh
  }: {
    mappingId: string;
    file: CsvImportInput;
    preview: CsvPreview;
    columns: Column[];
    change: (next: CsvImportInput) => void;
    refresh: () => void;
  } = $props();

  const fields = $derived(file.fields.length ? file.fields : preview.columns.map((c) => c.field));
  const ignored = $derived(fields.filter((field) => !field).length);
  const workflow = $derived(
    columns.map((column, i) => {
      const duplicate = columns.some((c) => c.id !== column.id && c.name === column.name);
      return {
        id: column.id,
        label: duplicate ? column.name + ' · Column ' + (i + 1) : column.name
      };
    })
  );
  const statusChanged = $derived(
    preview.columns.some((c, i) => (c.field === 'status') !== (fields[i] === 'status'))
  );
</script>

<p class="text-secondary-foreground">
  Match each CSV column to a Still field. Map <strong>Issue key</strong> and
  <strong>Summary</strong> once each. Only Labels can repeat.
</p>
<div class="ds-box mt-3 rounded-[10px]">
  <div
    class="mapping bg-[color-mix(in_oklab,var(--card),var(--muted)_55%)] text-xs font-medium text-muted-foreground"
    aria-hidden="true"
  >
    <span>CSV column</span><span>Still field</span><span>Example</span>
  </div>
  {#each preview.columns as col, i}
    {const duplicate = $derived(
      preview.columns.some((other, j) => j !== i && other.header === col.header)
    )}
    {const label = $derived(duplicate ? col.header + ' · Column ' + (i + 1) : col.header)}
    <div class="mapping">
      <span class="font-medium">{label}</span>
      <div class="field">
        <Select
          variant="compact"
          id={mappingId + '-column-' + i}
          label={'Map ' + label}
          searchPlaceholder="Find a field"
          options={[
            { value: '', label: 'Do not import' },
            ...preview.fields.map((x) => ({ value: x.field, label: x.label }))
          ]}
          bind:value={() => fields[i], (field) => change(mapField(file, preview.columns, i, field))}
        />
      </div>
      <span class="example text-muted-foreground">
        <span class="sr-only">Example: </span>{col.example || '—'}
      </span>
    </div>
  {/each}
</div>
{#if ignored}
  <p class="mt-2 text-xs text-secondary-foreground" role="status">
    {ignored}
    {ignored === 1 ? 'column' : 'columns'} will not be imported.
  </p>
{/if}

{#if fields.includes('status') && (statusChanged || preview.statuses.length)}
  <h3 class="mt-5 mb-1 font-semibold">Workflow statuses</h3>
  {#if statusChanged}
    <div class="flex flex-wrap items-center gap-2">
      <p>The status column changed. Check its values before mapping them.</p>
      <Button id={mappingId + '-refresh-statuses'} variant="outline" onclick={refresh}>
        Refresh statuses
      </Button>
    </div>
  {:else}
    <p class="text-secondary-foreground">
      Names match automatically when unique. Choose a project column for any other status.
    </p>
    <div class="mt-3 grid gap-3">
      {#each preview.statuses as source, i (source.status)}
        {const chosen = $derived(
          file.statuses.find((s) => s.status === source.status)?.columnId ??
            columns.find((c) => c.id === source.columnId && c.name === source.status)?.id ??
            ''
        )}
        <label class="field status">
          {source.status}
          <Select
            variant="compact"
            id={mappingId + '-status-' + i}
            label={'Status: ' + source.status}
            placeholder="Choose a column"
            searchPlaceholder="Find a column"
            options={workflow.map((x) => ({ value: x.id, label: x.label }))}
            bind:value={
              () => (columns.some((c) => c.id === chosen) ? chosen : ''),
              (column) => change(mapStatus(file, source.status, column))
            }
          />
        </label>
      {/each}
    </div>
  {/if}
{/if}

<style>
  .mapping {
    display: grid;
    grid-template-columns: 1fr 1.1fr 1.5fr;
    align-items: center;
    gap: 6px 16px;
    padding: 6px 18px;
    min-height: 48px;
  }
  .mapping + .mapping {
    border-top: 1px solid var(--border-subtle);
  }
  .mapping[aria-hidden] {
    min-height: 34px;
  }
  .status {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.5fr);
    align-items: center;
  }
  @container (width < 530px) {
    .mapping,
    .status {
      grid-template-columns: minmax(0, 1fr);
    }
    .mapping {
      padding-block: 12px;
    }
    .mapping[aria-hidden] {
      display: none;
    }
    .example {
      font-size: 12px;
    }
  }
</style>
