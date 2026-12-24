<script lang="ts">
  import { ArrowUpFromLine } from '@lucide/svelte';
  import type { Project } from '$lib/api/client';
  import { viewPath } from '$lib/state/navigation';
  import { useSession } from '$lib/state/session';
  import ExportCsv from './ExportCsv.svelte';
  import ImportCsv from './ImportCsv.svelte';

  let { project }: { project: Project } = $props();
  const session = useSession();
  const canImport = $derived(session.me.permissions.includes('csv.import'));
</script>

<div class="grid gap-5 wrap-anywhere">
  <header>
    <h1 class="text-xl leading-[1.45] font-semibold tracking-[-0.02em]">
      {canImport ? 'Import and export' : 'Export'}
    </h1>
    <p class="mt-[3px] text-muted-foreground">
      {canImport
        ? 'For moving in, moving out, or keeping a copy.'
        : 'For moving out or keeping a copy.'}
    </p>
  </header>
  <div class="transfers overflow-hidden rounded-xl bg-card shadow-raised">
    {#if canImport}
      <ImportCsv {project} />
    {/if}
    {#if session.me.permissions.includes('csv.export')}
      <section class="transfer-row">
        <span class="transfer-icon ds-icon-tile"><ArrowUpFromLine aria-hidden="true" /></span>
        <div class="grow basis-[210px]">
          <h2 class="font-medium">Export to Jira</h2>
          <p class="text-muted-foreground">
            Get a CSV for Jira, or export a selection from <a
              class="underline underline-offset-2"
              href={viewPath(project.key, 'issues')}
            >
              All issues
            </a>.
          </p>
        </div>
        <ExportCsv {project} />
      </section>
    {/if}
  </div>
</div>

<style>
  .transfers > section:not(:first-child) {
    border-top: 1px solid var(--border-subtle);
  }
  .transfers :global(.transfer-row) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
    padding: 13px 18px;
  }
</style>
