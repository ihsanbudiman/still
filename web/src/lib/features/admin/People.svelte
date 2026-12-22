<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Plus } from '@lucide/svelte';
  import { getPeople } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import Page from './Page.svelte';
  import PersonDialog, { type Selection } from './PersonDialog.svelte';

  const session = useSession();
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  let page = $state(1);
  let status = $state('all');
  let term = $state('');
  let search = $state('');
  let selection = $state.raw<Selection>();
  let timer: ReturnType<typeof setTimeout>;
  function filter() {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (!selection) {
        term = search.trim();
        page = 1;
      }
    }, 220);
  }
  onDestroy(() => clearTimeout(timer));
  function load(signal: AbortSignal) {
    return getPeople(new URLSearchParams({ state: status, page: String(page), q: term }), signal);
  }
</script>

<Page
  title="People"
  description="Manage accounts, requests and private links."
  resource={['people', status, term, String(page)]}
  {load}
>
  {#snippet actions()}
    <div class="field">
      <input
        type="search"
        aria-label="Find a person"
        placeholder="Find a person"
        autocomplete="off"
        maxlength="128"
        bind:value={search}
        oninput={filter}
      />
    </div>
    <div class="field">
      <select aria-label="Filter people" bind:value={status} onchange={() => (page = 1)}>
        <option value="all">All people</option>
        <option value="active">Active</option>
        <option value="inactive">Inactive</option>
        <option value="invited">Invited</option>
        <option value="requests">Requests</option>
        <option value="resets">Reset links</option>
      </select>
    </div>
    <Button onclick={() => (selection = { action: 'invite' })}><Plus />Invite</Button>
  {/snippet}
  {#snippet children(directory, changes)}
    <div class="panel">
      {#if directory.items.length}
        <table class="settings-table responsive">
          <thead>
            <tr>
              <th scope="col">Person</th><th scope="col">Role</th><th scope="col">Status</th><th
                scope="col"
              >
                <span class="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {#each directory.items as entry (entry.kind + entry.id)}
              {const member = $derived(entry.kind === 'member')}
              {const request = $derived(
                entry.kind === 'joinRequest' || entry.kind === 'resetRequest'
              )}
              <tr data-entry={entry.kind}>
                <td>
                  <div class="flex items-center gap-2.5">
                    <Avatar person={entry.name ? entry : null} size={28} />
                    <div>
                      {#if entry.name}
                        <div class="font-medium">
                          {entry.name}{#if member && entry.id === session.me.user.id}<span
                              class="ml-1 text-muted-foreground"
                            >
                              (you)
                            </span>{/if}
                        </div>
                      {/if}
                      <span class={{ 'text-muted-foreground': entry.name !== '' }}>
                        {entry.email}
                      </span>
                      {#if member}
                        <details class="text-xs text-muted-foreground">
                          <summary class="cursor-pointer">
                            Account ID · {entry.id.slice(0, 8)}
                          </summary>
                          <code class="select-all break-all">{entry.id}</code>
                        </details>
                      {/if}
                    </div>
                  </div>
                </td>
                <td class="capitalize">{entry.role || '—'}</td>
                <td>
                  {#if member}
                    <div class="flex items-center gap-1.5">
                      <span
                        class="size-1.5 rounded-full"
                        style:background={entry.active ? 'var(--green)' : 'var(--gray)'}
                      ></span>
                      {entry.active ? 'Active' : 'Inactive'}
                    </div>
                    <div class="text-xs text-muted-foreground">
                      {entry.lastActiveAt
                        ? 'Last active ' + date.format(new Date(entry.lastActiveAt))
                        : 'No activity yet'}
                    </div>
                  {:else if request}
                    <div>{entry.kind === 'joinRequest' ? 'Join request' : 'Reset request'}</div>
                    {#if entry.requestedAt}<div class="text-xs text-muted-foreground">
                        {date.format(new Date(entry.requestedAt))}
                      </div>{/if}
                  {:else}
                    <div>{entry.kind === 'invite' ? 'Invited' : 'Reset link'}</div>
                    {#if entry.expiresAt}<div class="text-xs text-muted-foreground">
                        Expires {date.format(new Date(entry.expiresAt))}
                      </div>{/if}
                  {/if}
                </td>
                <td>
                  <div class="flex flex-wrap justify-end gap-1.5">
                    {#if member}
                      <Button
                        variant="outline"
                        onclick={() => (selection = { action: 'manage', entry })}
                      >
                        Manage
                      </Button>
                    {:else}
                      <Button
                        variant="outline"
                        onclick={() => (selection = { action: 'issue', entry })}
                      >
                        {request ? 'Approve' : 'Resend'}
                      </Button>
                      <Button
                        variant="ghost"
                        onclick={() =>
                          (selection = { action: request ? 'dismiss' : 'revoke', entry })}
                      >
                        {request ? 'Dismiss' : 'Revoke'}
                      </Button>
                    {/if}
                  </div>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {:else}
        <p class="empty">No entries match this search or filter.</p>
      {/if}
      <footer class="dialog-footer flex-wrap">
        <span class="mr-auto text-muted-foreground tabular-nums">
          {directory.total}
          {directory.total === 1 ? 'entry' : 'entries'}
        </span>
        {#if directory.pageCount > 1 || page > 1}
          {#if directory.page <= directory.pageCount}<span>
              Page {directory.page} of {directory.pageCount}
            </span>{/if}
          <Button variant="outline" disabled={page === 1} onclick={() => page--}>Previous</Button>
          <Button variant="outline" disabled={page >= directory.pageCount} onclick={() => page++}>
            Next
          </Button>
        {/if}
      </footer>
    </div>
    {#if selection}
      <PersonDialog
        {selection}
        {changes}
        close={() => {
          selection = undefined;
          if (search.trim() !== term) filter();
        }}
      />
    {/if}
  {/snippet}
</Page>
