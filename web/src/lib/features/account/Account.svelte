<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import {
    ApiError,
    PreviousSessionError,
    beginTotpSetup,
    changePassword,
    confirmTotp,
    disableTotp,
    getAccountSecurity,
    getMe,
    refreshRecoveryCodes,
    type AccountSecurity,
    type RecoveryKit,
    type TotpSetup
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { unauthorized } from '$lib/state/requests';
  import { sameAuthority, useSession } from '$lib/state/session';
  import {
    clearSecrets,
    credentialFailure,
    inForeground,
    passwordProblem,
    privateForm,
    proofLifetime,
    sameSession,
    watchForeground
  } from './credentials';
  import FactorField from './FactorField.svelte';
  import NewPassword from './NewPassword.svelte';
  import RecoveryCodes from './RecoveryCodes.svelte';
  import AccessTokens from './AccessTokens.svelte';

  const titles = {
    password: 'Change password',
    setup: 'Set up two-step sign-in',
    replace: 'Replace authenticator',
    confirm: 'Enable two-step sign-in',
    rotate: 'Replace recovery codes',
    disable: 'Disable two-step sign-in'
  };
  type Action = Exclude<keyof typeof titles, 'confirm'>;
  const session = useSession();
  const owner = session.me;
  let layoutTag = owner.sessionTag;
  const controller = new AbortController();
  const { signal } = controller;
  let security = $state.raw<AccountSecurity>();
  let action = $state.raw<Action | TotpSetup>();
  const setup = $derived(typeof action === 'object' ? action : undefined);
  const step = $derived(typeof action === 'object' ? 'confirm' : action);
  let kit = $state.raw<RecoveryKit>();
  let active = $state(false);
  let checkError = $state('');
  let verification = 0;
  let recentRecovery = $state(false);
  let loading = $state(true);
  let pending = $state(false);
  let error = $state('');
  let notice = $state('');
  let failures = 0;

  // A session rotation need not remount this page. Invalidate previous reads
  // synchronously on blur, and don't race a mutation's Set-Cookie response.
  async function load(acknowledge = false) {
    if (acknowledge && (loading || !kit)) return;
    const request = ++verification;
    loading = true;
    // A newly opened background tab can load the settings overview, never a
    // form, setup key or kit. A foreground event always starts a fresh read.
    const privateView = !!(step || kit);
    if ((!active && privateView) || pending || signal.aborted || !session.me) return;
    const tag = session.me.sessionTag;
    checkError = '';
    const stale = () =>
      signal.aborted || request !== verification || (privateView && !inForeground());
    try {
      const next = await getAccountSecurity(signal);
      if (stale()) return;
      if (!next.sessionTag) throw new Error('Missing session marker');

      if (kit && (!next.enabled || kit.sessionTag !== next.sessionTag)) {
        select();
        error = 'Your session changed. These recovery codes are no longer available.';
      } else if (setup && setup.sessionTag !== next.sessionTag) {
        select();
        error = 'Your session changed. Start setup again.';
      }

      if (kit || setup || next.sessionTag !== session.me?.sessionTag) {
        const current = await getMe(signal);
        if (stale()) return;
        if (!sameSession(owner, next.sessionTag, current) || !sameAuthority(owner, current)) {
          select();
          security = undefined;
          checkError = 'Your session changed. Check your session again.';
          void session.refresh();
          return;
        }
      }

      if (kit && acknowledge) {
        kit = undefined;
      } else if (
        step &&
        security &&
        (security.sessionTag !== next.sessionTag ||
          security.enabled !== next.enabled ||
          security.required !== next.required ||
          security.available !== next.available)
      ) {
        select(step === 'password' && (!next.enabled || next.available) ? 'password' : undefined);
      }
      security = next;
      recentRecovery = !!next.replacementUntil && proofLifetime(next.replacementUntil) > 0;
    } catch (err) {
      if (unauthorized(err)) session.expire(tag);
      if (stale()) return;
      checkError = credentialFailure(err);
      if (unauthorized(err)) {
        select();
        security = undefined;
      }
    } finally {
      if (!stale()) loading = false;
    }
  }

  function select(next?: Action) {
    action = next;
    kit = undefined;
    failures = 0;
    error = '';
    notice = '';
  }

  onMount(() =>
    watchForeground((focused) => {
      active = focused;
      void load();
    })
  );

  $effect(() => {
    const tag = session.me?.sessionTag;
    if (tag !== layoutTag) {
      layoutTag = tag;
      untrack(() => {
        if (tag !== security?.sessionTag) void load();
      });
    }
  });

  $effect(() => {
    if (!recentRecovery || !security?.replacementUntil) return;
    const timer = setTimeout(() => {
      recentRecovery = false;
    }, proofLifetime(security.replacementUntil));
    return () => clearTimeout(timer);
  });

  function discard() {
    controller.abort();
    select();
  }
  onDestroy(discard);

  $effect(() => {
    if (!setup) return;
    const timer = setTimeout(() => {
      select();
      error = 'Setup expired. Start again to get a new setup key.';
    }, proofLifetime(setup.expiresAt));
    return () => clearTimeout(timer);
  });

  function changed(message: string, replacement?: RecoveryKit) {
    select();
    security = undefined;
    notice = message + ' All other sessions have ended.';
    kit = replacement;
    // All four account changes rotate the cookie. Verify it before showing
    // the kit or allowing navigation, even if the user never acknowledges it.
    void session.refresh();
  }

  async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    if (pending || loading || !active || !security || !step || session.signingOut) return;
    const fields = new FormData(event.currentTarget);
    const password = String(fields.get('password'));
    const code = String(fields.get('code') ?? '').trim();
    const newPassword = String(fields.get('newPassword') ?? '');
    error = '';
    if (step === 'password') {
      error = passwordProblem(newPassword, String(fields.get('confirmation')));
      if (error) return;
    }
    clearSecrets(event.currentTarget);
    pending = true;
    const tag = session.me.sessionTag;
    try {
      const request = verification;
      const current = await getMe(signal);
      if (signal.aborted || request !== verification || !inForeground() || session.signingOut)
        return;
      if (!sameSession(owner, security.sessionTag, current) || !sameAuthority(owner, current)) {
        select();
        error = 'Your session changed. Review your settings before trying again.';
        void session.refresh();
        return;
      }
      switch (step) {
        case 'setup':
        case 'replace': {
          const result = await beginTotpSetup({ password, code: code || undefined }, signal);
          if (!signal.aborted && result.sessionTag === security.sessionTag) action = result;
          else if (!signal.aborted) {
            select();
            error = 'Your session changed. Start setup again.';
          }
          break;
        }
        case 'confirm': {
          const result = await confirmTotp({ password, code }, signal);
          if (!signal.aborted)
            changed(
              security.enabled ? 'Authenticator replaced.' : 'Two-step sign-in enabled.',
              result
            );
          break;
        }
        case 'rotate': {
          const result = await refreshRecoveryCodes({ password, code }, signal);
          if (!signal.aborted) changed('Recovery codes replaced.', result);
          break;
        }
        case 'disable':
          await disableTotp({ password, code }, signal);
          if (!signal.aborted) changed('Two-step sign-in disabled.');
          break;
        case 'password':
          await changePassword(
            {
              currentPassword: password,
              password: newPassword,
              code: security.enabled ? code : undefined
            },
            signal
          );
          if (!signal.aborted) changed('Password changed.');
          break;
      }
    } catch (err) {
      if (unauthorized(err)) {
        session.expire(tag);
        return;
      }
      if (signal.aborted) return;
      if (err instanceof PreviousSessionError) {
        select();
        error = 'Your session changed. Review your settings before trying again.';
      } else if (err instanceof ApiError && err.status === 409) {
        select();
        error = credentialFailure(err);
        void session.refresh();
      } else if (err instanceof ApiError && err.body.code === 'invalid_proof') {
        if (step === 'confirm' && ++failures >= 5) {
          select();
          error = 'Too many attempts. Start again to get a new setup key.';
        } else {
          error =
            step === 'replace' && !code
              ? 'Check your current password. If the recovery window has expired, enter a fresh code too.'
              : setup || security.enabled
                ? 'Check your current password and use a fresh code.'
                : 'Check your current password and try again.';
        }
      } else {
        error = credentialFailure(err);
      }
    } finally {
      pending = false;
      if (!signal.aborted) void load();
    }
  }
</script>

<svelte:window
  onpagehide={(event) => {
    if (!event.persisted) discard();
  }}
/>
<svelte:head><title>Account security · Still</title></svelte:head>
<div class="grid gap-5 wrap-anywhere">
  <div class="grid gap-[3px]">
    <h1 class="text-xl leading-[1.45] font-semibold tracking-[-0.02em]">Account security</h1>
    {#if active && security && !loading && !checkError}<p class="text-muted-foreground">
        {security.email}
      </p>{/if}
  </div>
  {#if (!active && (step || kit)) || session.signingOut}
    <p role="status">Return to this tab to continue.</p>
  {:else if loading}
    <p role="status">Loading security settings…</p>
  {:else if checkError || !security}
    <p role="alert" class="text-destructive">{checkError}</p>
    <Button class="justify-self-start" variant="outline" onclick={() => load()}>Retry</Button>
  {:else}
    {#if notice}<p role="status" class="rounded-lg bg-accent p-3">{notice}</p>{/if}
    {#if !step && error}<p role="alert" class="text-destructive">{error}</p>{/if}
    {#if kit && session.verified}
      <div class="grid gap-4 rounded-xl bg-card p-4 shadow-raised">
        <RecoveryCodes codes={kit.recoveryCodes} saved={() => load(true)} />
      </div>
    {:else if kit}
      <p role="status">Checking your session…</p>
    {:else if step}
      {const title = $derived(
        step === 'confirm' && security.enabled ? titles.replace : titles[step]
      )}
      {#key step}
        <form
          class="grid max-w-md gap-3.5 rounded-xl bg-card p-[18px] shadow-raised"
          method="post"
          onsubmit={submit}
          {@attach privateForm}
        >
          <h2 class="text-base font-semibold" tabindex="-1" {@attach (node) => node.focus()}>
            {title}
          </h2>
          <div class="grid gap-2 text-secondary-foreground">
            {#if step === 'setup'}
              <p>
                Have an authenticator app ready. Enter your password now and again after adding
                Still to the app.
              </p>
            {:else if step === 'replace'}
              <p>
                Your current authenticator keeps working until you confirm the new one. Confirmation
                invalidates your old recovery codes.
              </p>
              {#if recentRecovery}
                <p>
                  You recently used a recovery code. For 5 minutes after that check, you only need
                  your current password to start replacement.
                </p>
              {:else}
                <p>
                  Enter your current password and a code from your existing app or an unused
                  recovery code.
                </p>
              {/if}
            {:else if step === 'rotate'}
              <p>
                All old recovery codes will stop working immediately. Save the new codes before
                leaving this page.
              </p>
            {:else if step === 'disable'}
              <p class="text-destructive">
                This removes your authenticator and all recovery codes. Anyone with your password
                will be able to sign in.
              </p>
            {:else if step === 'confirm'}
              <p>Enter a code from the new app entry and repeat your password to finish setup.</p>
              {#if security.enabled}
                <p>Confirming replaces your current authenticator and all old recovery codes.</p>
              {/if}
            {/if}
            <p>
              {step === 'setup' || step === 'replace' ? 'Confirming setup' : 'Saving this change'} signs
              you out of all other sessions.
            </p>
          </div>
          <fieldset class="grid gap-4" disabled={pending || session.signingOut}>
            {#if setup}<FactorField {setup} />{/if}
            <label class="field">
              Current password<input
                required
                type="password"
                name="password"
                autocomplete="current-password"
              />
            </label>
            {#if step === 'password'}<NewPassword />{/if}
            {#if security.enabled && !setup && !(step === 'replace' && recentRecovery)}<FactorField
              />{/if}
          </fieldset>
          {#if error}<p role="alert" class="text-destructive">{error}</p>{/if}
          <div class="flex flex-wrap gap-2">
            <Button
              type="submit"
              disabled={pending || session.signingOut}
              class="h-auto min-h-9 whitespace-normal"
            >
              {pending ? 'Saving…' : step === 'setup' || step === 'replace' ? 'Continue' : title}
            </Button>
            <Button variant="ghost" class="h-9" disabled={pending} onclick={() => select()}>
              Cancel
            </Button>
          </div>
        </form>
      {/key}
    {:else}
      <div class="rounded-xl bg-card shadow-raised">
        <section>
          <div>
            <h2>Password</h2>
            <p>Sign in with your email and password.</p>
          </div>
          <Button
            variant="outline"
            class="h-auto min-h-9 justify-self-start whitespace-normal"
            disabled={pending || (security.enabled && !security.available)}
            onclick={() => select('password')}
          >
            {titles.password}
          </Button>
        </section>
        <section>
          <div>
            <h2>Two-step sign-in</h2>
            <p>
              {security.enabled
                ? 'Enabled. Sign in with a password and a code.'
                : 'Not enabled. Protect your account with an authenticator app.'}
              {#if security.required}Your workspace requires two-step sign-in.{/if}
            </p>
          </div>
          {#if !security.available}
            <p role="alert" class="text-destructive">
              Two-step sign-in is unavailable. Contact your administrator.
            </p>
          {:else if !security.enabled}
            <Button
              class="h-auto min-h-9 justify-self-start whitespace-normal"
              disabled={pending}
              onclick={() => select('setup')}
            >
              {titles.setup}
            </Button>
          {:else}
            <Button
              variant="outline"
              class="h-auto min-h-9 justify-self-start whitespace-normal"
              disabled={pending}
              onclick={() => select('replace')}
            >
              {titles.replace}
            </Button>
            {#if !security.required}
              <Button
                variant="destructive"
                class="h-auto min-h-9 justify-self-start whitespace-normal"
                disabled={pending}
                onclick={() => select('disable')}
              >
                {titles.disable}
              </Button>
            {/if}
          {/if}
        </section>
        {#if security.enabled}
          <section>
            <div>
              <h2>Recovery codes</h2>
              <p>
                {security.recoveryCount} unused {security.recoveryCount === 1 ? 'code' : 'codes'} remaining.
                You can use each one instead of an app code once.
              </p>
              {#if !security.recoveryCount}<p class="text-destructive">
                  Replace your codes now so you can still sign in if you lose your app.
                </p>{/if}
            </div>
            <Button
              variant="outline"
              class="h-auto min-h-9 justify-self-start whitespace-normal"
              disabled={pending || !security.available}
              onclick={() => select('rotate')}
            >
              {titles.rotate}
            </Button>
          </section>
        {/if}
      </div>
    {/if}
  {/if}
  {#if !session.signingOut}
    <AccessTokens />
  {/if}
</div>

<style>
  section {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
    padding: 13px 18px;
  }
  section + section {
    border-top: 1px solid var(--border-subtle);
  }
  section > div {
    flex: 1 1 210px;
  }
  section h2 {
    font-weight: 500;
  }
  section p:not(.text-destructive) {
    color: var(--muted-foreground);
  }
  section :global(button) {
    min-height: 30px;
    padding-block: 5px;
    max-width: 100%;
  }
</style>
