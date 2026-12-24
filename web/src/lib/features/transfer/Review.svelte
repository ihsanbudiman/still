<script lang="ts">
  import { Info } from '@lucide/svelte';
  import type { CsvPreview } from '$lib/api/client';
  import { Callout } from '$lib/design-system';
  import { focusWhenScrollable } from '$lib/scrollable';
  import Sample from './Sample.svelte';
  let { preview, diagnosticsId }: { preview: CsvPreview; diagnosticsId: string } = $props();
  const counts = $derived(preview.counts);
</script>

<dl
  class="grid grid-cols-2 overflow-hidden rounded-[10px] shadow-[0_0_0_1px_var(--border)] sm:grid-cols-4"
>
  {#each [['Issues', counts.issues], ['Epics', counts.epics], ['Sprints', counts.sprints], ['People', counts.people]] as [label, amount]}
    <div
      class="flex flex-col-reverse border-border px-3.5 py-3 even:border-l sm:not-first:border-l"
    >
      <dt class="text-xs text-muted-foreground">{label}</dt>
      <dd class="text-[22px] leading-tight tracking-tight font-semibold tabular-nums">{amount}</dd>
    </div>
  {/each}
</dl>
<div class="grid gap-3">
  <p class="font-medium" role="status">
    {preview.errors}
    {preview.errors === 1 ? 'error' : 'errors'} · {preview.warnings}
    {preview.warnings === 1 ? 'warning' : 'warnings'}
    {#if preview.diagnostics.length < preview.errors + preview.warnings}
      · Showing {preview.diagnostics.length} diagnostics
    {/if}
  </p>
  {#if preview.errors}
    <p>Fix all errors in Mapping or choose a corrected file. No issues have been imported.</p>
  {/if}
  {#if preview.diagnostics.length}
    <div
      id={diagnosticsId}
      class="max-h-56 overflow-auto rounded-lg border"
      role="region"
      aria-label="CSV diagnostics"
      {@attach focusWhenScrollable}
    >
      <ul class="divide-y">
        {#each preview.diagnostics as item}
          <li class="px-3 py-2">
            <strong class={['font-medium', { 'text-destructive': item.level === 'error' }]}>
              {item.level === 'error' ? 'Error' : 'Warning'} · Row {item.row} · {item.column}
            </strong>
            <p>{item.message}</p>
          </li>
        {/each}
      </ul>
    </div>
  {/if}
  {#if preview.sample.length}
    <h3 class="font-medium">First {preview.sample.length} of {counts.issues} · Parents first</h3>
    <Sample rows={preview.sample} />
  {/if}
  <Callout tone="amber">
    {#snippet icon()}<Info aria-hidden="true" />{/snippet}
    <p>
      Only mapped fields are imported. Omitting parent links can break the hierarchy. Descriptions
      are plain text. Comments, attachments, worklogs and history stay behind.
      {#if counts.sprints}
        Completed sprints without events are untracked and show “No burndown history”.
      {/if}
      Nothing changes in your original file or in Jira.
    </p>
  </Callout>
</div>
