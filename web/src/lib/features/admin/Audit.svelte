<script lang="ts">
  import TableScroll from './TableScroll.svelte';
  import { getAuditLog } from '$lib/api/client';
  import { Avatar, Button, Select } from '$lib/design-system';
  import Page from './Page.svelte';
  const categories = [
    { value: 'all', label: 'All activity' },
    { value: 'workspace', label: 'Workspace' },
    { value: 'people', label: 'People' },
    { value: 'security', label: 'Security' },
    { value: 'project', label: 'Projects' },
    { value: 'transfer', label: 'Transfers' }
  ];
  let category = $state('all');
  const sourceLabel = (source: string) => (source === 'github' ? 'through GitHub' : source);
  let pages = $state<string[]>(['']);
  const before = $derived(pages[pages.length - 1]);
  const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  const compact = new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit'
  });
  function load(signal: AbortSignal) {
    const query = new URLSearchParams({ category });
    if (before) query.set('before', before);
    return getAuditLog(query, signal);
  }
</script>

<Page
  title="Activity log"
  description="Who changed what in the workspace."
  resource={['audit', category, before]}
  {load}
>
  {#snippet actions()}
    <div class="field">
      <Select
        variant="compact"
        label="Filter activity"
        options={categories}
        bind:value={category}
        onchange={() => (pages = [''])}
      />
    </div>
  {/snippet}
  {#snippet children(page)}
    <div class="panel">
      {#if page.items.length}
        <TableScroll label="Workspace activity">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Person</th><th scope="col">Change</th><th
                  class="text-right"
                  scope="col"
                >
                  When
                </th>
              </tr>
            </thead>
            <tbody>
              {#each page.items as entry (entry.id)}
                <tr>
                  <td>
                    <div class="flex items-center gap-2 font-medium">
                      <Avatar person={entry.actor} size={20} />{entry.actor.name}
                    </div>
                  </td>
                  <td>
                    <details>
                      <summary class="cursor-pointer first-letter:uppercase hover:underline">
                        {entry.action.replaceAll(/[._]/g, ' ')}{#if entry.projectKey}
                          · {entry.projectKey}{/if}
                      </summary>
                      {#if entry.subject}<p>{entry.subject}</p>{/if}
                      {#if entry.detail}<p class="text-muted-foreground">{entry.detail}</p>{/if}
                      <p class="text-xs text-muted-foreground">
                        {entry.projectKey ?? 'Workspace'} · {entry.category} ·
                        <span class={entry.source === 'github' ? 'normal-case' : 'capitalize'}>
                          {sourceLabel(entry.source)}
                        </span>
                      </p>
                    </details>
                  </td>
                  <td class="text-right text-muted-foreground tabular-nums">
                    <time datetime={entry.createdAt} title={time.format(new Date(entry.createdAt))}>
                      {compact.format(new Date(entry.createdAt))}
                    </time>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else}
        <p class="empty">No activity to show for this filter.</p>
      {/if}
      {#if before || page.nextBefore}
        <footer class="dialog-footer">
          <span class="mr-auto text-muted-foreground">Page {pages.length}</span>
          <Button variant="outline" disabled={!before} onclick={() => pages.pop()}>Previous</Button>
          <Button
            variant="outline"
            disabled={!page.nextBefore}
            onclick={() => {
              if (page.nextBefore) pages.push(page.nextBefore);
            }}
          >
            Next
          </Button>
        </footer>
      {/if}
    </div>
  {/snippet}
</Page>
