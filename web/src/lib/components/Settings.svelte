<script lang="ts">
  import { page } from '$app/state';
  import {
    ArrowLeft,
    ArrowLeftRight,
    Building2,
    FolderKanban,
    History,
    Info,
    LockKeyhole,
    Shield,
    UsersRound,
    KeyRound,
    Activity,
    SquareKanban
  } from '@lucide/svelte';
  import type { Snippet } from 'svelte';
  import { useSession } from '$lib/state/session';
  import { viewPath } from '$lib/state/navigation';
  import type { Project } from '$lib/api/client';

  let { project, children }: { project?: Project; children: Snippet } = $props();
  const session = useSession();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const workspaceLinks = [
    { route: 'general', name: 'General', icon: Building2 },
    { route: 'people', name: 'People', icon: UsersRound },
    { route: 'roles', name: 'Roles', icon: Shield },
    { route: 'projects', name: 'Projects', icon: FolderKanban },
    { route: 'security', name: 'Sign-in', icon: LockKeyhole },
    { route: 'audit', name: 'Activity log', icon: History },
    { route: 'operations', name: 'Operations', icon: Activity }
  ];
  const projectBase = $derived(project ? '/p/' + project.key + '/settings/' : '');
</script>

{#snippet item(href: string, label: string, Icon: typeof Info)}
  <a {href} aria-current={page.url.pathname === href ? 'page' : undefined}>
    <Icon aria-hidden="true" />{label}
  </a>
{/snippet}

<div class="settings">
  <nav aria-label="Settings">
    <a class="return" href={project ? viewPath(project.key, 'board') : '/'}>
      <ArrowLeft aria-hidden="true" />Back to Still
    </a>
    {#if project}
      <h2 title={project.name}>{project.name}</h2>
      {#if session.me.permissions.includes('project.manage')}
        {@render item(projectBase + 'general', 'Details', Info)}
        {@render item(projectBase + 'access', 'Access', UsersRound)}
      {/if}
      {#if session.me.permissions.includes('csv.export')}
        {@render item(projectBase + 'data', admin ? 'Import and export' : 'Export', ArrowLeftRight)}
      {/if}
      {@render item(viewPath(project.key, 'board'), 'Board', SquareKanban)}
    {/if}
    {#if admin}
      <h2 title={session.me.workspace.name}>{session.me.workspace.name}</h2>
      {#each workspaceLinks as link (link.route)}
        {@render item('/admin/' + link.route, link.name, link.icon)}
      {/each}
    {/if}
    <h2>Personal</h2>
    {@render item('/account', 'Account security', KeyRound)}
  </nav>
  <main id="settings-content">
    <div class="content">{@render children()}</div>
  </main>
</div>

<style>
  .settings {
    display: grid;
    grid-template-columns: 224px minmax(0, 1fr);
    height: 100dvh;
    padding: 8px 8px 8px 0;
  }
  main {
    min-width: 0;
    min-height: 0;
    overflow: auto;
    border-radius: 12px;
    background: var(--background);
    box-shadow: var(--raised);
  }
  .content {
    width: min(100%, 984px);
    padding: 36px 32px 64px;
    margin-inline: auto;
    overflow-wrap: anywhere;
  }
  nav {
    padding: 8px 12px;
    overflow: auto;
  }
  nav h2 {
    margin: 22px 9px 6px;
    font-size: 12px;
    font-weight: 500;
    color: var(--muted-foreground);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  nav a {
    display: flex;
    gap: 9px;
    align-items: center;
    min-height: 32px;
    padding: 5px 9px;
    margin-block: 2px;
    border-radius: 7px;
    font-weight: 500;
    color: var(--secondary-foreground);
  }
  nav a :global(svg) {
    color: var(--muted-foreground);
  }
  nav a:hover {
    background: var(--hover);
  }
  nav a[aria-current] {
    background: var(--card);
    color: var(--foreground);
    box-shadow: var(--raised);
  }
  @media (max-width: 760px) {
    .settings {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: auto 1fr;
      padding: 0;
    }
    nav {
      display: flex;
      align-items: center;
      padding: 6px 10px;
      gap: 4px;
    }
    nav h2 {
      display: none;
    }
    nav a {
      flex: none;
      min-height: 36px;
    }
    main {
      border-radius: 10px 10px 0 0;
    }
    .content {
      padding: 22px 16px 48px;
    }
  }
</style>
