<script lang="ts">
  import { Command, computeCommandScore } from 'bits-ui';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import { goto } from '$app/navigation';
  import {
    CircleUserRound,
    Files,
    Inbox,
    Keyboard,
    Monitor,
    Plus,
    Search,
    SunMoon
  } from '@lucide/svelte';
  import * as Dialog from './ui/dialog';
  import { myWork, views, viewPath } from '$lib/state/navigation';
  import { applyTheme, toggleTheme } from '$lib/state/theme';
  import { searchIssues, type Issue, type Project } from '$lib/api/client';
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
    { name: 'Go to docs', icon: Files, run: () => goto(viewPath(projectKey, 'docs')) },
    { name: 'Go to inbox', icon: Inbox, run: () => goto('/inbox') },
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
  const client = useQueryClient();
  const session = useSession();
  const projectId = $derived(
    client
      .getQueryData<Project[]>([...session.scope, 'projects'])
      ?.find((p) => p.key === projectKey)?.id
  );
  const term = $derived(query.trim());
  let submitted = $state('');
  $effect(() => {
    const next = term;
    const timer = setTimeout(() => (submitted = next), 150);
    return () => clearTimeout(timer);
  });
  const search = createQuery(() => {
    const q = submitted;
    return {
      queryKey: [...session.scope, 'search', projectId, q],
      queryFn: ({ signal }) => searchIssues(new URLSearchParams({ q }), signal),
      enabled: !!q && q === term
    };
  });
  const pending = $derived(!!term && (term !== submitted || search.isFetching || search.isPending));
  const failed = $derived(!!term && !pending && search.isError);
  const hits = $derived(!term ? issues.slice(0, 4) : pending || failed ? [] : (search.data ?? []));
  // Server hits may match a label or a person, neither of which is part of the item text.
  const actions = $derived(
    !term
      ? commands
      : commands
          .map((command) => ({ command, score: computeCommandScore(command.name, term) }))
          .filter((item) => item.score > 0)
          .sort((a, b) => b.score - a.score)
          .map((item) => item.command)
  );
  let selected = $derived(hits[0]?.key ?? actions[0]?.name ?? '');
</script>

<Dialog.Content
  onOpenAutoFocus={() => input?.focus()}
  showCloseButton={false}
  class="top-[min(14dvh,110px)] max-h-[80dvh] max-w-[min(580px,100%_-_32px)] translate-y-0"
>
  <Dialog.Title class="sr-only">Search</Dialog.Title>
  <Command.Root
    loop
    label="Search"
    shouldFilter={false}
    bind:value={selected}
    class="flex min-h-0 flex-col"
  >
    <div class="flex items-center gap-2.5 border-b px-[15px] text-muted-foreground">
      <Search />
      <Command.Input
        bind:ref={input}
        bind:value={query}
        aria-label="Search"
        placeholder="Search issues and commands"
        maxlength={200}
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
        {#if !pending && !failed}
          <Command.Empty class="p-8 text-center text-muted-foreground">Nothing found</Command.Empty>
        {/if}
        {#if hits.length}
          <Command.Group value="issues">
            <Command.GroupHeading class={heading}>Issues</Command.GroupHeading>
            <Command.GroupItems>
              {#each hits as issue (issue.key)}
                <Command.Item
                  class={option}
                  value={issue.key}
                  onSelect={() => {
                    close();
                    if (issue.key.startsWith(projectKey + '-')) openIssue(issue.key);
                    else void goto('/issue/' + encodeURIComponent(issue.key));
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
        {/if}
        {#if actions.length}
          <Command.Group value="commands">
            <Command.GroupHeading class={heading}>Commands</Command.GroupHeading>
            <Command.GroupItems>
              {#each actions as command (command.name)}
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
        {/if}
      </Command.Viewport>
    </Command.List>
    {#if pending}
      <p role="status" class="px-4 pb-3 text-muted-foreground">Searching issues…</p>
    {:else if failed}
      <p role="alert" class="px-4 pb-3">
        {failure(search.error)}
        <button class="underline" onclick={() => search.refetch()}>Retry search</button>
      </p>
    {/if}
    <footer class="dialog-footer justify-start py-2 text-xs text-muted-foreground">
      <kbd>↑</kbd><kbd>↓</kbd> move <kbd class="ml-2">↵</kbd> open
    </footer>
  </Command.Root>
</Dialog.Content>
