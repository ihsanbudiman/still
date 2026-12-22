<script lang="ts">
  import { getAuditLog } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import Page from './Page.svelte';
  let category = $state('all');
  let pages = $state<string[]>(['']);
  const before = $derived(pages[pages.length - 1]);
  const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  function load(signal: AbortSignal) {
    const query = new URLSearchParams({ category });
    if (before) query.set('before', before);
    return getAuditLog(query, signal);
  }
</script>

<Page
  title="Activity log"
  description="Workspace changes and activity in projects you can access."
  resource={['audit', category, before]}
  {load}
>
  {#snippet actions()}
    <div class="field">
      <select aria-label="Filter activity" bind:value={category} onchange={() => (pages = [''])}>
        <option value="all">All activity</option>
        <option value="workspace">Workspace</option>
        <option value="people">People</option>
        <option value="security">Security</option>
        <option value="project">Projects</option>
        <option value="transfer">Transfers</option>
      </select>
    </div>
  {/snippet}
  {#snippet children(page)}
    <div class="panel">
      {#if page.items.length}
        <table class="settings-table responsive">
          <thead>
            <tr>
              <th scope="col">Person</th><th scope="col">Change</th><th scope="col">Scope</th><th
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
                    <Avatar person={entry.actor} size={26} />{entry.actor.name}
                  </div>
                </td>
                <td>
                  <p class="font-medium first-letter:uppercase">
                    {entry.action.replaceAll(/[._]/g, ' ')}
                  </p>
                  {#if entry.subject}<p>{entry.subject}</p>{/if}
                  {#if entry.detail}<p class="text-xs text-muted-foreground">{entry.detail}</p>{/if}
                </td>
                <td>
                  <p>{entry.projectKey ?? 'Workspace'}</p>
                  <p class="text-xs text-muted-foreground capitalize">
                    {entry.category} · {entry.source}
                  </p>
                </td>
                <td class="text-xs text-muted-foreground tabular-nums">
                  <time datetime={entry.createdAt}>{time.format(new Date(entry.createdAt))}</time>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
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
