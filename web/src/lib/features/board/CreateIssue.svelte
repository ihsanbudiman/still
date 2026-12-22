<script lang="ts">
  import { ChevronRight, RefreshCw } from '@lucide/svelte';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import Menu from '$lib/components/Menu.svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import StatusMark from './StatusMark.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import {
    columns,
    people,
    personIds,
    priorities,
    types,
    sprints,
    type Column,
    type Issue,
    type Person
  } from './fixtures';

  let { initial, sprint }: { initial: Column; sprint: keyof typeof sprints } = $props();
  let input: HTMLInputElement;
  let type = $state<Issue['type']>('Task');
  let priority = $state<Issue['priority']>('Medium');
  let status = $state<Column>();
  let assignee = $state<Person>('none');
  let selectedSprint = $state<Issue['sprint']>();
  const current = $derived(status ?? initial);
  const stage = $derived(selectedSprint ?? (sprint === 'all' ? 'backlog' : sprint));
  const sprintNames = { '24': sprints['24'].name, '25': sprints['25'].name, backlog: 'Backlog' };
  const chip = buttonVariants({ variant: 'outline', size: 'sm' });
</script>

<Dialog.Content
  onOpenAutoFocus={() => input?.focus()}
  class="top-[min(14dvh,110px)] max-h-[80dvh] max-w-[min(640px,100%_-_32px)] translate-y-0"
>
  <header class="flex items-center gap-2 px-[18px] pt-3.5 pb-1.5">
    <span class="project-mark" aria-hidden="true">W</span>
    <span class="text-muted-foreground">Warung POS</span><ChevronRight />
    <Dialog.Title class="text-[13px]">New issue</Dialog.Title>
  </header>
  <div class="overflow-auto px-[18px] pt-1.5 pb-4">
    <input
      bind:this={input}
      class="w-full py-1 text-[18px] font-semibold tracking-[-.015em] outline-none"
      placeholder="Issue title"
      aria-label="Issue title"
      autocomplete="off"
    />
    <textarea
      class="mt-1 w-full min-h-[90px] resize-none text-[14px] leading-[1.55] outline-none"
      rows={4}
      placeholder="Add a description"
      aria-label="Description"></textarea>
    <div class="flex flex-wrap gap-1.5 pt-2">
      <Menu
        label="Type"
        class={chip}
        items={types.map((name) => ({ name, selected: name === type, run: () => (type = name) }))}
      >
        <IssueType {type} />{type}
      </Menu>
      <Menu
        label="Status"
        class={chip}
        items={columns.map((column) => ({
          name: column.name,
          selected: column.id === current.id,
          run: () => (status = column)
        }))}
      >
        <StatusMark column={current} />{current.name}
      </Menu>
      <Menu
        label="Priority"
        class={chip}
        items={priorities.map((name) => ({
          name,
          selected: name === priority,
          run: () => (priority = name)
        }))}
      >
        <PriorityMark {priority} />{priority}
      </Menu>
      <Menu
        label="Assignee"
        class={chip}
        items={personIds.map((person) => ({
          name: people[person].name,
          person,
          selected: person === assignee,
          run: () => (assignee = person)
        }))}
      >
        <Avatar person={assignee} />{people[assignee].name}
      </Menu>
      <Menu
        label={stage === 'backlog' ? 'Sprint' : undefined}
        class={chip}
        items={(Object.keys(sprintNames) as Issue['sprint'][]).map((id) => ({
          name: sprintNames[id],
          selected: id === stage,
          run: () => (selectedSprint = id)
        }))}
      >
        <RefreshCw />{sprintNames[stage]}
      </Menu>
    </div>
  </div>
  <footer class="dialog-footer flex-wrap">
    <Dialog.Description class="mr-auto text-xs">
      Preview only. Issues can’t be saved yet.
    </Dialog.Description>
    <Dialog.Close>
      {#snippet child({ props })}<Button variant="outline" {...props}>Cancel</Button>{/snippet}
    </Dialog.Close>
    <Button disabled>Create issue</Button>
  </footer>
</Dialog.Content>
