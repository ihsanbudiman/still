<script lang="ts">
  import '@fontsource-variable/geist';
  import '@fontsource-variable/geist-mono';
  import '../app.css';
  import { onMount, tick } from 'svelte';
  import { BitsConfig } from 'bits-ui';
  import { Button } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import { QueryClient, QueryClientProvider, MutationCache } from '@tanstack/svelte-query';
  import {
    logout,
    onSessionDenied,
    retirePendingSession,
    verifySession,
    type Me
  } from '$lib/api/client';
  import { PendingAccountChange } from '$lib/api/session-changes';
  import { sessionCache } from '$lib/state/session-cache';
  import { failure, unauthorized } from '$lib/state/requests';
  import { provideSession, sameAuthority, scopeFor } from '$lib/state/session';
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
  let verification = $state<'verified' | 'checking' | 'offline' | 'pending-change'>('verified');
  let error = $state('');
  let signOutError = $state('');
  let signingOut = $state(false);
  let controller: AbortController | undefined;
  let returnFocus: HTMLElement | undefined;
  const loginPage = $derived(page.route.id === '/login');
  const handoffPage = $derived(
    page.route.id === '/invite' || page.route.id === '/reset' || page.route.id === '/join'
  );

  function clear() {
    retirePendingSession();
    controller?.abort();
    client?.clear();
    moves.clear();
    deletions.clear();
    clearIssueDrafts();
    client = undefined;
    me = undefined;
    verification = 'verified';
    returnFocus = undefined;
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
      queryCache: sessionCache(scopeFor(identity), onError, () => page.route.id === '/inbox'),
      mutationCache: new MutationCache({ onError }),
      defaultOptions: {
        queries: { retry: false, refetchOnWindowFocus: false, networkMode: 'always' },
        mutations: { retry: false, networkMode: 'always' }
      }
    });
    client = sessionClient;
  }

  function check() {
    return verify(false);
  }

  async function verify(denied: boolean) {
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    if (me) {
      const active = document.activeElement;
      if (
        verification === 'verified' &&
        active instanceof HTMLElement &&
        active.closest('#still-session')
      )
        returnFocus = active;
      verification = 'checking';
    }
    error = '';
    try {
      const identity = await verifySession(
        me?.sessionTag,
        AbortSignal.any([signal, AbortSignal.timeout(15_000)]),
        denied
      );
      if (signal.aborted) return;
      // A denial from this very session remains authoritative. Only a
      // different verified session can resume the pending work.
      if (denied && identity.sessionTag === me?.sessionTag) clear();
      else if (!me || !sameAuthority(identity, me)) signedIn(identity);
      else {
        if (JSON.stringify(identity) !== JSON.stringify(me)) me = identity;
        verification = 'verified';
        await tick();
        if (signal.aborted) return;
        // A private preview may remove its fields during verification.
        // Form-scoped IDs let the same screen restore a rebuilt control.
        const previous = returnFocus;
        returnFocus = undefined;
        const target = previous?.isConnected
          ? previous
          : previous?.id
            ? document.getElementById(previous.id)
            : null;
        if (target?.closest('#still-session') && document.activeElement === document.body)
          target.focus({ preventScroll: true });
        await client?.invalidateQueries();
      }
    } catch (err) {
      if (signal.aborted) return;
      if (me && err instanceof PendingAccountChange) verification = 'pending-change';
      else if (denied || unauthorized(err)) clear();
      else if (!me) error = failure(err);
      else verification = 'offline';
    } finally {
      if (!signal.aborted) checking = false;
    }
  }

  async function signOut() {
    if (signingOut || verification !== 'verified') return;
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
    get verificationFailed() {
      return verification === 'offline' || verification === 'pending-change';
    },
    get verified() {
      return !!me && verification === 'verified' && !signingOut;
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
    refresh: check,
    expire(tag) {
      // A pending form can outlive navigation or a complete account change.
      if (me && me.sessionTag === tag) clear();
    },
    signedIn
  });

  onMount(() => {
    // Native pickers can keep :focus-visible after a mouse selection. Capture
    // the input method before a dialog or menu moves focus, including portals.
    const root = document.documentElement;
    function keyboard(event: KeyboardEvent) {
      if (event.isComposing || ['Control', 'Alt', 'Meta', 'Shift'].includes(event.key)) return;
      const target = event.target;
      if (
        target instanceof HTMLElement &&
        (target.isContentEditable ||
          target.matches('textarea, input:not([type=checkbox], [type=radio], [type=file])')) &&
        !event.ctrlKey &&
        !event.metaKey &&
        !event.altKey &&
        (event.key.length === 1 || ['Backspace', 'Delete'].includes(event.key))
      )
        return;
      root.toggleAttribute('data-keyboard', true);
    }
    function pointer() {
      root.removeAttribute('data-keyboard');
    }
    root.toggleAttribute('data-keyboard', true);
    window.addEventListener('keydown', keyboard, true);
    window.addEventListener('pointerdown', pointer, true);
    const stop = onSessionDenied(() => {
      if (me && !signingOut) void verify(true);
    });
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
      stop();
      window.removeEventListener('keydown', keyboard, true);
      window.removeEventListener('pointerdown', pointer, true);
      root.removeAttribute('data-keyboard');
      window.removeEventListener('pageshow', restore);
      controller?.abort();
    };
  });

  $effect(() => {
    if (checking || error || signingOut || handoffPage) return;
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
<svelte:document
  onvisibilitychange={() => {
    if (!document.hidden && me && !signingOut) void check();
  }}
/>
<svelte:head><title>Still</title></svelte:head>
{#if error}
  <Notice message={error} retry={check} />
{:else if handoffPage && !checking}
  {@render children()}
{:else if me && client && !loginPage}
  <!-- Keep unsaved work mounted while checking the shared browser cookie.
       Menus and dialogs must disappear along with the page they belong to. -->
  <div
    id="still-session"
    style:display={verification === 'verified' ? 'contents' : 'none'}
    inert={verification !== 'verified'}
  >
    {#key client}
      <BitsConfig defaultPortalTo="#still-session">
        <QueryClientProvider {client}>
          {@render children()}
        </QueryClientProvider>
      </BitsConfig>
    {/key}
  </div>
  {#if verification === 'offline' || verification === 'pending-change'}
    <Dialog.Root open>
      <Dialog.Content
        class="gap-4 p-5"
        showCloseButton={false}
        escapeKeydownBehavior="ignore"
        interactOutsideBehavior="ignore"
      >
        <Dialog.Title>Check your session</Dialog.Title>
        <Dialog.Description role="alert">
          {#if verification === 'pending-change'}
            An account change is still pending. Wait for it to finish, then retry.
          {:else}
            Could not verify your session. Check your connection and try again.
          {/if}
        </Dialog.Description>
        <Button class="self-start" onclick={check}>Retry</Button>
      </Dialog.Content>
    </Dialog.Root>
  {:else if verification === 'checking'}
    <Notice message="Checking your session…" />
  {/if}
{:else if loginPage && !checking && !me}
  {@render children()}
{:else}
  <Notice message="Opening Still…" />
{/if}
{#if signOutError}<div
    role="alert"
    class="fixed bottom-3 left-3 max-w-[calc(100vw_-_24px)] z-[70] rounded-lg bg-card p-3 shadow-popup"
  >
    Sign out failed. {signOutError} <button class="underline" onclick={signOut}>Retry</button>
  </div>{/if}
