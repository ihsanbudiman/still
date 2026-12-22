<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
    ApiError,
    beginTotpSetup,
    changePassword,
    confirmTotp,
    disableTotp,
    getAccountSecurity,
    refreshRecoveryCodes,
    type AccountSecurity,
    type TotpSetup
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { unauthorized } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import {
    clearSecrets,
    credentialFailure,
    passwordProblem,
    privateForm,
    proofLifetime
  } from './credentials';
  import FactorField from './FactorField.svelte';
  import NewPassword from './NewPassword.svelte';
  import RecoveryCodes from './RecoveryCodes.svelte';

  const titles = {
    password: 'Change password',
    setup: 'Set up two-step sign-in',
    confirm: 'Enable two-step sign-in',
    rotate: 'Replace recovery codes',
    disable: 'Disable two-step sign-in'
  };
  type Action = Exclude<keyof typeof titles, 'confirm'>;
  const session = useSession();
  const controller = new AbortController();
  const { signal } = controller;
  let security = $state.raw<AccountSecurity>();
  let action = $state.raw<Action | TotpSetup>();
  const setup = $derived(typeof action === 'object' ? action : undefined);
  const step = $derived(typeof action === 'object' ? 'confirm' : action);
  let codes = $state.raw<string[]>();
  let loading = $state(true);
  let pending = $state(false);
  let error = $state('');
  let notice = $state('');
  let failures = 0;

  async function load() {
    loading = true;
    security = undefined;
    try {
      const result = await getAccountSecurity(signal);
      if (!signal.aborted) security = result;
    } catch (err) {
      if (signal.aborted) return;
      error = credentialFailure(err);
      if (unauthorized(err)) void session.refresh();
    } finally {
      loading = false;
    }
  }

  function select(next?: Action) {
    action = next;
    codes = undefined;
    failures = 0;
    error = '';
    notice = '';
  }

  onMount(() => {
    void load();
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

  function saved() {
    codes = undefined;
    void session.refresh();
    void load();
  }

  function changed(message: string, recoveryCodes?: string[]) {
    select();
    notice = message + ' All other sessions have ended.';
    // Don’t let session revalidation unmount the only copy of the new kit.
    if (recoveryCodes) codes = recoveryCodes;
    else saved();
  }

  async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    if (pending || !security || !step || session.signingOut) return;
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
    try {
      switch (step) {
        case 'setup': {
          const result = await beginTotpSetup({ password }, signal);
          if (!signal.aborted) action = result;
          break;
        }
        case 'confirm': {
          const result = await confirmTotp({ password, code }, signal);
          if (!signal.aborted) changed('Two-step sign-in enabled.', result.recoveryCodes);
          break;
        }
        case 'rotate': {
          const result = await refreshRecoveryCodes({ password, code }, signal);
          if (!signal.aborted) changed('Recovery codes replaced.', result.recoveryCodes);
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
      if (signal.aborted) return;
      if (unauthorized(err) || (err instanceof ApiError && err.status === 409)) {
        select();
        error = credentialFailure(err);
        void session.refresh();
        void load();
      } else if (err instanceof ApiError && err.body.code === 'invalid_proof') {
        if (step === 'confirm' && ++failures >= 5) {
          select();
          error = 'Too many attempts. Start again to get a new setup key.';
        } else {
          error =
            setup || security.enabled
              ? 'Check your current password and use a fresh code.'
              : 'Check your current password and try again.';
        }
      } else {
        error = credentialFailure(err);
      }
    } finally {
      pending = false;
    }
  }
</script>

<svelte:window onpagehide={discard} />
<svelte:head><title>Account security · Still</title></svelte:head>
<div class="grid max-w-2xl gap-5 wrap-anywhere">
  <div class="grid gap-1">
    <h1 class="text-xl font-semibold tracking-tight">Account security</h1>
    {#if security}<p class="text-muted-foreground">{security.email}</p>{/if}
  </div>
  {#if notice}<p role="status" class="rounded-lg bg-accent p-3">{notice}</p>{/if}
  {#if !step && error}<p role="alert" class="text-destructive">{error}</p>{/if}
  {#if codes}
    <div class="grid gap-4 rounded-xl bg-card p-4 shadow-raised">
      <RecoveryCodes {codes} {saved} />
    </div>
  {:else if loading}
    <p role="status">Loading security settings…</p>
  {:else if !security}
    <Button
      class="justify-self-start"
      variant="outline"
      onclick={() => {
        error = '';
        void load();
      }}
    >
      Retry
    </Button>
  {:else if step}
    {#key step}
      <form
        class="grid max-w-md gap-4 rounded-xl bg-card p-4 shadow-raised"
        method="post"
        onsubmit={submit}
        {@attach privateForm}
      >
        <h2 class="text-base font-semibold" tabindex="-1" {@attach (node) => node.focus()}>
          {titles[step]}
        </h2>
        <div class="grid gap-2 text-secondary-foreground">
          {#if step === 'setup'}
            <p>
              Have an authenticator app ready. Enter your password now and again after adding Still
              to the app.
            </p>
          {:else if step === 'rotate'}
            <p>
              All old recovery codes will stop working immediately. Save the new codes before
              leaving this page.
            </p>
          {:else if step === 'disable'}
            <p class="text-destructive">
              This removes your authenticator and all recovery codes. Anyone with your password will
              be able to sign in.
            </p>
          {:else if step === 'confirm'}
            <p>Enter a code from the app and repeat your password to finish setup.</p>
          {/if}
          <p>
            {step === 'setup' ? 'Enabling two-step sign-in' : 'Saving this change'} signs you out of all
            other sessions.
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
          {#if security.enabled}<FactorField />{/if}
        </fieldset>
        {#if error}<p role="alert" class="text-destructive">{error}</p>{/if}
        <div class="flex flex-wrap gap-2">
          <Button
            type="submit"
            disabled={pending || session.signingOut}
            class="h-auto min-h-9 whitespace-normal"
          >
            {pending ? 'Saving…' : step === 'setup' ? 'Continue' : titles[step]}
          </Button>
          <Button variant="ghost" class="h-9" disabled={pending} onclick={() => select()}>
            Cancel
          </Button>
        </div>
      </form>
    {/key}
  {:else}
    <section class="grid gap-3 border-t pt-5">
      <h2 class="text-base font-semibold">Password</h2>
      <Button
        variant="outline"
        class="h-auto min-h-9 justify-self-start whitespace-normal"
        disabled={pending || (security.enabled && !security.available)}
        onclick={() => select('password')}
      >
        {titles.password}
      </Button>
    </section>
    <section class="grid gap-3 border-t pt-5">
      <div class="grid gap-1">
        <h2 class="text-base font-semibold">Two-step sign-in</h2>
        <p class="text-secondary-foreground">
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
      {:else if !security.required}
        <Button
          variant="outline"
          class="h-auto min-h-9 justify-self-start whitespace-normal text-destructive"
          disabled={pending}
          onclick={() => select('disable')}
        >
          {titles.disable}
        </Button>
      {/if}
    </section>
    {#if security.enabled}
      <section class="grid gap-3 border-t pt-5">
        <div class="grid gap-1">
          <h2 class="text-base font-semibold">Recovery codes</h2>
          <p class="text-secondary-foreground">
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
  {/if}
</div>
