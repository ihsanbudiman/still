<script lang="ts">
  import { Check, FileSpreadsheet } from '@lucide/svelte';
  import { useQueryClient } from '@tanstack/svelte-query';
  import { onDestroy, tick, untrack } from 'svelte';
  import {
    applyCsv,
    getIssueOptions,
    previewCsv,
    type Column,
    type CsvApplied,
    type CsvImportInput,
    type CsvPreview,
    type Project
  } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import { viewPath } from '$lib/state/navigation';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { denied, stalePreview, useTransferRequest } from './access';
  import { issueCount, readCsv } from './csv';
  import Mapping from './Mapping.svelte';
  import Review from './Review.svelte';

  let { project }: { project: Project } = $props();
  const client = useQueryClient();
  const session = useSession();
  const mappingId = $props.id();
  const scope = [...session.scope];
  const guard = untrack(() => useTransferRequest(project.id));
  const lifetime = new AbortController();
  const { signal } = lifetime;
  const steps = ['File', 'Mapping', 'Preview'] as const;
  let step = $state<(typeof steps)[number]>('File');
  const labels = { File: 'Source', Mapping: 'Match fields', Preview: 'Review' };
  let heading = $state<HTMLHeadingElement>();
  let guide = $state(false);
  let name = $state('');
  let file = $state.raw<CsvImportInput>();
  let preview = $state.raw<CsvPreview>();
  let columns = $state.raw<Column[]>([]);
  let pending = $state('');
  let problem = $state('');
  let stale = $state(false);
  let retryKey = $state('');
  let receipt = $state.raw<CsvApplied>();

  const expanded = $derived(guide || !!file || !!pending || !!problem || !!receipt);

  function clearFile() {
    file = preview = undefined;
    columns = [];
    name = retryKey = '';
    stale = false;
  }

  onDestroy(() => {
    lifetime.abort();
    clearFile();
  });

  async function show(next: typeof step) {
    step = next;
    problem = '';
    stale = false;
    await tick();
    heading?.focus();
  }

  function startOver() {
    clearFile();
    receipt = undefined;
    guide = true;
    void show('File');
  }

  async function check(next: 'Mapping' | 'Preview', source?: File) {
    if (pending || retryKey || signal.aborted) return;
    problem = '';
    if (source) {
      clearFile();
      pending = 'Reading file…';
      try {
        const input = await readCsv(source);
        if (signal.aborted) return;
        file = input;
        name = source.name;
      } catch (error) {
        problem = error instanceof Error ? error.message : 'Could not read the file.';
        pending = '';
        return;
      }
    }
    if (!file) return;
    // The native file picker can return before the foreground check finishes.
    if (!session.verified) {
      await session.refresh();
      await tick();
      if (signal.aborted || !session.verified) {
        pending = '';
        problem = 'Verify your session, then retry the preview.';
        return;
      }
    }
    pending = 'Checking file and project…';
    try {
      const [result, options] = await Promise.all([
        guard(previewCsv(project.key, file, signal)),
        guard(getIssueOptions(project.key, signal))
      ]);
      if (signal.aborted) return;
      preview = result;
      columns = options.columns;
      void show(next);
    } catch (error) {
      if (signal.aborted) return;
      if (denied(error)) startOver();
      problem = failure(error);
    } finally {
      pending = '';
    }
  }

  async function confirm() {
    if (
      !session.verified ||
      pending ||
      stale ||
      step !== 'Preview' ||
      !file ||
      !preview ||
      preview.errors ||
      !preview.counts.issues
    )
      return;
    pending = 'Importing issues…';
    problem = '';
    // An uncertain response locks this exact preview and file together until
    // the receipt is recovered or the user explicitly abandons the attempt.
    retryKey ||= newRetryKey();
    try {
      const result = await guard(
        applyCsv(
          project.key,
          {
            file,
            previewId: preview.previewId,
            expectedRevision: preview.revision
          },
          retryKey,
          signal
        )
      );
      if (!signal.aborted) {
        clearFile();
        receipt = result;
        void show('File');
      }
      void client.invalidateQueries({ queryKey: scope });
    } catch (error) {
      if (retryable(error)) {
        void client.invalidateQueries({ queryKey: scope });
        if (!signal.aborted)
          problem =
            'Could not confirm the import. Retry to check or complete the same import safely.';
        return;
      }
      if (signal.aborted) return;
      retryKey = '';
      if (denied(error)) startOver();
      stale = stalePreview(error);
      problem = failure(error);
    } finally {
      pending = '';
    }
  }
</script>

<section class="import">
  <header class="transfer-row">
    <span class="transfer-icon ds-icon-tile"><FileSpreadsheet aria-hidden="true" /></span>
    <div class="grow basis-[210px]">
      <h2 bind:this={heading} tabindex="-1" class="w-fit rounded-sm font-medium">
        Import from Jira
      </h2>
      {#if step === 'File' && !receipt}
        <p class="text-muted-foreground">
          Upload a Jira CSV to Still for review.
          <button
            class="underline underline-offset-2"
            aria-expanded={guide}
            onclick={() => (guide = !guide)}
          >
            File requirements
          </button>
        </p>
      {:else if !receipt}
        <p class="text-muted-foreground">
          {step === 'Mapping'
            ? 'Check how each field comes across.'
            : 'Nothing changes in the original.'}
        </p>
      {/if}
    </div>
    {#if step === 'File' && !receipt}
      <label class={buttonVariants({ variant: 'outline', class: 'picker relative' })}>
        Import
        <input
          type="file"
          aria-label="Jira CSV file"
          accept=".csv,text/csv"
          disabled={!!pending}
          onchange={(event) => {
            const source = event.currentTarget.files?.[0];
            event.currentTarget.value = '';
            if (source) void check('Mapping', source);
          }}
        />
      </label>
    {/if}
  </header>
  {#if expanded}
    <div class="grid gap-4 px-[18px] pb-[18px]">
      {#if !receipt}
        <ol
          aria-label="Import steps"
          class="flex flex-wrap items-center gap-2 text-muted-foreground"
        >
          {#each steps as label, i}
            <li
              aria-current={step === label ? 'step' : undefined}
              class={{ complete: i < steps.indexOf(step) }}
            >
              <span>
                {#if i < steps.indexOf(step)}<Check aria-hidden="true" />{:else}{i + 1}{/if}
              </span>{labels[label]}
            </li>
          {/each}
        </ol>
      {/if}
      {#if !session.verified && (file || receipt)}
        <p role="status">Checking your session…</p>
      {:else if receipt}
        <p role="status" class="flex items-center gap-2 font-medium">
          <Check class="text-[var(--green)]" aria-hidden="true" />Imported {issueCount(
            receipt.counts.issues
          )} into {project.key}.
        </p>
        <div class="flex flex-wrap gap-2">
          <Button id={mappingId + '-view-issues'} href={viewPath(project.key, 'issues')}>
            View all issues
          </Button>
          <Button id={mappingId + '-another-file'} variant="outline" onclick={startOver}>
            Import another file
          </Button>
        </div>
      {:else}
        {#if step === 'File' && guide}
          <div class="grid gap-2 text-secondary-foreground">
            <p>
              Choose a comma-separated UTF-8 file with a header. Up to 5 MiB, 5,000 issues, 128
              columns, 128 statuses, 128 sprints and 96 KiB per cell.
            </p>
            <p>
              Include <strong>Issue key</strong> (e.g. {project.key}-123) and
              <strong>Summary</strong>. Use numbers from 1 to 2,147,483,647. Keys must be new in {project.key},
              including among deleted issues. Still never overwrites or renumbers issues.
            </p>
            <p>
              Still checks the file on this server and never connects to Jira. Nothing is imported
              until you confirm.
            </p>
          </div>
        {/if}
        {#if name}
          <div class="flex flex-wrap items-center gap-2">
            <span class="grow basis-36 font-medium">{name}</span>
            {#if !retryKey}
              <Button
                id={mappingId + '-change-file'}
                size="sm"
                variant="outline"
                disabled={!!pending}
                onclick={startOver}
              >
                Change file
              </Button>
            {/if}
          </div>
        {/if}
        {#if step === 'Mapping' || (step === 'File' && guide)}
          <details class="text-secondary-foreground">
            <summary id={mappingId + '-mapping-guide'} class="cursor-pointer font-medium">
              CSV mapping guide
            </summary>
            <ul class="mt-2 list-disc space-y-1 pl-5">
              <li>
                Use Epic, Story, Task, Bug or Sub-task. Map Parent key or Epic Link for hierarchy,
                or pair Issue id with Parent id. Include missing parents first.
              </li>
              <li>
                Match people by unique name, email or workspace ID. They must be active with project
                access. A blank reporter defaults to you.
              </li>
              <li>
                Use whole story points. Original estimate is in seconds (multiples of 60); use
                Estimate minutes for minutes instead. Blank means unknown, not zero.
              </li>
              <li>
                Use YYYY-MM-DD dates. Include start and end dates for new active or completed
                sprints. Only Done issues can enter a completed sprint. Completed sprints without
                events have no burndown history.
              </li>
              <li>
                A blank status uses the first column outside Done. If all columns are Done, specify
                a status.
              </li>
              <li>
                Separate labels with semicolons. Descriptions are plain text. Unmapped columns are
                ignored.
              </li>
            </ul>
          </details>
        {/if}
        {#if step === 'Mapping' && file && preview}
          <fieldset disabled={!!pending}>
            <legend class="sr-only">Mapping</legend>
            <Mapping
              {mappingId}
              {file}
              {preview}
              {columns}
              change={(next) => {
                file = next;
                problem = '';
              }}
              refresh={() => check('Mapping')}
            />
          </fieldset>
        {:else if step === 'Preview' && preview && !stale}
          <Review {preview} diagnosticsId={mappingId + '-diagnostics'} />
        {/if}
        {#if pending}
          <p role="status" class="text-muted-foreground">{pending}</p>
        {:else if problem}
          <p role="alert" class="text-destructive">{problem}</p>
        {/if}
      {/if}
    </div>
  {/if}
  {#if session.verified && file && !receipt && (step !== 'File' || problem)}
    <footer class="dialog-footer flex-wrap">
      {#if step === 'File'}
        <Button
          id={mappingId + '-retry-preview'}
          disabled={!!pending}
          onclick={() => check('Mapping')}
        >
          Retry preview
        </Button>
      {:else if step === 'Mapping'}
        <Button id={mappingId + '-preview'} disabled={!!pending} onclick={() => check('Preview')}>
          Preview import
        </Button>
      {:else if preview}
        {#if retryKey}
          <Button
            id={mappingId + '-start-over'}
            disabled={!!pending}
            variant="outline"
            onclick={startOver}
          >
            Start over
          </Button>
          <Button id={mappingId + '-retry-import'} disabled={!!pending} onclick={confirm}>
            {pending ? 'Importing…' : 'Retry import'}
          </Button>
        {:else}
          <Button
            id={mappingId + '-back'}
            disabled={!!pending}
            variant="outline"
            onclick={() => show('Mapping')}
          >
            Back to mapping
          </Button>
          {#if stale}
            <Button
              id={mappingId + '-preview-again'}
              disabled={!!pending}
              onclick={() => check('Preview')}
            >
              Preview again
            </Button>
          {:else}
            <Button
              id={mappingId + '-confirm'}
              disabled={!!pending || !!preview.errors || !preview.counts.issues}
              onclick={confirm}
            >
              Import {issueCount(preview.counts.issues)}
            </Button>
          {/if}
        {/if}
      {/if}
    </footer>
  {/if}
</section>

<style>
  .import {
    container-type: inline-size;
  }
  ol li {
    display: flex;
    align-items: center;
    gap: 7px;
    white-space: nowrap;
  }
  ol span {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    box-shadow: inset 0 0 0 1.3px var(--input);
    font-size: 11px;
    font-weight: 600;
  }
  ol span :global(svg) {
    width: 11px;
    height: 11px;
    stroke-width: 3;
  }
  @container (min-width: 510px) {
    ol li:not(:last-child)::after {
      content: '';
      width: 60px;
      height: 1px;
      background: var(--border);
    }
  }
  [aria-current] {
    font-weight: 500;
    color: var(--foreground);
  }
  [aria-current] span {
    color: var(--primary-foreground);
    background: var(--primary);
  }
  .complete span {
    background: var(--green);
    color: #fff;
  }
  .complete span,
  [aria-current] span {
    box-shadow: none;
  }
  .picker input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    opacity: 0;
    cursor: pointer;
  }
  :global(:root:not([data-modality='pointer'])) .picker:has(input:focus-visible) {
    outline: 2px solid var(--focus-outline);
    outline-offset: 1px;
  }
  @media (forced-colors: active) {
    .picker:has(:focus) {
      outline: 2px solid Highlight;
    }
  }
  .picker:has(:disabled) {
    opacity: 0.5;
  }
  @container (width < 420px) {
    ol {
      font-size: 12px;
    }
    ol li {
      gap: 4px;
    }
  }
</style>
