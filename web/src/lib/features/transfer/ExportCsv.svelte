<script lang="ts">
  import { Download, Info } from '@lucide/svelte';
  import { onDestroy, untrack } from 'svelte';
  import {
    exportCsv,
    previewCsvExport,
    type CsvExportPreview,
    type CsvSelection,
    type Project
  } from '$lib/api/client';
  import { Button, Dialog, Select, buttonVariants } from '$lib/design-system';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { failure } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { denied, stalePreview, useTransferRequest } from './access';
  import { exportOptions, issueCount } from './csv';
  import Sample from './Sample.svelte';

  let { project, ids, filters }: { project: Project; ids?: string[]; filters?: string } = $props();
  const session = useSession();
  const guard = untrack(() => useTransferRequest(project.id));
  let options = $state.raw(exportOptions());
  let selection = $state.raw<CsvSelection>({ scope: 'all' });
  let preview = $state.raw<CsvExportPreview>();
  let downloading = $state(false);
  let problem = $state('');
  let notice = $state('');
  let request: AbortController | undefined;
  const downloads = new Set<string>();
  function release(url: string) {
    if (downloads.delete(url)) URL.revokeObjectURL(url);
  }
  onDestroy(() => {
    request?.abort();
    downloads.forEach(release);
  });

  function changeOpen(open: boolean) {
    request?.abort();
    preview = undefined;
    downloading = false;
    if (open) {
      options = exportOptions(ids, filters);
      void load(options[0].selection);
    }
  }

  async function load(next: CsvSelection) {
    request?.abort();
    request = new AbortController();
    const { signal } = request;
    preview = undefined;
    selection = next;
    problem = notice = '';
    try {
      const result = await guard(previewCsvExport(project.key, next, signal));
      if (!signal.aborted) preview = result;
    } catch (error) {
      if (signal.aborted) return;
      problem = failure(error);
    }
  }

  async function download() {
    if (!session.verified || !preview?.count || downloading) return;
    request = new AbortController();
    const { signal } = request;
    downloading = true;
    problem = notice = '';
    try {
      const file = await guard(
        exportCsv(
          project.key,
          {
            selection,
            previewId: preview.previewId,
            expectedRevision: preview.revision
          },
          signal
        )
      );
      if (signal.aborted) return;
      if (!session.verified) {
        problem = 'Verify your session, then download the file again.';
        return;
      }
      const link = document.createElement('a');
      link.download = file.fileName;
      const url = URL.createObjectURL(new Blob([file.csv], { type: 'text/csv;charset=utf-8' }));
      downloads.add(url);
      try {
        link.href = url;
        link.click();
        notice = 'Download started: ' + file.fileName;
      } finally {
        // Let the browser start reading the blob before releasing it.
        setTimeout(() => release(url), 1000);
      }
    } catch (error) {
      if (signal.aborted) return;
      if (denied(error) || stalePreview(error)) preview = undefined;
      problem = failure(error);
    } finally {
      if (!signal.aborted) downloading = false;
    }
  }
</script>

<Dialog.Root onOpenChange={changeOpen}>
  <Dialog.Trigger
    aria-label="Export CSV"
    title="Export CSV"
    class={buttonVariants({ variant: ids ? 'ghost' : 'outline', class: ids ? 'px-2' : '' })}
  >
    {#if ids}
      <Download aria-hidden="true" /><span class="toolbar">Export CSV</span>
    {:else}
      Export
    {/if}
  </Dialog.Trigger>
  <Dialog.Content class="max-w-[min(700px,100%_-_24px)] wrap-anywhere">
    <Dialog.Header class="gap-1 pl-[22px] pr-12 pt-5 pb-3.5">
      <Dialog.Title>Export CSV</Dialog.Title>
      <Dialog.Description class="text-[13px]">
        {project.name} ({project.key}) · Up to 5,000 issues and 5 MiB per file. Nothing changes in
        the original project.
      </Dialog.Description>
    </Dialog.Header>
    <div
      class="grid min-h-0 gap-4 overflow-y-auto px-[22px] pt-1 pb-5 outline-offset-[-3px]"
      {@attach focusWhenScrollable}
      role="region"
      aria-label="Export options and preview"
    >
      <label class="field">
        Issues to export
        <Select
          label="Issues to export"
          disabled={downloading}
          options={options.map((x) => ({ value: x.selection.scope, label: x.label }))}
          bind:value={
            () => selection.scope,
            (scope) => {
              const next = options.find((x) => x.selection.scope === scope);
              if (next) void load(next.selection);
            }
          }
        />
      </label>
      {#if selection.scope === 'filtered'}
        <p class="-mt-2 text-xs text-muted-foreground">
          All matches across pages, including matching epics hidden by grouping. Parents must match
          the filters too.
        </p>
      {/if}
      {#if session.verified && preview}
        <div class="grid gap-2">
          <p role="status" class="font-medium">
            {#if preview.count}
              {issueCount(preview.count)} to export · Preview of {preview.sample.length}
            {:else}
              No issues to export.
            {/if}
          </p>
          <Sample rows={preview.sample} />
          {#each preview.warnings as warning}
            <p class="flex gap-2 text-secondary-foreground">
              <Info class="mt-0.5 text-muted-foreground" aria-hidden="true" />{warning}
            </p>
          {/each}
        </div>
      {:else if !problem}
        <p role="status" class="text-muted-foreground">Preparing preview…</p>
      {/if}
      {#if notice}<p role="status">{notice}</p>{/if}
      {#if problem}<p role="alert" class="text-destructive">{problem}</p>{/if}
    </div>
    <footer class="dialog-footer flex-wrap">
      <Dialog.Close class={buttonVariants({ variant: 'outline' })}>
        {notice ? 'Done' : 'Cancel'}
      </Dialog.Close>
      {#if problem && !preview}
        <Button onclick={() => load(selection)}>Preview again</Button>
      {:else}
        <Button onclick={download} disabled={!session.verified || !preview?.count || downloading}>
          <Download aria-hidden="true" />{downloading ? 'Downloading…' : 'Download CSV'}
        </Button>
      {/if}
    </footer>
  </Dialog.Content>
</Dialog.Root>

<style>
  @container (max-width: 940px) {
    .toolbar {
      display: none;
    }
  }
</style>
