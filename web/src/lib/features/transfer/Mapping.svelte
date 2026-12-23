<script lang="ts">
  import type { Column, CsvImportInput, CsvPreview } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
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
<div class="mt-3 divide-y divide-border/70 rounded-[10px] border">
  <div
    class="mapping rounded-t-lg bg-muted/55 text-xs font-medium text-muted-foreground"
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
        <select
          id={mappingId + '-column-' + i}
          aria-label={'Map ' + label}
          value={fields[i]}
          onchange={(e) => change(mapField(file, preview.columns, i, e.currentTarget.value))}
        >
          <option value="">Do not import</option>
          {#each preview.fields as option (option.field)}
            <option value={option.field}>{option.label}</option>
          {/each}
        </select>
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
          <select
            id={mappingId + '-status-' + i}
            aria-label={'Status: ' + source.status}
            value={columns.some((c) => c.id === chosen) ? chosen : ''}
            onchange={(e) => change(mapStatus(file, source.status, e.currentTarget.value))}
          >
            <option value="" disabled>Choose a column</option>
            {#each workflow as column (column.id)}
              <option value={column.id}>{column.label}</option>
            {/each}
          </select>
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
  .mapping[aria-hidden] {
    min-height: 34px;
  }
  .mapping select,
  .status select {
    height: 30px;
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
