<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import {
    getIssue,
    getLinks,
    type IssueLink,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import { ProgressRing } from '$lib/design-system';
  import { parseIssueKey } from '$lib/state/navigation';
  import { failure } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { relationships } from '../collaboration/relationships';
  import IssueType from '../board/IssueType.svelte';
  import StatusMark from '../board/StatusMark.svelte';

  let {
    issue,
    options,
    editing
  }: {
    /** The story or epic, or undefined if it was deleted. */
    issue?: IssueRef;
    options?: IssueOptions;
    editing: boolean;
  } = $props();
  const session = useSession();
  const limit = 20;
  let all = $state(false);
  const number = $derived(parseIssueKey(issue?.key)?.number);
  // Same entry as the issue panel, so every write to an issue refreshes it.
  const detail = createQuery(() => {
    const project = options?.project;
    const target = number;
    return {
      queryKey: [...session.scope, 'issue', project?.id, target],
      enabled: !!project && !!target,
      refetchOnMount: 'always' as const,
      queryFn: ({ signal }) => getIssue(project!.key, target!, signal)
    };
  });
  const story = $derived(detail.data?.id === issue?.id ? detail.data : undefined);
  const children = $derived(story?.children ?? []);
  // Only this block reads every page of links. The key still shares the
  // prefix that a project refresh invalidates.
  const related = createQuery(() => {
    const project = options?.project.id;
    const id = issue?.id;
    return {
      queryKey: [...session.scope, 'issueLinks', project, id, 'all'],
      enabled: !!project && !!id,
      refetchOnMount: 'always' as const,
      queryFn: async ({ signal }) => {
        const result: IssueLink[] = [];
        for (let page = 1, pages = 1; page <= pages; page++) {
          const query = new URLSearchParams({ page: String(page), limit: '100' });
          const links = await getLinks(id!, query, signal);
          result.push(...links.issues);
          pages = Math.ceil(links.issueCount / 100);
        }
        return result;
      }
    };
  });
  const links = $derived(related.data ?? []);
  const loading = $derived(!story || !related.data);
  const failed = $derived(detail.isError ? detail : related.isError ? related : undefined);
  const shown = $derived(all ? children : children.slice(0, limit));
  const shownLinks = $derived(all ? links : links.slice(0, limit));
  // Every listed issue counts once, even if it is linked in several ways.
  const progress = $derived.by(() => {
    const listed = new Map(
      [...children, ...links.map((link) => link.issue)].map((item) => [item.id, item.columnId])
    );
    const done = new Set(
      options?.columns.filter((column) => column.category === 'done').map((column) => column.id)
    );
    return { total: listed.size, done: [...listed.values()].filter((id) => done.has(id)).length };
  });
  const path = (key: string) => (editing ? undefined : '/issue/' + encodeURIComponent(key));
</script>

{#snippet row(item: IssueRef, relation?: string)}
  {const column = $derived(options?.columns.find((entry) => entry.id === item.columnId))}
  <svelte:element this={editing ? 'div' : 'a'} class="ds-list-row" href={path(item.key)}>
    {#if column}<StatusMark {column} />{/if}
    {#if relation}<span class="key">{relation}</span>{/if}
    <span class="key">{item.key}</span>
    <span class="grow truncate" title={item.title}>{item.title}</span>
    {#if column}<span class="status">{column.name}</span>{/if}
    <Avatar person={item.assignee} />
  </svelte:element>
{/snippet}

{#if issue}
  <div
    class={['story ds-box', { editing }]}
    role="group"
    aria-label={issue.key + ' · ' + issue.title}
  >
    <svelte:element this={editing ? 'div' : 'a'} class="ds-list-row head" href={path(issue.key)}>
      <IssueType type={issue.type} />
      <span class="key">{issue.key}</span>
      <span class="grow truncate font-semibold" title={issue.title}>{issue.title}</span>
      {#if !loading && progress.total}
        <ProgressRing done={progress.done} total={progress.total} />
      {/if}
    </svelte:element>
    {#each shown as child (child.id)}{@render row(child)}{/each}
    {#if links.length}
      <div class="ds-list-row note section">Linked issues</div>
      {#each shownLinks as link (link.id)}
        {@render row(link.issue, relationships[link.kind] ?? link.kind)}
      {/each}
    {/if}
    {#if children.length > shown.length || links.length > shownLinks.length}
      <button type="button" class="ds-list-row note" onclick={() => (all = true)}>
        Show all {children.length + links.length}
      </button>
    {/if}
    {#if failed}
      <div class="ds-list-row" role="alert">
        <span class="grow">{failure(failed.error)}</span>
        <Button size="sm" variant="ghost" onclick={() => failed.refetch()}>Retry</Button>
      </div>
    {:else if loading}
      <div class="ds-list-row note" role="status">Loading issues…</div>
    {:else if !progress.total}
      <div class="ds-list-row note">
        {issue.type === 'epic' ? 'No issues yet.' : 'No sub-tasks or linked issues yet.'}
      </div>
    {/if}
  </div>
{:else}
  <div class={['story ds-box', { editing }]}>
    <div class="ds-list-row note">Unavailable story</div>
  </div>
{/if}

<style>
  .story {
    margin-block: 10px 16px;
    background: var(--card);
    font-size: 13px;
    line-height: 1.4;
    letter-spacing: normal;
    white-space: normal;
  }
  .story .ds-list-row {
    color: var(--foreground);
    text-align: start;
    text-decoration: none;
  }
  .story .head {
    background: color-mix(in oklab, var(--background), var(--muted) 70%);
  }
  .story .key,
  .story .status,
  .story .note {
    color: var(--muted-foreground);
  }
  .story .key,
  .story .status {
    flex: none;
  }
  .story .status {
    font-size: 12px;
  }
  .story .section {
    min-height: 28px;
    padding-block: 3px;
    font-size: 12px;
    background: color-mix(in oklab, var(--background), var(--muted) 35%);
  }
  :global(.ProseMirror-selectednode) > .story.editing {
    box-shadow: 0 0 0 2px var(--accent-foreground);
  }
</style>
