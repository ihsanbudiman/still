<script lang="ts">
  import {
    Bot,
    ChevronsUpDown,
    CircleUserRound,
    Keyboard,
    LockKeyhole,
    LogOut,
    Monitor,
    KeyRound,
    Settings,
    Plus,
    Search,
    SunMoon
  } from '@lucide/svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import { myWork, viewPath, type View } from '$lib/state/navigation';
  import { toggleTheme, applyTheme } from '$lib/state/theme';
  import { useSession } from '$lib/state/session';
  import type { DocSummary, Project } from '$lib/api/client';
  import Avatar from './Avatar.svelte';
  import InboxLink from '$lib/features/inbox/InboxLink.svelte';
  import SidebarPages from './SidebarPages.svelte';
  import Menu from './Menu.svelte';
  import { useAssistant } from '$lib/features/assistant/context.svelte';
  import { canShowEntry } from '$lib/features/assistant/availability';

  let {
    search,
    shortcuts,
    navigate,
    isMine,
    view,
    count,
    projects,
    projectKey,
    newProject,
    newPage
  }: {
    /** Omitted while the project is still loading. */
    search?: () => void;
    shortcuts?: () => void;
    navigate: () => void;
    isMine: boolean;
    view: View | 'settings' | 'admin' | 'account';
    count?: number;
    projects: Project[];
    projectKey: string;
    newPage?: (parent?: DocSummary) => void;
    newProject?: () => void;
  } = $props();
  const session = useSession();
  const assistant = useAssistant();
  const current = $derived(projects.find((p) => p.key === projectKey));
  const inProject = $derived(
    !isMine && !['docs', 'agents', 'inbox', 'admin', 'account'].includes(view)
  );
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const showAssistant = $derived(!!assistant && canShowEntry(assistant.status, admin));
  function settings(path: string) {
    navigate();
    void goto(path);
  }
</script>

<aside aria-label="Sidebar">
  <Menu
    class="entry brand"
    label="Workspace"
    items={[
      ...(admin
        ? [{ name: 'Workspace settings', icon: Settings, run: () => settings('/admin/general') }]
        : []),
      { name: 'Account security', icon: KeyRound, run: () => settings('/account') },
      ...(shortcuts ? [{ name: 'Shortcuts', icon: Keyboard, run: shortcuts }] : [])
    ]}
  >
    <span class="logo"></span>
    <span class="truncate font-semibold text-foreground" title={session.me.workspace.name}>
      {session.me.workspace.name}
    </span>
    <ChevronsUpDown class="ml-auto" />
  </Menu>
  {#if projectKey}
    <button
      class="entry search"
      aria-keyshortcuts="Meta+K Control+K"
      disabled={!search}
      onclick={search}
    >
      <Search />Search<kbd aria-hidden="true" class="ml-auto">⌘K</kbd>
    </button>
    <InboxLink {navigate} active={view === 'inbox'} />
    <a
      class="entry"
      href={myWork(projectKey)}
      onclick={navigate}
      aria-current={isMine ? 'page' : undefined}
    >
      <CircleUserRound />My work{#if count !== undefined}<span
          class="ml-auto text-[11.5px] text-muted-foreground"
        >
          {count}
        </span>{/if}
    </a>
    <a
      class="entry"
      href={viewPath(projectKey, 'agents')}
      onclick={navigate}
      aria-current={view === 'agents' ? 'page' : undefined}
    >
      <Bot />Agents
    </a>
  {/if}
  {#if assistant && showAssistant}
    <button
      class="entry assistant-entry"
      aria-keyshortcuts="A"
      aria-expanded={assistant.open}
      onclick={() => {
        assistant.togglePanel();
        navigate();
      }}
    >
      <Bot /><span>Assistant</span>
    </button>
  {/if}
  <div class="destinations">
    <div class="flex items-center justify-between pt-4 pb-1 pl-2 pr-1 text-muted-foreground">
      <h2 class="text-[11.5px] font-medium">Projects</h2>
      {#if newProject}
        <button
          class="grid place-items-center size-5 rounded-[6px] text-muted-foreground hover:bg-hover-strong hover:text-foreground"
          aria-label="Create project"
          title="Create project"
          onclick={() => {
            navigate();
            newProject?.();
          }}
        >
          <Plus />
        </button>
      {/if}
    </div>
    <nav class="projects" aria-label="Projects">
      {#each projects as project (project.id)}
        <a
          class="entry mb-0.5"
          href={viewPath(project.key, 'board')}
          onclick={navigate}
          aria-current={inProject && project.key === projectKey ? 'page' : undefined}
          title={project.name}
        >
          <span class="project-mark" style:--project={project.color} aria-hidden="true">
            {project.key[0]}
          </span>
          <span class="truncate">{project.name}</span>
          {#if project.visibility === 'private'}<LockKeyhole class="ml-auto size-3" /><span
              class="sr-only"
            >
              Private
            </span>{/if}
        </a>
      {/each}
    </nav>
    {#if projectKey}
      <div class="flex items-center justify-between pt-4 pb-1 pl-2 pr-1 text-muted-foreground">
        <h2 class="text-[11.5px] font-medium">
          <a
            href={viewPath(projectKey, 'docs')}
            onclick={navigate}
            class="hover:text-foreground"
            aria-current={view === 'docs' && !page.params.id ? 'page' : undefined}
          >
            Docs
          </a>
        </h2>
        {#if newPage}
          <button
            class="grid place-items-center size-5 rounded-[6px] text-muted-foreground hover:bg-hover-strong hover:text-foreground"
            aria-label="Create a page"
            title="New page"
            onclick={() => {
              navigate();
              newPage?.();
            }}
          >
            <Plus />
          </button>
        {/if}
      </div>
      {#if current}
        {#key current.id}
          <SidebarPages project={current} {navigate} {newPage} />
        {/key}
      {/if}
    {/if}
  </div>
  {#if admin}
    <a
      class="entry"
      href="/admin/general"
      title="Workspace settings"
      aria-current={view === 'admin' ? 'page' : undefined}
      onclick={navigate}
    >
      <Settings />Admin
    </a>
  {/if}
  <Menu
    class="entry profile"
    items={[
      { name: 'Account security', icon: KeyRound, run: () => settings('/account') },
      { name: 'Switch light or dark', icon: SunMoon, run: toggleTheme },
      { name: 'Use system theme', icon: Monitor, run: () => applyTheme('system') },
      ...(shortcuts ? [{ name: 'Shortcuts', icon: Keyboard, run: shortcuts }] : []),
      {
        name: session.signingOut ? 'Signing out…' : 'Sign out',
        icon: LogOut,
        run: () => {
          assistant?.resetForSignOut();
          navigate();
          void session.signOut();
        }
      }
    ]}
  >
    <Avatar person={session.me.user} size={28} /><span class="truncate">
      {session.me.user.name}
    </span><ChevronsUpDown class="ml-auto text-muted-foreground" />
  </Menu>
</aside>

<style>
  aside {
    width: 240px;
    height: 100%;
    flex: none;
    display: flex;
    flex-direction: column;
    padding: 10px 8px 8px 10px;
    overflow-y: auto;
  }
  @media (max-width: 860px) {
    aside {
      width: min(270px, 100vw);
    }
  }
  .destinations {
    position: relative;
    flex: 1;
    min-height: 64px;
    overflow-y: auto;
    overscroll-behavior: contain;
    margin: -2px -2px 6px;
    padding: 2px;
  }
  aside > :global(.entry) {
    flex: none;
  }
  aside :global(.entry) {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 30px;
    padding: 0 8px;
    border-radius: 7px;
    color: var(--secondary-foreground);
    font-weight: 500;
    transition: background 0.1s;
  }
  aside :global(.entry > svg) {
    display: block;
    color: var(--muted-foreground);
  }
  aside .assistant-entry {
    line-height: 18px;
  }
  aside :global(.entry:hover) {
    background: var(--hover);
  }
  aside :global(.entry[aria-current='page']) {
    background: light-dark(white, oklch(0.26 0.006 80));
    color: var(--foreground);
    box-shadow: var(--raised);
  }
  aside :global(.entry[aria-current='page']:hover) {
    background: light-dark(white, oklch(0.26 0.006 80));
    color: var(--foreground);
    box-shadow: var(--raised);
  }
  aside :global(.entry[aria-current='page'] > svg) {
    color: var(--foreground);
  }
  aside :global(.brand) {
    height: 40px;
  }
  aside .search {
    height: 30px;
    margin: 6px 0 8px;
    background: light-dark(#fff, oklch(0.21 0.005 80));
    box-shadow: var(--raised);
    color: var(--muted-foreground);
    font-weight: 400;
  }
  aside .search:hover {
    background: light-dark(#fff, oklch(0.21 0.005 80));
  }
  aside :global(.profile) {
    height: 40px;
    margin-top: 4px;
    color: var(--foreground);
  }
</style>
