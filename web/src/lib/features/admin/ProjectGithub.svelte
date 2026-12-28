<script lang="ts">
  import { GitBranch } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { relativeTime } from '$lib/relative-time';
  import { useSession } from '$lib/state/session';
  import GithubIcon from './GithubIcon.svelte';
  import Page from './Page.svelte';
  import ProjectGithubRules from './ProjectGithubRules.svelte';
  import type { ProjectGithub as ProjectGithubData } from './github';

  let { projectKey, projectName }: { projectKey: string; projectName: string } = $props();

  const session = useSession();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));

  function load(signal: AbortSignal) {
    return request<ProjectGithubData>('/api/v1/projects/{key}/github', {
      path: { key: projectKey },
      signal
    });
  }
</script>

<Page
  title="GitHub"
  description="Let code activity move issues for you."
  resource={['project-github', projectKey]}
  permission="project.manage"
  {load}
>
  {#snippet children(settings, changes, current)}
    {#if !settings.connected}
      <section class="panel" aria-label="GitHub connection">
        <div class="connection-row">
          <span class="ds-icon-tile"><GithubIcon /></span>
          <div class="min-w-0 grow">
            <p class="font-medium">GitHub is not connected</p>
            <p class="text-muted-foreground">An admin connects it once for the workspace.</p>
          </div>
          {#if admin}
            <Button href="/admin/github">Open Admin</Button>
          {/if}
        </div>
      </section>
    {:else}
      <ProjectGithubRules {settings} {changes} {current} {projectKey} />

      <section class="panel" aria-labelledby="project-github-repositories-title">
        <header class="card-head">
          <div class="grow">
            <h2 id="project-github-repositories-title">Repositories</h2>
            <p>Code from these repositories links to {projectName}.</p>
          </div>
          {#if admin}
            <Button variant="outline" href="/admin/github">Manage repositories</Button>
          {/if}
        </header>
        {#if settings.repositories.length}
          <ul class="repo-list">
            {#each settings.repositories as repo (repo.id)}
              <li class="repo-row">
                <GitBranch aria-hidden="true" />
                <div class="min-w-0 grow">
                  <p class="font-medium">{repo.fullName}</p>
                  <p class="text-muted-foreground">
                    Base branch <code>{repo.baseBranch}</code>
                    {#if repo.syncedAt}· Updated {relativeTime(repo.syncedAt)}{/if}
                  </p>
                  {#if repo.error}
                    <p class="text-destructive">{repo.error}</p>
                  {/if}
                </div>
                {#if !repo.available}
                  <Badge variant="tinted" tone="amber" dot>Unavailable</Badge>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="empty">No repositories are linked to this project yet.</p>
        {/if}
      </section>

      <section class="panel" aria-labelledby="project-github-linking-title">
        <header class="card-head">
          <h2 id="project-github-linking-title">Linking code to an issue</h2>
          <p>
            Put the issue key in a branch name or pull request title. Commit messages are not used.
          </p>
        </header>
        <div class="px-[18px] pb-[18px]">
          <pre class="command">git switch -c {projectKey}-8-load-test-sync</pre>
        </div>
      </section>
    {/if}
  {/snippet}
</Page>

<style>
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 12px;
    padding: 16px 18px 13px;
  }
  .card-head h2 {
    font-size: 14px;
    font-weight: 600;
  }
  .card-head p {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .connection-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
    padding: 16px 18px;
  }
  .repo-list {
    border-top: 1px solid var(--border-subtle);
  }
  .repo-row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 10px;
    padding: 12px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .repo-row:first-child {
    border-top: 0;
  }
  .repo-row > :global(svg) {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .command {
    padding: 10px 12px;
    border-radius: 7px;
    background: var(--card);
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
    font-family: var(--font-mono);
    font-size: 12px;
    overflow-x: auto;
  }
</style>
