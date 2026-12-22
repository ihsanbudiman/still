<script lang="ts">
  import { Command } from 'bits-ui';
  import { goto } from '$app/navigation';
  import { CircleUserRound, Keyboard, Monitor, Plus, Search, SunMoon } from '@lucide/svelte';
  import * as Dialog from './ui/dialog';
  import { myWork, views, viewPath } from '$lib/state/navigation';
  import { applyTheme, toggleTheme } from '$lib/state/theme';
  import type { Issue } from '$lib/api/client';
  import IssueType from '$lib/features/board/IssueType.svelte';

  let {
    issues,
    projectKey,
    canWrite,
    close,
    openIssue,
    create,
    shortcuts
  }: {
    issues: Issue[];
    projectKey: string;
    canWrite: boolean;
    close: () => void;
    openIssue: (key: string) => void;
    create: () => void;
    shortcuts: () => void;
  } = $props();

  const commands = $derived([
    ...(canWrite ? [{ name: 'Create issue', icon: Plus, run: () => create() }] : []),
    ...views.map((view) => ({
      name: 'Go to ' + view.name.toLowerCase(),
      icon: view.icon,
      run: () => goto(viewPath(projectKey, view.id))
    })),
    { name: 'My work', icon: CircleUserRound, run: () => goto(myWork(projectKey)) },
    { name: 'Switch light or dark', icon: SunMoon, run: toggleTheme },
    { name: 'Use system theme', icon: Monitor, run: () => applyTheme('system') },
    { name: 'Shortcuts', icon: Keyboard, run: () => shortcuts() }
  ]);
  const option =
    'flex min-h-9 cursor-pointer items-center gap-[9px] rounded-md px-2.5 data-selected:bg-hover-strong';
  const heading = 'px-2 pt-[7px] pb-1 text-[11.5px] font-medium text-muted-foreground';
  let input: HTMLInputElement | null = $state(null);
  let query = $state('');
</script>

<Dialog.Content
  onOpenAutoFocus={() => input?.focus()}
  showCloseButton={false}
  class="top-[min(14dvh,110px)] max-h-[80dvh] max-w-[min(580px,100%_-_32px)] translate-y-0"
>
  <Dialog.Title class="sr-only">Search</Dialog.Title>
  <Command.Root loop label="Search" class="flex min-h-0 flex-col">
    <div class="flex items-center gap-2.5 border-b px-[15px] text-muted-foreground">
      <Search />
      <Command.Input
        bind:ref={input}
        bind:value={query}
        aria-label="Search"
        placeholder="Search issues and commands"
        autocomplete="off"
        class="h-12 grow text-[15px] text-foreground outline-none"
      />
      <kbd>esc</kbd>
    </div>
    <Command.List
      tabindex={0}
      aria-label="Search results"
      class="max-h-[350px] overflow-y-auto p-[5px] outline-offset-[-2px]"
    >
      <Command.Viewport>
        <Command.Empty class="p-8 text-center text-muted-foreground">Nothing found</Command.Empty>
        <Command.Group value="issues">
          <Command.GroupHeading class={heading}>Issues</Command.GroupHeading>
          <Command.GroupItems>
            {#each issues.slice(0, query ? issues.length : 4) as issue (issue.key)}
              <Command.Item
                class={option}
                value={issue.key + ' ' + issue.title}
                onSelect={() => {
                  close();
                  openIssue(issue.key);
                }}
              >
                <IssueType type={issue.type} /><span class="truncate">{issue.title}</span>
                <span class="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">
                  {issue.key}
                </span>
              </Command.Item>
            {/each}
          </Command.GroupItems>
        </Command.Group>
        <Command.Group value="commands">
          <Command.GroupHeading class={heading}>Commands</Command.GroupHeading>
          <Command.GroupItems>
            {#each commands as command (command.name)}
              <Command.Item
                class={option}
                value={command.name}
                onSelect={() => {
                  close();
                  command.run();
                }}
              >
                <command.icon class="text-muted-foreground" />{command.name}
              </Command.Item>
            {/each}
          </Command.GroupItems>
        </Command.Group>
      </Command.Viewport>
    </Command.List>
    <footer class="dialog-footer justify-start py-2 text-xs text-muted-foreground">
      <kbd>↑</kbd><kbd>↓</kbd> move <kbd class="ml-2">↵</kbd> open
    </footer>
  </Command.Root>
</Dialog.Content>
