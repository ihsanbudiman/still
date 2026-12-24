<script lang="ts">
  import type { CsvSample } from '$lib/api/client';
  let { rows }: { rows: CsvSample[] } = $props();
</script>

{#if rows.length}
  <div class="sample ds-box rounded-[10px]">
    <table class="w-full table-fixed text-left">
      <caption class="sr-only">Issue preview (up to 5 issues)</caption>
      <thead
        class="bg-[color-mix(in_oklab,var(--card),var(--muted)_55%)] text-xs text-muted-foreground"
      >
        <tr>
          <th scope="col">Key</th>
          <th scope="col">Parent</th>
          <th scope="col">Type</th>
          <th scope="col" class="w-[34%]">Summary</th>
          <th scope="col">Status</th>
        </tr>
      </thead>
      <tbody>
        {#each rows.slice(0, 5) as row}
          <tr>
            <th scope="row" class="tabular-nums">{row.key || '—'}</th>
            <td><span>Parent: </span>{row.parent || '—'}</td>
            <td class="capitalize"><span>Type: </span>{row.type || '—'}</td>
            <td class="summary">{row.summary || '—'}</td>
            <td><span>Status: </span>{row.status || '—'}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<style>
  .sample {
    container-type: inline-size;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  th {
    font-weight: 500;
  }
  thead tr {
    border-bottom: 1px solid var(--border);
  }
  tbody tr + tr {
    border-top: 1px solid var(--border-subtle);
  }
  th,
  td {
    padding: 8px 10px;
  }
  td span {
    display: none;
    color: var(--muted-foreground);
  }
  @container (width < 540px) {
    thead {
      position: absolute;
      clip-path: inset(50%);
      height: 1px;
      overflow: hidden;
    }
    tbody tr {
      display: flex;
      flex-wrap: wrap;
      gap: 4px 12px;
      padding: 10px 12px;
    }
    tbody tr:first-child {
      border: 0;
    }
    th,
    td {
      padding: 0;
    }
    td:not(.summary) {
      order: 1;
      font-size: 12px;
    }
    td span {
      display: inline;
    }
    .summary {
      flex-basis: 100%;
    }
  }
</style>
