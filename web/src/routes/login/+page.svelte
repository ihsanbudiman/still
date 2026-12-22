<script lang="ts">
  import { onDestroy } from 'svelte';
  import {
    ApiError,
    completeChallenge,
    login,
    type LoginChallenge,
    type Me
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { unauthorized } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import {
    clearSecrets,
    credentialFailure,
    privateForm,
    proofLifetime
  } from '$lib/features/account/credentials';
  import FactorField from '$lib/features/account/FactorField.svelte';
  import RecoveryCodes from '$lib/features/account/RecoveryCodes.svelte';

  const session = useSession();
  const controller = new AbortController();
  const { signal } = controller;
  let challenge = $state.raw<LoginChallenge>();
  let kit = $state.raw<{ me: Me; codes: string[] }>();
  let pending = $state(false);
  let error = $state('');
  let failures = 0;

  function restart(message = '') {
    challenge = undefined;
    kit = undefined;
    failures = 0;
    error = message;
  }

  function discard() {
    controller.abort();
    restart();
  }
  onDestroy(discard);

  $effect(() => {
    if (!challenge) return;
    const timer = setTimeout(
      () => restart('Verification expired. Sign in again.'),
      proofLifetime(challenge.expiresAt)
    );
    return () => clearTimeout(timer);
  });

  function saved() {
    if (!kit) return;
    const { me } = kit;
    kit = undefined;
    session.signedIn(me);
  }

  async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    if (pending || kit) return;
    const fields = new FormData(event.currentTarget);
    clearSecrets(event.currentTarget);
    pending = true;
    error = '';
    try {
      if (!challenge) {
        const result = await login(
          { email: String(fields.get('email')).trim(), password: String(fields.get('password')) },
          signal
        );
        if (signal.aborted) return;
        if ('challenge' in result) challenge = result;
        else session.signedIn(result);
      } else {
        const result = await completeChallenge(
          { challenge: challenge.challenge, code: String(fields.get('code')).trim() },
          signal
        );
        if (signal.aborted) return;
        challenge = undefined;
        if (result.recoveryCodes) kit = { me: result.me, codes: result.recoveryCodes };
        else session.signedIn(result.me);
      }
    } catch (err) {
      if (signal.aborted) return;
      if (challenge && err instanceof ApiError && err.body.code === 'invalid_proof') {
        if (++failures >= 5) restart('Too many incorrect codes. Sign in again.');
        else error = 'Use a fresh code. If verification expired, start over.';
      } else {
        error = unauthorized(err) ? 'Email or password is incorrect.' : credentialFailure(err);
      }
    } finally {
      pending = false;
    }
  }
</script>

<svelte:window onpagehide={discard} />
<svelte:head><title>Sign in · Still</title></svelte:head>
<main class="center-page">
  <div class="page-box">
    <span class="logo" aria-hidden="true"></span>
    {#if kit}
      <h1 class="text-xl font-semibold tracking-tight">Two-step sign-in enabled</h1>
      <RecoveryCodes codes={kit.codes} {saved} />
    {:else}
      <form class="grid gap-4" method="post" onsubmit={submit} {@attach privateForm}>
        {#if challenge}
          <h1
            class="text-xl font-semibold tracking-tight"
            tabindex="-1"
            {@attach (node) => node.focus()}
          >
            {challenge.enrollment ? 'Set up two-step sign-in' : 'Two-step sign-in'}
          </h1>
          {#if challenge.enrollment}
            <p class="text-secondary-foreground">
              Your workspace requires an authenticator app. Enabling it signs you out on other
              devices.
            </p>
          {:else}
            <p class="text-secondary-foreground">
              Verify within 5 minutes. If you lost your app and recovery codes, contact an
              administrator. Resetting your password won’t remove this step.
            </p>
          {/if}
          <fieldset disabled={pending} class="grid gap-4">
            <FactorField setup={challenge.enrollment} />
          </fieldset>
        {:else}
          <h1 class="text-xl font-semibold tracking-tight">Sign in to Still</h1>
          <label class="field">
            Email<input
              required
              type="text"
              inputmode="email"
              autocapitalize="none"
              spellcheck={false}
              name="email"
              autocomplete="username"
              disabled={pending}
            />
          </label>
          <label class="field">
            Password<input
              required
              type="password"
              name="password"
              autocomplete="current-password"
              disabled={pending}
            />
          </label>
        {/if}
        {#if error}<p role="alert" class="text-destructive">{error}</p>{/if}
        <Button class="h-9" type="submit" disabled={pending}>
          {#if challenge}
            {pending ? 'Verifying…' : 'Verify'}
          {:else}
            {pending ? 'Signing in…' : 'Sign in'}
          {/if}
        </Button>
      </form>
      {#if challenge}
        <Button variant="ghost" disabled={pending} onclick={() => restart()}>Start over</Button>
      {:else}
        <div class="flex flex-wrap justify-between gap-2 text-accent-foreground" inert={pending}>
          <a class="hover:underline" href="/reset">Forgot password?</a>
          <a class="hover:underline" href="/join">Join a workspace</a>
        </div>
      {/if}
    {/if}
  </div>
</main>
