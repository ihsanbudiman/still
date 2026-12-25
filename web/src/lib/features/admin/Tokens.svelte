<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { request } from '$lib/api/client';
  import { Avatar, Badge, Button, Dialog, Select } from '$lib/design-system';
  import {
    filterTokens,
    scopeLabel,
    tokenState,
    tokenStateLabel,
    type Token,
    type TokenFilter
  } from '../account/tokens';
  import Page from './Page.svelte';
  import Feedback from './Feedback.svelte';
  import TableScroll from './TableScroll.svelte';

  const filters = [
    { value: 'all', label: 'All tokens' },
    { value: 'active', label: 'Active' },
    { value: 'expired', label: 'Expired' },
    { value: 'revoked', label: 'Revoked' }
  ];
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  let filter = $state<TokenFilter>('all');
  let now = $state(Date.now());
  let timer: ReturnType<typeof setInterval> | undefined;
  let confirming = $state.raw<Token>();

  onMount(() => {
    timer = setInterval(() => (now = Date.now()), 60_000);
  });
  onDestroy(() => clearInterval(timer));

  function load(signal: AbortSignal) {
    return request<Token[]>('/api/v1/admin/tokens', { signal });
  }

  function tone(state: ReturnType<typeof tokenState>) {
    return state === 'active' ? 'green' : state === 'expired' ? 'amber' : 'red';
  }

  function openConfirm(token: Token, changes: { clear: () => void }) {
    changes.clear();
    confirming = token;
  }

  async function revoke(changes: {
    save: (
      send: (key: string) => Promise<unknown>,
      notice: string,
      options?: { success?: () => void }
    ) => Promise<void>;
    locked: boolean;
  }) {
    if (!confirming || changes.locked) return;
    const target = confirming;
    await changes.save(
      (key) =>
        request('/api/v1/admin/tokens/{id}', {
          method: 'DELETE',
          path: { id: target.id },
          data: {},
          retryKey: key
        }),
      'Token revoked.',
      {
        success() {
          confirming = undefined;
        }
      }
    );
  }
</script>

<Page
  title="Access tokens"
  description="Personal tokens people use to connect external AI clients."
  resource={['tokens']}
  {load}
>
  {#snippet actions()}
    <div class="field">
      <Select
        variant="compact"
        label="Filter tokens"
        options={filters}
        bind:value={() => filter, (next) => (filter = next as TokenFilter)}
      />
    </div>
  {/snippet}
  {#snippet children(tokens, changes)}
    {const visible = $derived(filterTokens(tokens, filter, now))}
    <div class="panel">
      {#if visible.length}
        <TableScroll label="Workspace access tokens">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Owner</th>
                <th scope="col">Name</th>
                <th scope="col">Prefix</th>
                <th scope="col">Scopes</th>
                <th scope="col">Created</th>
                <th scope="col">Last used</th>
                <th scope="col">Expires</th>
                <th scope="col">State</th>
                <th scope="col"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {#each visible as token (token.id)}
                {const state = $derived(tokenState(token, now))}
                <tr>
                  <td>
                    <div class="flex items-center gap-2">
                      <Avatar person={token.owner ?? null} size={20} />
                      <span class="font-medium">{token.owner?.name ?? 'Unknown'}</span>
                    </div>
                  </td>
                  <td class="font-medium">{token.name}</td>
                  <td><code class="text-xs">{token.prefix}</code></td>
                  <td>
                    <div class="flex flex-nowrap items-center gap-1">
                      {#each token.scopes as scope (scope)}
                        <Badge variant="solid">{scopeLabel(scope)}</Badge>
                      {/each}
                    </div>
                  </td>
                  <td class="text-muted-foreground tabular-nums">
                    <time datetime={token.createdAt} title={date.format(new Date(token.createdAt))}>
                      {date.format(new Date(token.createdAt))}
                    </time>
                  </td>
                  <td class="text-muted-foreground tabular-nums">
                    {#if token.lastUsedAt}
                      <time
                        datetime={token.lastUsedAt}
                        title={date.format(new Date(token.lastUsedAt))}
                      >
                        {date.format(new Date(token.lastUsedAt))}
                      </time>
                    {:else}
                      Never
                    {/if}
                  </td>
                  <td class="text-muted-foreground tabular-nums">
                    <time datetime={token.expiresAt} title={date.format(new Date(token.expiresAt))}>
                      {date.format(new Date(token.expiresAt))}
                    </time>
                  </td>
                  <td>
                    <Badge variant="tinted" tone={tone(state)} dot>{tokenStateLabel(state)}</Badge>
                  </td>
                  <td class="text-right">
                    {#if state !== 'revoked'}
                      <Button variant="ghost" size="sm" onclick={() => openConfirm(token, changes)}>
                        Revoke
                      </Button>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else if tokens.length}
        <p class="empty">No tokens match this filter.</p>
      {:else}
        <p class="empty">No access tokens yet. People create them in Account.</p>
      {/if}
    </div>
    {#if confirming}
      <Dialog.Root
        open={true}
        onOpenChange={(open) => {
          if (!open && !changes.pending) {
            changes.clear();
            confirming = undefined;
          }
        }}
      >
        <Dialog.Content
          class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
          showCloseButton={!changes.pending}
          escapeKeydownBehavior={changes.pending ? 'ignore' : 'close'}
          interactOutsideBehavior={changes.pending ? 'ignore' : 'close'}
        >
          <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Revoke token?</Dialog.Title>
          <div class="grid gap-3 px-[22px] pt-1 pb-4">
            <Dialog.Description>
              {confirming.name} · {confirming.prefix}
              {#if confirming.owner}· {confirming.owner.name}{/if}
            </Dialog.Description>
            <p>This token stops working immediately. External clients using it will lose access.</p>
          </div>
          <Feedback {changes} modal />
          <footer class="dialog-footer">
            <Button
              variant="outline"
              disabled={changes.pending}
              onclick={() => {
                changes.clear();
                confirming = undefined;
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={changes.locked}
              onclick={() => void revoke(changes)}
            >
              {changes.pending ? 'Revoking…' : 'Revoke'}
            </Button>
          </footer>
        </Dialog.Content>
      </Dialog.Root>
    {/if}
  {/snippet}
</Page>

<style>
  table {
    --table-min: 920px;
  }
  th,
  td {
    white-space: nowrap;
  }
</style>
