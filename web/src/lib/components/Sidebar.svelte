<script lang="ts">
  import {
    BookOpen,
    ChevronRight,
    ChevronsUpDown,
    CircleUserRound,
    FileText,
    Inbox,
    Keyboard,
    Monitor,
    Plus,
    Search,
    Settings,
    SunMoon
  } from '@lucide/svelte';
  import { myWork, viewPath } from '$lib/state/navigation';
  import { toggleTheme, applyTheme } from '$lib/state/theme';
  import { people, issues } from '$lib/features/board/fixtures';
  import { filterIssues, mine } from '$lib/features/board/filters';
  import Avatar from './Avatar.svelte';
  import Menu from './Menu.svelte';

  let {
    search,
    shortcuts,
    navigate,
    isMine
  }: {
    search: () => void;
    shortcuts: () => void;
    navigate: () => void;
    isMine: boolean;
  } = $props();
  let expanded = $state(true);
  const count = filterIssues(issues, mine).length;
</script>

<aside aria-label="Sidebar">
  <div class="entry brand">
    <span class="logo"></span>
    <span class="font-semibold text-foreground">Still</span>
  </div>

  <button class="entry search" aria-keyshortcuts="Meta+K Control+K" onclick={search}>
    <Search />Search<kbd aria-hidden="true" class="ml-auto">⌘K</kbd>
  </button>
  <span class="entry" title="Inbox is not available in this preview">
    <Inbox />Inbox<span class="badge">3</span>
  </span>
  <a class="entry" href={myWork} onclick={navigate} aria-current={isMine ? 'page' : undefined}>
    <CircleUserRound />My work<span class="ml-auto text-[11.5px] text-muted-foreground">
      {count}
    </span>
  </a>
  <h2>Projects<Plus /></h2>
  <a
    class="entry mb-0.5"
    href={viewPath('board')}
    onclick={navigate}
    aria-current={!isMine ? 'page' : undefined}
  >
    <span class="project-mark" aria-hidden="true">W</span>Warung POS
  </a>
  <span class="entry" title="Sample project">
    <span class="project-mark" style:--project="#a37e5b" aria-hidden="true">D</span>Delivery app
  </span>
  <span class="entry" title="Sample project">
    <span class="project-mark" style:--project="#64809f" aria-hidden="true">I</span>Internal tools
  </span>

  <h2>Docs<Plus /></h2>
  <button class="entry" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
    <BookOpen /> Product handbook <ChevronRight
      class={expanded ? 'ml-auto rotate-90' : 'ml-auto'}
    />
  </button>
  {#if expanded}
    <span class="entry child"><FileText />Offline sync design</span>
    <span class="entry child"><FileText />Printer support list</span>
  {/if}
  <span class="entry"><FileText />Sprint 24 notes</span>

  <div class="min-h-5 grow"></div>
  <span class="entry" title="Administration is not available in this preview">
    <Settings />Admin
  </span>
  <Menu
    class="entry profile"
    items={[
      { name: 'Switch light or dark', icon: SunMoon, run: toggleTheme },
      { name: 'Use system theme', icon: Monitor, run: () => applyTheme('system') },
      { name: 'Shortcuts', icon: Keyboard, run: shortcuts }
    ]}
  >
    <Avatar person="me" size={28} />{people.me.name}<ChevronsUpDown
      class="ml-auto text-muted-foreground"
    />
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
  aside :global(.entry) {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 30px;
    flex: none;
    padding: 0 8px;
    border-radius: 7px;
    color: var(--secondary-foreground);
    font-weight: 500;
    transition: background 0.1s;
  }
  aside :global(.entry > svg) {
    color: var(--muted-foreground);
  }
  aside :global(button.entry:hover),
  a:hover {
    background: var(--hover);
  }
  aside .entry[aria-current='page'] {
    background: light-dark(white, oklch(0.26 0.006 80));
    color: var(--foreground);
    box-shadow: var(--raised);
  }
  aside .brand {
    height: 40px;
  }
  .logo {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: 8px;
    background: var(--primary);
    box-shadow:
      inset 0 1px 0 #ffffff40,
      var(--soft);
  }
  .logo::before {
    content: '';
    width: 11px;
    height: 11px;
    border-radius: 50%;
    box-shadow: inset 0 0 0 2.6px var(--primary-foreground);
  }
  aside .search {
    margin: 6px 0 8px;
    background: light-dark(white, oklch(0.21 0.005 80));
    box-shadow: var(--raised);
    color: var(--muted-foreground);
    font-weight: 400;
  }
  .badge {
    margin-left: auto;
    font-size: 11.5px;
    background: var(--hover-strong);
    color: var(--foreground);
    border-radius: 9px;
    padding: 0 6px;
    line-height: 17px;
  }
  h2 {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 16px 7px 4px 8px;
    line-height: 20px;
    color: var(--muted-foreground);
    font-size: 11.5px;
    font-weight: 500;
  }
  aside .child {
    padding-left: 24px;
  }
  aside :global(.profile) {
    height: 40px;
    margin-top: 4px;
    color: var(--foreground);
  }
</style>
