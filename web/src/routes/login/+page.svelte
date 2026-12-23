<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
    ApiError,
    completeChallenge,
    getMe,
    login,
    type ChallengeResult,
    type LoginChallenge
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { unauthorized } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import {
    clearSecrets,
    credentialFailure,
    inForeground,
    privateForm,
    proofLifetime,
    sameSession,
    watchForeground
  } from '$lib/features/account/credentials';
  import FactorField from '$lib/features/account/FactorField.svelte';
  import RecoveryCodes from '$lib/features/account/RecoveryCodes.svelte';

  const session = useSession();
  const controller = new AbortController();
  const { signal } = controller;
  let challenge = $state.raw<LoginChallenge>();
  let result = $state.raw<ChallengeResult>();
  let verified = $state(false);
  let checkError = $state('');
  let active = $state(false);
  let verification = 0;
  let pending = $state(false);
  let error = $state('');
  let failures = 0;

  function restart(message = '') {
    challenge = undefined;
    verification++;
    result = undefined;
    verified = false;
    checkError = '';
    failures = 0;
    error = message;
  }

  onMount(() =>
    watchForeground((focused) => {
      active = focused;
      void verify();
    })
  );

  function discard() {
    controller.abort();
    restart();
  }
  onDestroy(discard);

  function expire() {
    restart('Verification expired. Sign in again.');
  }

  $effect(() => {
    if (!challenge) return;
    const timer = setTimeout(expire, proofLifetime(challenge.expiresAt));
    return () => clearTimeout(timer);
  });

  function completed(response: ChallengeResult) {
    challenge = undefined;
    result = response;
    void verify();
  }

  // The layout stays anonymous through setup and kit acknowledgement. Another
  // tab can change the cookie even before a challenge or login response arrives.
  async function verify(acknowledge = false) {
    if (acknowledge && !verified) return;
    const request = ++verification;
    verified = false;
    checkError = '';
    const setup = challenge?.enrollment;
    const privateView = !!(setup || result?.recoveryCodes);
    // Don't race a pending challenge completion's Set-Cookie response.
    if ((!result && !setup) || (setup && pending) || (privateView && !active) || signal.aborted)
      return;
    const stale = () =>
      signal.aborted || request !== verification || (privateView && !inForeground());
    try {
      const current = await getMe(signal);
      if (stale()) return;
      if (result && !sameSession(result.me, result.me.sessionTag, current)) {
        restart('Your session changed. Sign in again.');
        void session.refresh();
      } else if (!result?.recoveryCodes || acknowledge) {
        restart();
        session.signedIn(current);
      } else {
        verified = true;
      }
    } catch (err) {
      if (stale()) return;
      if (!unauthorized(err)) {
        checkError = 'Could not verify your session. Check your connection and try again.';
      } else if (!setup) {
        restart('Your session ended. Sign in again.');
      } else if (!proofLifetime(setup.expiresAt)) {
        expire();
      } else {
        // Only an anonymous browser may continue a pending enrollment.
        verified = true;
      }
    }
  }

  async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    const proof = challenge;
    if (pending || result || (proof?.enrollment && (!verified || !inForeground()))) return;
    if (proof && !proofLifetime(proof.expiresAt)) return expire();
    const fields = new FormData(event.currentTarget);
    clearSecrets(event.currentTarget);
    pending = true;
    error = '';
    try {
      if (!proof) {
        const result = await login(
          { email: String(fields.get('email')).trim(), password: String(fields.get('password')) },
          signal
        );
        if (signal.aborted) return;
        if ('challenge' in result) challenge = result;
        else completed({ me: result });
      } else {
        const result = await completeChallenge(
          { challenge: proof.challenge, code: String(fields.get('code')).trim() },
          signal
        );
        if (signal.aborted || challenge !== proof) return;
        completed(result);
      }
    } catch (err) {
      if (signal.aborted || challenge !== proof) return;
      if (proof && err instanceof ApiError && err.body.code === 'invalid_proof') {
        if (++failures >= 5) restart('Too many incorrect codes. Sign in again.');
        else error = 'Use a fresh code. If verification expired, start over.';
      } else {
        error = unauthorized(err) ? 'Email or password is incorrect.' : credentialFailure(err);
      }
    } finally {
      pending = false;
      if (challenge?.enrollment && !verified) void verify();
    }
  }
</script>

<svelte:window
  onpagehide={(event) => {
    if (!event.persisted) discard();
  }}
/>
<svelte:head><title>Sign in · Still</title></svelte:head>
<main class="center-page">
  <div class="page-box">
    <span class="logo" aria-hidden="true"></span>
    {#if result || (challenge?.enrollment && !verified)}
      {#if verified && result?.recoveryCodes}
        <h1 class="text-xl font-semibold tracking-tight">Two-step sign-in enabled</h1>
        <RecoveryCodes codes={result.recoveryCodes} saved={() => verify(true)} />
      {:else if !active}
        <p role="status">Return to this tab to continue.</p>
      {:else if checkError}
        <p role="alert" class="text-destructive">{checkError}</p>
        <Button onclick={() => verify()}>Retry</Button>
      {:else}
        <p role="status">Verifying your session…</p>
      {/if}
    {:else}
      <form class="grid gap-3.5" method="post" onsubmit={submit} {@attach privateForm}>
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
              Verify within 5 minutes. Lost your app and recovery codes? Contact an administrator.
              Resetting your password won’t remove this step.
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
        <Button class="h-[34px]" type="submit" disabled={pending}>
          {#if challenge}
            {pending ? 'Verifying…' : 'Verify'}
          {:else}
            {pending ? 'Signing in…' : 'Sign in'}
          {/if}
        </Button>
      </form>
      {#if !challenge}
        <div class="flex flex-wrap justify-between gap-2 text-secondary-foreground" inert={pending}>
          <a class="hover:underline" href="/reset">Forgot password?</a>
          <a class="hover:underline" href="/join">Join a workspace</a>
        </div>
      {/if}
    {/if}
    {#if challenge}
      <Button variant="ghost" disabled={pending} onclick={() => restart()}>Start over</Button>
    {/if}
  </div>
</main>
