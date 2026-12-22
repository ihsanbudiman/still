<script lang="ts">
  import { FileSpreadsheet } from '@lucide/svelte';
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
    <h1 class="text-xl font-semibold tracking-tight">
      {canImport ? 'Import and export' : 'Export'}
    </h1>
    <p class="mt-1 text-muted-foreground">
      {project.name} ({project.key}) · Transfer issues offline. Still never connects to Jira.
    </p>
  </header>
  {#if canImport}
    <ImportCsv {project} />
  {/if}
  {#if session.me.permissions.includes('csv.export')}
    <section class="flex flex-wrap items-center gap-4 rounded-xl bg-card p-4 shadow-raised sm:p-5">
      <div class="grow basis-72">
        <h2 class="flex items-center gap-2 text-sm font-semibold">
          <FileSpreadsheet aria-hidden="true" />Export for Jira
        </h2>
        <p class="mt-1 text-muted-foreground">
          Download the whole project, or export a selection or filtered view from
          <a class="underline underline-offset-2" href={viewPath(project.key, 'issues')}>
            All issues
          </a>. Up to 5,000 issues and 5 MiB per file.
        </p>
      </div>
      <ExportCsv {project} />
    </section>
  {/if}
</div>
