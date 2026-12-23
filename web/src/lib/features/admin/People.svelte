<script lang="ts">
  import { relativeTime } from '$lib/relative-time';
  import TableScroll from './TableScroll.svelte';
  import { onDestroy } from 'svelte';
  import { Ellipsis, Info, Plus, Search } from '@lucide/svelte';
  import { getPeople } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import Page from './Page.svelte';
  import PersonDialog, { type Selection } from './PersonDialog.svelte';

  const session = useSession();
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  let searchWidth = $state(190);
  let panelWidth = $state(760);
  const compact = $derived(panelWidth < 540);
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
  {#snippet summary(directory)}
    {directory.total}
    {directory.total === 1 ? 'entry' : 'entries'}{term || status !== 'all'
      ? ' matching this filter'
      : ' in this workspace'}.
  {/snippet}
  {#snippet actions()}
    <div class="field search-field" bind:clientWidth={searchWidth}>
      <Search aria-hidden="true" />
      <input
        type="search"
        aria-label="Find a person"
        placeholder={searchWidth < 148 ? 'Search' : 'Find a person'}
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
    <div class="panel" bind:clientWidth={panelWidth}>
      {#if directory.items.length}
        <TableScroll label="Workspace people">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Person</th><th scope="col">Role</th>
                {#if !compact}
                  <th scope="col">{status === 'active' ? 'Last active' : 'Activity'}</th>
                {/if}
                <th scope="col">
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
                {#snippet activity()}
                  {#if member}
                    {#if !entry.active}
                      <span class="rounded bg-muted px-2 py-1 text-xs">Inactive</span>
                      {#if entry.lastActiveAt}<time
                          class="block mt-1 text-xs text-muted-foreground"
                          datetime={entry.lastActiveAt}
                        >
                          {date.format(new Date(entry.lastActiveAt))}
                        </time>{/if}
                    {:else if entry.lastActiveAt}
                      <span class="sr-only">Active · Last active</span>
                      <time
                        class="text-muted-foreground"
                        datetime={entry.lastActiveAt}
                        title={date.format(new Date(entry.lastActiveAt))}
                      >
                        {relativeTime(entry.lastActiveAt)}
                      </time>
                    {:else}
                      <span class="sr-only">Active · </span><span class="text-muted-foreground">
                        No activity yet
                      </span>
                    {/if}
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
                {/snippet}
                <tr data-entry={entry.kind}>
                  <td>
                    <div class="identity flex items-center gap-2.5">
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
                        {#if member}
                          <details class="text-muted-foreground">
                            <summary
                              class="cursor-pointer list-none hover:text-foreground"
                              title="Show account ID"
                            >
                              {entry.email}
                              <Info class="inline size-3" aria-hidden="true" />
                              <span class="sr-only">Account ID · {entry.id.slice(0, 8)}</span>
                            </summary>
                            <code class="select-all break-all text-xs">{entry.id}</code>
                          </details>
                        {:else}
                          <span class={{ 'text-muted-foreground': entry.name !== '' }}>
                            {entry.email}
                          </span>
                        {/if}
                        {#if compact}
                          <div class="text-xs mt-0.5">{@render activity()}</div>
                        {/if}
                      </div>
                    </div>
                  </td>
                  {#if member || !compact}
                    <td class="capitalize">
                      {#if member}
                        <div class="field w-fit">
                          <select
                            class="role"
                            aria-label={'Role for ' + entry.email}
                            value={entry.role}
                            onchange={(event) => {
                              const proposedRole = event.currentTarget.value;
                              event.currentTarget.value = entry.role;
                              if (proposedRole !== entry.role)
                                selection = { action: 'manage', entry, proposedRole };
                            }}
                          >
                            <option value="admin">Admin</option>
                            <option value="member">Member</option>
                            <option value="viewer">Viewer</option>
                          </select>
                        </div>
                      {:else}{entry.role || '—'}{/if}
                    </td>
                  {/if}
                  {#if !compact}
                    <td>{@render activity()}</td>
                  {/if}
                  <td colspan={compact && !member ? 2 : 1}>
                    {#if compact && !member && entry.role}
                      <div class="mb-1 capitalize">{entry.role}</div>
                    {/if}
                    <div class="flex flex-wrap justify-end gap-1.5">
                      {#if member}
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          aria-label="Manage"
                          title="Manage account"
                          onclick={() => (selection = { action: 'manage', entry })}
                        >
                          <Ellipsis aria-hidden="true" />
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
        </TableScroll>
      {:else}
        <p class="empty">No entries match this search or filter.</p>
      {/if}
      {#if directory.pageCount > 1 || page > 1}
        <footer class="dialog-footer flex-wrap">
          {#if directory.page <= directory.pageCount}<span>
              Page {directory.page} of {directory.pageCount}
            </span>{/if}
          <Button variant="outline" disabled={page === 1} onclick={() => page--}>Previous</Button>
          <Button variant="outline" disabled={page >= directory.pageCount} onclick={() => page++}>
            Next
          </Button>
        </footer>
      {/if}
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

<style>
  summary::-webkit-details-marker {
    display: none;
  }
  .field select.role {
    width: auto;
    height: 30px;
    field-sizing: content;
  }
  th:first-child {
    width: 41%;
  }
  th:nth-child(2) {
    width: 24%;
  }
  @container (width < 540px) {
    table {
      --table-min: 0;
      --cell-pad: 6px;
      table-layout: fixed;
    }
    th:first-child {
      width: auto;
    }
    th:nth-child(2) {
      width: 102px;
    }
    th:last-child {
      width: 40px;
    }
    .identity {
      gap: 7px;
    }
    .identity > div {
      min-width: 0;
    }
    .field select.role {
      max-width: 90px;
      padding-left: 8px;
      font-size: 12px;
    }
  }
  @container (width < 340px) {
    .identity :global(.avatar) {
      display: none;
    }
  }
  @container (width < 405px) {
    div.field.search-field {
      width: 121px;
    }
  }
</style>
