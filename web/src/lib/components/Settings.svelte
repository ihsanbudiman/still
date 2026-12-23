<script lang="ts">
  import { goto } from '$app/navigation';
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
  import { focusWhenScrollable } from '$lib/scrollable';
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
  type Section = { label: string; links: { href: string; name: string; icon: typeof Info }[] };
  const sections = $derived.by(() => {
    const result: Section[] = [];
    if (project) {
      const base = '/p/' + project.key + '/settings/';
      const links: Section['links'] = [];
      if (session.me.permissions.includes('project.manage'))
        links.push(
          { href: base + 'general', name: 'Details', icon: Info },
          { href: base + 'access', name: 'Access', icon: UsersRound }
        );
      if (session.me.permissions.includes('csv.export'))
        links.push({
          href: base + 'data',
          name: admin ? 'Import and export' : 'Export',
          icon: ArrowLeftRight
        });
      links.push({ href: viewPath(project.key, 'board'), name: 'Board', icon: SquareKanban });
      result.push({ label: project.name, links });
    }
    if (admin)
      result.push({
        label: session.me.workspace.name,
        links: workspaceLinks.map((item) => ({ ...item, href: '/admin/' + item.route }))
      });
    result.push({
      label: 'Personal',
      links: [{ href: '/account', name: 'Account security', icon: KeyRound }]
    });
    return result;
  });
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
    <div class="sections">
      {#each sections as group}
        <h2 title={group.label}>{group.label}</h2>
        {#each group.links as entry (entry.href)}
          {@render item(entry.href, entry.name, entry.icon)}
        {/each}
      {/each}
    </div>
    <select
      aria-label="Settings section"
      value={page.url.pathname}
      onchange={(event) => void goto(event.currentTarget.value)}
    >
      {#each sections as group}
        <optgroup label={group.label}>
          {#each group.links as entry (entry.href)}
            <option value={entry.href}>{entry.name}</option>
          {/each}
        </optgroup>
      {/each}
    </select>
  </nav>
  <main id="settings-content" aria-label="Settings content" {@attach focusWhenScrollable}>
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
    position: relative;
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
  nav select {
    display: none;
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
    nav .sections {
      display: none;
    }
    nav select {
      display: block;
      min-width: 0;
      width: min(58%, 220px);
      margin-left: auto;
      background: var(--card);
      border-radius: 8px;
      box-shadow: var(--raised);
      height: 36px;
      padding-inline: 10px;
      font-weight: 500;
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
