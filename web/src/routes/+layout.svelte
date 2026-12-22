<script lang="ts">
  import '@fontsource-variable/geist';
  import '@fontsource-variable/geist-mono';
  import '../app.css';
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import {
    QueryClient,
    QueryClientProvider,
    QueryCache,
    MutationCache
  } from '@tanstack/svelte-query';
  import { getMe, logout, type Me } from '$lib/api/client';
  import { failure, retryable, unauthorized } from '$lib/state/requests';
  import { provideSession, scopeFor } from '$lib/state/session';
  import { Deletions } from '$lib/state/deletions.svelte';
  import { clearIssueDrafts } from '$lib/features/issues/drafts';
  import { ProjectMoves } from '$lib/features/board/move-state.svelte';
  import { returnPath } from '$lib/state/navigation';
  import Notice from '$lib/components/Notice.svelte';

  let { children } = $props();
  const deletions = new Map<string, Deletions>();
  const moves = new Map<string, ProjectMoves>();
  let me = $state.raw<Me>();
  let client = $state.raw<QueryClient>();
  let checking = $state(true);
  let error = $state('');
  let signOutError = $state('');
  let signingOut = $state(false);
  let controller: AbortController | undefined;
  const loginPage = $derived(page.route.id === '/login');

  function clear() {
    controller?.abort();
    client?.clear();
    moves.clear();
    deletions.clear();
    clearIssueDrafts();
    client = undefined;
    me = undefined;
    checking = false;
    signOutError = '';
    error = '';
  }

  function signedIn(identity: Me) {
    clear();
    me = identity;
    function onError(error: unknown) {
      if (client === sessionClient && unauthorized(error)) clear();
    }
    const sessionClient = new QueryClient({
      queryCache: new QueryCache({
        onError(error, query) {
          onError(error);
          // A denied read invalidates the previous snapshot. A later network
          // failure must not make those rows usable as stale data again.
          if (!retryable(error)) {
            if (query.state.data !== undefined)
              query.setState({ data: undefined, dataUpdatedAt: 0 });
            // Switching unit, date range or event cursor must not recover
            // another snapshot of a resource that was just denied.
            const family = query.meta?.resourceKey;
            if (Array.isArray(family))
              sessionClient.removeQueries({ queryKey: family, type: 'inactive' });
          }
        }
      }),
      mutationCache: new MutationCache({ onError }),
      defaultOptions: {
        queries: { retry: false, refetchOnWindowFocus: false, networkMode: 'always' },
        mutations: { retry: false, networkMode: 'always' }
      }
    });
    client = sessionClient;
  }

  async function check() {
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    error = '';
    try {
      const identity = await getMe(signal);
      if (signal.aborted) return;
      if (!me || JSON.stringify(identity) !== JSON.stringify(me)) signedIn(identity);
      else await client?.invalidateQueries();
    } catch (err) {
      if (signal.aborted) return;
      if (unauthorized(err)) clear();
      else if (!me) error = failure(err);
      else await client?.invalidateQueries();
    } finally {
      if (!signal.aborted) checking = false;
    }
  }

  async function signOut() {
    if (signingOut) return;
    signingOut = true;
    signOutError = '';
    controller?.abort();
    try {
      await logout();
    } catch (err) {
      if (!unauthorized(err)) {
        signOutError = failure(err);
        signingOut = false;
        return;
      }
    }
    await goto('/login', { replaceState: true });
    clear();
    signingOut = false;
  }

  const scope = $derived(me ? scopeFor(me) : []);
  provideSession({
    get me() {
      return me!;
    },
    get scope() {
      return scope;
    },
    get signingOut() {
      return signingOut;
    },
    deletionsFor(projectId) {
      const current = deletions.get(projectId);
      if (current) return current;
      const state = new Deletions();
      deletions.set(projectId, state);
      return state;
    },
    movesFor(projectId) {
      const current = moves.get(projectId);
      if (current) return current;
      const state = new ProjectMoves();
      moves.set(projectId, state);
      return state;
    },
    signOut,
    signedIn
  });

  onMount(() => {
    void check();
    // A browser Back/Forward cache restore can outlive the authenticated cookie.
    function restore(event: PageTransitionEvent) {
      if (!event.persisted) return;
      clear();
      checking = true;
      void check();
    }
    window.addEventListener('pageshow', restore);
    return () => {
      window.removeEventListener('pageshow', restore);
      controller?.abort();
    };
  });

  $effect(() => {
    if (checking || error || signingOut) return;
    if (!me && !loginPage) {
      const next = returnPath(page.url.pathname + page.url.search);
      void goto('/login' + (next === '/' ? '' : '?next=' + encodeURIComponent(next)), {
        replaceState: true
      });
    } else if (me && loginPage) {
      void goto(returnPath(page.url.searchParams.get('next')), { replaceState: true });
    }
  });
</script>

<svelte:window
  onfocus={() => {
    if (me && !signingOut) void check();
  }}
/>
<svelte:head><title>Still</title></svelte:head>
{#if error}
  <Notice message={error} retry={check} />
{:else if me && client && !loginPage}
  {#key client}
    <QueryClientProvider {client}>
      {@render children()}
      {#if signOutError}<div
          role="alert"
          class="fixed bottom-3 left-3 z-[70] rounded-lg bg-card p-3 shadow-popup"
        >
          Sign out failed. {signOutError} <button class="underline" onclick={signOut}>Retry</button>
        </div>{/if}
    </QueryClientProvider>
  {/key}
{:else if loginPage && !checking && !me}
  {@render children()}
{:else}
  <Notice message="Opening Still…" />
{/if}
