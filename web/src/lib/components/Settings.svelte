<script lang="ts">
  import { afterNavigate, goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    Activity,
    ArrowLeftRight,
    Bot,
    Building2,
    ChevronRight,
    Cpu,
    FolderKanban,
    History,
    Info,
    KeyRound,
    LockKeyhole,
    PanelLeft,
    Plus,
    Settings,
    Shield,
    SquareKanban,
    TextCursorInput,
    UsersRound
  } from '@lucide/svelte';
  import type { Snippet } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { lastProject, useSession } from '$lib/state/session';
  import { useProjectRechecks } from '$lib/state/project-denial';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { settingsPath, viewPath } from '$lib/state/navigation';
  import GithubIcon from '$lib/features/admin/GithubIcon.svelte';
  import {
    getAdminProjects,
    listProjects,
    type AdminProjects,
    type Project
  } from '$lib/api/client';
  import { provideAssistant } from '$lib/features/assistant/context.svelte';
  import AssistantPanel from '$lib/features/assistant/AssistantPanel.svelte';
  import CreateProject from '$lib/features/projects/CreateProject.svelte';
  import Sidebar from './Sidebar.svelte';
  import CommandPalette from './CommandPalette.svelte';
  import SettingsComposer from './SettingsComposer.svelte';
  import Shortcuts from './Shortcuts.svelte';
  import { Button } from './ui/button';
  import * as Dialog from './ui/dialog';

  let { project, children }: { project?: Project; children: Snippet } = $props();
  const session = useSession();
  provideAssistant();
  const client = useQueryClient();
  const scope = [...session.scope];
  const rechecking = useProjectRechecks();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const manage = $derived(session.me.permissions.includes('project.manage'));
  const canCreateProject = $derived(session.me.permissions.includes('project.create'));
  const account = $derived(page.url.pathname === '/account');

  // Project settings and Admin → Projects already own an authorization-bearing directory.
  // Observe that exact query on those routes; never race it with a second directory read.
  const adminProjects = $derived(admin && page.url.pathname === '/admin/projects');
  const directory = createQuery(() => {
    const managed = adminProjects;
    return {
      queryKey: managed ? [...scope, 'admin', 'projects'] : [...scope, 'projects'],
      enabled: !managed && !project,
      queryFn: async ({ signal }): Promise<AdminProjects | Project[]> =>
        managed ? getAdminProjects(signal) : listProjects(signal),
      ...(managed && { gcTime: 0 }),
      select: (data: AdminProjects | Project[]) =>
        Array.isArray(data) ? data : data.items.map((row) => row.project)
    };
  });
  const projects = $derived((directory.data ?? []).filter((item) => !rechecking.has(item.id)));
  const current = $derived(project ?? lastProject(scope, projects));
  const projectKey = $derived(current?.key ?? '');
  const canWrite = $derived(!!projectKey && session.me.permissions.includes('issue.write'));

  type Section = { label?: string; links: { href: string; name: string; icon: typeof Info }[] };
  const sections = $derived.by((): Section[] => {
    if (project) {
      const base = '/p/' + project.key + '/settings/';
      const links: Section['links'] = [];
      if (manage) links.push({ href: base + 'general', name: 'Details', icon: Info });
      if (session.me.permissions.includes('board.manage'))
        links.push({ href: base + 'board', name: 'Board', icon: SquareKanban });
      if (manage) links.push({ href: base + 'github', name: 'GitHub', icon: GithubIcon });
      if (session.me.permissions.includes('project.read'))
        links.push({ href: base + 'agents', name: 'Agents', icon: Cpu });
      if (manage) links.push({ href: base + 'access', name: 'Access', icon: UsersRound });
      if (session.me.permissions.includes('csv.export'))
        links.push({
          href: base + 'data',
          name: session.me.permissions.includes('csv.import') ? 'Import and export' : 'Export',
          icon: ArrowLeftRight
        });
      return [{ links }];
    }
    const result: Section[] = [];
    if (admin)
      result.push(
        {
          label: 'Workspace',
          links: [
            { href: '/admin/general', name: 'General', icon: Building2 },
            { href: '/admin/people', name: 'People', icon: UsersRound },
            { href: '/admin/roles', name: 'Roles', icon: Shield }
          ]
        },
        {
          label: 'Work',
          links: [
            { href: '/admin/projects', name: 'Projects', icon: FolderKanban },
            { href: '/admin/fields', name: 'Fields', icon: TextCursorInput }
          ]
        },
        {
          label: 'Connections',
          links: [
            { href: '/admin/github', name: 'GitHub', icon: GithubIcon },
            { href: '/admin/agents', name: 'Agents', icon: Cpu }
          ]
        },
        {
          label: 'Security',
          links: [
            { href: '/admin/security', name: 'Sign-in', icon: LockKeyhole },
            { href: '/admin/ai', name: 'AI assistant', icon: Bot },
            { href: '/admin/tokens', name: 'Access tokens', icon: KeyRound },
            { href: '/admin/audit', name: 'Activity log', icon: History },
            { href: '/admin/operations', name: 'Operations', icon: Activity }
          ]
        }
      );
    result.push({
      label: 'Personal',
      links: [{ href: '/account', name: 'Account security', icon: KeyRound }]
    });
    return result;
  });
  const title = $derived(
    project
      ? 'Settings'
      : sections.flatMap((section) => section.links).find((link) => link.href === page.url.pathname)
          ?.name
  );
  const mobile = new MediaQuery('(max-width: 860px)');
  let collapsed = $state(false);
  let drawer = $state(false);
  let dialog = $state<'shortcuts' | 'project' | 'issue' | 'search'>();
  let target = $state<string>();
  let created = $state<string>();
  $effect(() => {
    if ((dialog === 'issue' || dialog === 'search') && (!current || current.id !== target))
      dialog = undefined;
  });
  let main: HTMLElement;
  let nav = $state<HTMLElement>();
  let navWidth = $state(0);

  $effect(() => {
    if (!mobile.current) drawer = false;
  });
  afterNavigate(() => {
    created = undefined;
    if (main) main.scrollTop = 0;
  });
  $effect(() => {
    const path = page.url.pathname;
    if (!nav || !navWidth || nav.scrollWidth <= navWidth) return;
    const active = Array.from(nav.querySelectorAll('a')).find((link) => link.pathname === path);
    if (!active) return;
    const start = active.offsetLeft;
    const end = start + active.offsetWidth;
    if (start < nav.scrollLeft) nav.scrollLeft = start;
    else if (end > nav.scrollLeft + navWidth) nav.scrollLeft = end - navWidth;
  });

  function compose(kind: 'issue' | 'search') {
    if (!session.verified || !current || (kind === 'issue' && !canWrite)) return;
    drawer = false;
    target = current.id;
    dialog = kind;
  }
  function shortcuts() {
    drawer = false;
    dialog = 'shortcuts';
  }
  function keyboard(event: KeyboardEvent) {
    if (
      !session.verified ||
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      drawer ||
      dialog ||
      document.querySelector('[role="dialog"], [role="menu"]')
    )
      return;
    const key = event.key.toLowerCase();
    if (key === 'k' && (event.metaKey || event.ctrlKey) && projectKey) {
      event.preventDefault();
      compose('search');
      return;
    }
    if (
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      (event.target instanceof HTMLElement &&
        (event.target.isContentEditable ||
          event.target.closest('input,textarea,select,[role="combobox"]')))
    )
      return;
    if (key === 'c' && canWrite) compose('issue');
    else if (key === '?') shortcuts();
    else return;
    event.preventDefault();
  }
</script>

<svelte:window onkeydown={keyboard} />

{#snippet sidebar()}
  <Sidebar
    view={project ? 'settings' : account ? 'account' : 'admin'}
    isMine={false}
    {projects}
    {projectKey}
    search={() => compose('search')}
    {shortcuts}
    navigate={() => (drawer = false)}
    newProject={canCreateProject ? () => (dialog = 'project') : undefined}
  />
{/snippet}

<div class="flex h-dvh">
  {#if mobile.current}
    <Dialog.Root bind:open={drawer}>
      <Dialog.Content
        showCloseButton={false}
        class="left-0 top-0 h-dvh max-h-none w-fit max-w-full translate-x-0 translate-y-0 rounded-none bg-sidebar shadow-popup animate-[ds-slide-drawer_0.2s]"
      >
        <Dialog.Title class="sr-only">Navigation</Dialog.Title>
        {@render sidebar()}
      </Dialog.Content>
    </Dialog.Root>
  {:else if !collapsed}
    {@render sidebar()}
  {/if}
  <div class={['surface', { collapsed }]}>
    <header class="header-row">
      <Button
        variant="ghost"
        size="icon"
        class="aria-expanded:bg-transparent"
        aria-label="Toggle sidebar"
        aria-expanded={mobile.current ? drawer : !collapsed}
        onclick={(event) => {
          event.currentTarget.focus({ preventScroll: true });
          if (mobile.current) drawer = !drawer;
          else collapsed = !collapsed;
        }}
      >
        <PanelLeft />
      </Button>
      <nav aria-label="Breadcrumb" class="flex items-center gap-[7px]">
        <a
          class="-mx-[5px] flex items-center gap-[7px] rounded-[6px] px-[5px] py-[3px] text-muted-foreground hover:bg-hover hover:text-foreground"
          href={project ? viewPath(project.key, 'board') : '/'}
          title={project ? project.name + ' board' : 'Back to Still'}
        >
          {#if project}<span
              class="project-mark"
              style:--project={project.color}
              aria-hidden="true"
            >
              {project.key[0]}
            </span>{/if}
          <span class="context truncate">{project?.name ?? (account ? 'Personal' : 'Admin')}</span>
          <span class="sr-only">{project ? 'board' : '· Back to Still'}</span>
          <ChevronRight class="context size-[13px]" />
        </a>
        <span class="truncate font-medium" aria-current="page">{title}</span>
      </nav>
      <div class="grow"></div>
      {#if project}
        <Button
          variant="active"
          class="settings-link"
          aria-label="Project settings"
          title="Project settings"
          href={settingsPath(project.key, session.me.permissions)}
        >
          <Settings /><span>Settings</span>
        </Button>
      {/if}
      {#if !project && !adminProjects && directory.isError}
        <Button variant="ghost" disabled={directory.isFetching} onclick={() => directory.refetch()}>
          Retry projects
        </Button>
      {/if}
      {#if canWrite}<Button
          onclick={() => compose('issue')}
          aria-keyshortcuts="C"
          title={'Create issue in ' + current?.name}
        >
          <Plus />Create<kbd aria-hidden="true">C</kbd>
        </Button>{/if}
    </header>
    <main
      bind:this={main}
      id="settings-content"
      aria-label="Settings content"
      {@attach focusWhenScrollable}
    >
      <div class="layout">
        <nav bind:this={nav} bind:clientWidth={navWidth} class="sections" aria-label="Settings">
          <span class="sr-only">{project?.name ?? session.me.workspace.name}</span>
          {#each sections as group}
            {#if group.label}<h2>{group.label}</h2>{/if}
            {#each group.links as entry (entry.href)}
              <a
                href={entry.href}
                aria-current={page.url.pathname === entry.href ? 'page' : undefined}
              >
                <entry.icon aria-hidden="true" />{entry.name}
              </a>
            {/each}
          {/each}
        </nav>
        <div class="wrap-anywhere">
          {#if created}
            <div role="status" class="mb-3 flex flex-wrap items-center gap-2">
              Created {created}.
              <Button href={'/issue/' + created} variant="outline" size="sm">Open issue</Button>
              <Button variant="ghost" size="sm" onclick={() => (created = undefined)}>
                Dismiss
              </Button>
            </div>
          {/if}
          {@render children()}
        </div>
      </div>
    </main>
  </div>
</div>

<Dialog.Root
  open={!!dialog}
  onOpenChange={(open) => {
    if (!open) dialog = undefined;
  }}
>
  {#if dialog === 'shortcuts'}
    <Shortcuts {canWrite} />
  {:else if dialog === 'search' && current && current.id === target}
    <CommandPalette
      close={() => (dialog = undefined)}
      openIssue={(key) => void goto('/issue/' + encodeURIComponent(key))}
      issues={[]}
      project={current}
      {canWrite}
      create={() => compose('issue')}
      {shortcuts}
    />
  {:else if dialog === 'issue' && current && current.id === target && canWrite}
    <SettingsComposer
      project={current}
      done={(issue) => {
        dialog = undefined;
        created = issue.key;
      }}
    />
  {:else if dialog === 'project' && canCreateProject}
    <CreateProject
      created={async () => {
        dialog = undefined;
        await client.invalidateQueries({ queryKey: scope });
      }}
    />
  {/if}
</Dialog.Root>
<AssistantPanel />

<style>
  .surface {
    display: flex;
    flex: 1;
    flex-direction: column;
    margin: 8px 8px 8px 2px;
    border-radius: 12px;
    overflow: hidden;
    background: var(--background);
    box-shadow: var(--raised);
    container-type: inline-size;
  }
  .surface.collapsed {
    margin-left: 8px;
  }
  main {
    position: relative;
    overflow: auto;
    flex: 1;
  }
  .layout {
    display: grid;
    grid-template-columns: 196px minmax(0, 760px);
    justify-content: center;
    gap: 44px;
    padding: 32px 28px 60px;
  }
  .sections {
    display: flex;
    flex-direction: column;
    gap: 1px;
    position: sticky;
    top: 32px;
    align-self: start;
    max-height: calc(100dvh - 112px);
    overflow: auto;
  }
  .sections h2 {
    padding: 16px 8px 5px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--muted-foreground);
  }
  .sections h2:first-of-type {
    padding-top: 0;
  }
  .sections a {
    display: flex;
    flex: none;
    gap: 9px;
    align-items: center;
    height: 30px;
    padding-inline: 8px;
    border-radius: 7px;
    font-weight: 500;
    color: var(--secondary-foreground);
    outline-offset: -2px;
  }
  .sections a :global(svg) {
    color: var(--muted-foreground);
  }
  .sections a:hover {
    background: var(--hover);
  }
  .sections a[aria-current] {
    background: var(--hover-strong);
    color: var(--foreground);
  }
  .sections a[aria-current] :global(svg) {
    color: inherit;
  }
  @media (max-width: 860px) {
    header :global(.settings-link) {
      width: 30px;
      padding: 0;
    }
    header :global(.settings-link span) {
      display: none;
    }
  }
  @container (max-width: 980px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
      gap: 18px;
      padding: 16px 16px 40px;
    }
    .sections {
      position: relative;
      top: auto;
      flex-direction: row;
      max-height: none;
      scrollbar-width: none;
    }
    .sections h2 {
      display: none;
    }
  }
  @container (max-width: 560px) {
    header span.context {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
    header :global(svg.context),
    header a:not(:has(.project-mark)) {
      display: none;
    }
  }
  @media (max-width: 860px) {
    .surface,
    .surface.collapsed {
      margin: 0;
      border-radius: 0;
    }
    kbd {
      display: none;
    }
  }
</style>
