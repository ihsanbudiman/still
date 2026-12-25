<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { Plus } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, Dialog } from '$lib/design-system';
  import { failure, newRetryKey, retryable, unauthorized } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import CreateTokenDialog from './CreateTokenDialog.svelte';
  import TableScroll from '../admin/TableScroll.svelte';
  import { scopeLabel, tokenState, tokenStateLabel, type Token, type TokenState } from './tokens';

  const session = useSession();
  const client = useQueryClient();
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  let now = $state(Date.now());
  let timer: ReturnType<typeof setInterval> | undefined;
  let createOpen = $state(false);
  let revokeTarget = $state.raw<Token>();
  let revokeBusy = $state(false);
  let revokeError = $state('');
  let revokeRetry = $state.raw<(() => void) | undefined>();
  let revokeKey = '';

  const tokensKey = () => [...session.scope, 'account', 'tokens'];
  const query = createQuery(() => ({
    queryKey: tokensKey(),
    queryFn: async ({ signal }) => {
      const tag = session.me.sessionTag;
      try {
        return await request<Token[]>('/api/v1/account/tokens', { signal });
      } catch (error) {
        if (unauthorized(error)) session.expire(tag);
        throw error;
      }
    },
    gcTime: 0
  }));
  const tokens = $derived(query.data ?? []);

  onMount(() => {
    timer = setInterval(() => (now = Date.now()), 60_000);
  });
  onDestroy(() => clearInterval(timer));

  function tone(state: TokenState) {
    return state === 'active' ? 'green' : state === 'expired' ? 'amber' : 'red';
  }

  function refresh() {
    return client.invalidateQueries({ queryKey: tokensKey() });
  }

  function openRevoke(token: Token) {
    revokeError = '';
    revokeRetry = undefined;
    revokeKey = newRetryKey();
    revokeTarget = token;
  }

  function closeRevoke() {
    if (revokeBusy) return;
    revokeTarget = undefined;
    revokeError = '';
    revokeRetry = undefined;
    revokeKey = '';
  }

  async function revoke() {
    if (!revokeTarget || revokeBusy) return;
    const target = revokeTarget;
    if (!revokeKey) revokeKey = newRetryKey();
    const key = revokeKey;
    revokeBusy = true;
    revokeError = '';
    const tag = session.me.sessionTag;
    try {
      await request('/api/v1/account/tokens/{id}', {
        method: 'DELETE',
        path: { id: target.id },
        data: {},
        retryKey: key
      });
      revokeTarget = undefined;
      revokeKey = '';
      revokeRetry = undefined;
      await refresh();
    } catch (error) {
      if (unauthorized(error)) {
        session.expire(tag);
        return;
      }
      if (retryable(error)) {
        revokeError = 'Could not confirm the revocation. Retry to safely check or complete it.';
        revokeRetry = () => void revoke();
      } else {
        revokeError = failure(error);
        revokeKey = '';
        revokeRetry = undefined;
      }
    } finally {
      revokeBusy = false;
    }
  }
</script>

<section class="grid gap-3" aria-labelledby="access-tokens-title">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div class="grow basis-[260px]">
      <h2 id="access-tokens-title" class="text-base font-semibold tracking-[-0.01em]">
        Access tokens (MCP)
      </h2>
      <p class="mt-[3px] text-muted-foreground">
        Use a personal token to connect Claude Code or another MCP client. Tokens act with your
        permissions and can be revoked at any time.
      </p>
    </div>
    <Button onclick={() => (createOpen = true)}><Plus />Create token</Button>
  </div>

  <div class="panel">
    {#if query.isPending}
      <p class="empty" role="status">Loading access tokens…</p>
    {:else if query.isError}
      <div class="empty" role="alert">
        <p class="mb-3">{failure(query.error)}</p>
        <Button variant="outline" disabled={query.isFetching} onclick={() => query.refetch()}>
          Retry
        </Button>
      </div>
    {:else if tokens.length}
      <TableScroll label="My access tokens">
        <table class="settings-table">
          <thead>
            <tr>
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
            {#each tokens as token (token.id)}
              {const state = $derived(tokenState(token, now))}
              <tr>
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
                    <Button variant="ghost" size="sm" onclick={() => openRevoke(token)}>
                      Revoke
                    </Button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </TableScroll>
    {:else}
      <p class="empty">No access tokens yet. Create one to connect an MCP client.</p>
    {/if}
  </div>
</section>

{#if createOpen}
  <CreateTokenDialog close={() => (createOpen = false)} onChanged={refresh} />
{/if}

{#if revokeTarget}
  <Dialog.Root
    open={true}
    onOpenChange={(open) => {
      if (!open) closeRevoke();
    }}
  >
    <Dialog.Content
      class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
      showCloseButton={!revokeBusy}
      escapeKeydownBehavior={revokeBusy ? 'ignore' : 'close'}
      interactOutsideBehavior={revokeBusy ? 'ignore' : 'close'}
    >
      <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Revoke token?</Dialog.Title>
      <div class="grid gap-3 px-[22px] pt-1 pb-4">
        <Dialog.Description>{revokeTarget.name} · {revokeTarget.prefix}</Dialog.Description>
        <p>This token stops working immediately. External clients using it will lose access.</p>
        {#if revokeError}
          <div role="alert" class="flex flex-wrap items-center gap-2">
            <span class="grow text-destructive">{revokeError}</span>
            {#if revokeRetry}
              <Button variant="outline" disabled={revokeBusy} onclick={revokeRetry}>Retry</Button>
            {/if}
          </div>
        {/if}
      </div>
      <footer class="dialog-footer">
        <Button variant="outline" disabled={revokeBusy} onclick={closeRevoke}>Cancel</Button>
        <Button variant="destructive" disabled={revokeBusy} onclick={() => void revoke()}>
          {revokeBusy ? 'Revoking…' : 'Revoke'}
        </Button>
      </footer>
    </Dialog.Content>
  </Dialog.Root>
{/if}

<style>
  .panel {
    background: var(--card);
    box-shadow: var(--raised);
    border-radius: 12px;
    overflow: clip;
  }
  .panel :global(.settings-table) {
    width: 100%;
    text-align: left;
    --table-min: 880px;
  }
  .panel :global(.settings-table th),
  .panel :global(.settings-table td) {
    white-space: nowrap;
  }
  .panel :global(.settings-table thead th) {
    white-space: nowrap;
    padding: 0 var(--cell-pad, 18px);
    height: 34px;
    border-bottom: 1px solid var(--border);
    background: color-mix(in oklab, var(--card), var(--muted) 55%);
    color: var(--muted-foreground);
    font-size: 12px;
    font-weight: 500;
  }
  .panel :global(.settings-table tbody :is(td, th)) {
    height: 48px;
    padding: 6px var(--cell-pad, 18px);
  }
  .panel :global(.settings-table tbody tr + tr) {
    border-top: 1px solid var(--border-subtle);
  }
  .panel :global(.settings-table tbody tr:hover) {
    background: color-mix(in oklab, var(--card), var(--foreground) 1.8%);
  }
  .empty {
    padding: 40px 16px;
    text-align: center;
    color: var(--muted-foreground);
  }
</style>
