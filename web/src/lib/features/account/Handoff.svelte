<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { ApiError, acceptInvitation, requestAccountAccess, resetPassword } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { takeHandoff } from '$lib/state/handoff';
  import { useSession } from '$lib/state/session';
  import {
    clearSecrets,
    credentialFailure,
    passwordProblem,
    privateForm,
    validHandoff
  } from './credentials';
  import NewPassword from './NewPassword.svelte';

  let { kind }: { kind: 'invite' | 'reset' | 'join' } = $props();
  const session = useSession();
  const controller = new AbortController();
  const { signal } = controller;
  // Only the boot script sees the fragment. Consume it once for this page.
  let token = untrack(() => takeHandoff(kind));
  const requestPage = untrack(() => kind === 'join' || (kind === 'reset' && token === undefined));
  const badLink = !requestPage && (!token || !validHandoff(token));
  if (badLink || requestPage) token = undefined;
  let requesting = $state(requestPage);
  let invalid = $state(badLink);
  let pending = $state(false);
  let done = $state(false);
  let error = $state('');

  const action = $derived(
    kind === 'invite'
      ? 'Accept invitation'
      : kind === 'join'
        ? 'Request to join'
        : requesting
          ? 'Request password reset'
          : 'Reset password'
  );

  function discard() {
    if (token) invalid = true;
    token = undefined;
  }

  function leave() {
    controller.abort();
    discard();
  }
  onDestroy(leave);

  async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    if (pending || invalid || done) return;
    const fields = new FormData(event.currentTarget);
    const name = String(fields.get('name') ?? '').trim();
    const password = String(fields.get('newPassword') ?? '');
    error = '';
    if (kind === 'invite' && (!name || Array.from(name).length > 100)) {
      error = 'Enter a name of 1–100 characters.';
      return;
    }
    if (!requesting) {
      error = passwordProblem(password, String(fields.get('confirmation')));
      if (error) return;
    }
    clearSecrets(event.currentTarget);
    pending = true;
    try {
      if (requesting) {
        await requestAccountAccess({ kind, email: String(fields.get('email')).trim() }, signal);
      } else if (token && kind === 'invite') {
        await acceptInvitation({ token, name, password }, signal);
      } else if (token && kind === 'reset') {
        await resetPassword({ token, password }, signal);
      } else {
        invalid = true;
        return;
      }
      if (signal.aborted) return;
      token = undefined;
      done = true;
    } catch (err) {
      if (signal.aborted) return;
      if (err instanceof ApiError && err.body.code === 'invalid_link') discard();
      else error = credentialFailure(err);
    } finally {
      pending = false;
    }
  }
</script>

<svelte:window onpagehide={leave} />
<svelte:head><title>{action} · Still</title></svelte:head>
<main class="center-page">
  <div class="page-box">
    <span class="logo" aria-hidden="true"></span>
    {#if done}
      <h1
        class="text-xl font-semibold tracking-tight"
        tabindex="-1"
        {@attach (node) => node.focus()}
      >
        {requesting
          ? 'Request received'
          : kind === 'invite'
            ? 'Invitation accepted'
            : 'Password reset'}
      </h1>
      {#if requesting}
        <p role="status">
          Contact your workspace administrator to verify your identity. If eligible, you’ll get a
          private {kind === 'join' ? 'invitation' : 'reset link'} directly from them. Still doesn’t send
          email.
        </p>
      {:else if kind === 'invite'}
        <p role="status">Sign in with your invited email address and new password.</p>
        {#if session.verificationFailed}
          <p role="alert">Could not verify the current account. Check your connection and retry.</p>
          <Button variant="outline" onclick={session.refresh}>Retry</Button>
        {:else if session.verified && session.me?.user}
          <p>You’re currently signed in as {session.me.user.name}. Sign out to switch accounts.</p>
          <Button variant="outline" onclick={session.signOut} disabled={session.signingOut}>
            {session.signingOut ? 'Signing out…' : 'Sign out'}
          </Button>
        {/if}
      {:else}
        <p role="status">
          All sessions for this account have ended. Sign in with your new password. Two-step sign-in
          stays on if enabled.
        </p>
      {/if}
    {:else if invalid}
      <h1 class="text-xl font-semibold tracking-tight">Link unavailable</h1>
      <p role="alert">
        This link is missing, invalid or expired. Ask an administrator for a new one.
      </p>
      {#if kind === 'reset'}
        <Button
          onclick={() => {
            invalid = false;
            requesting = true;
            error = '';
          }}
        >
          Request password reset
        </Button>
      {/if}
    {:else}
      <h1 class="text-xl font-semibold tracking-tight">
        {kind === 'join' ? 'Join a workspace' : action}
      </h1>
      <form method="post" class="grid gap-3.5" onsubmit={submit} {@attach privateForm}>
        <fieldset class="grid gap-3.5" disabled={pending}>
          {#if requesting}
            <p class="text-secondary-foreground">
              {#if kind === 'join'}
                Use your company email address. An administrator must verify your identity and
                approve an invitation before you can join.
              {:else}
                Enter your account email. An administrator must verify your identity before sharing
                a private reset link. This won’t remove two-step sign-in.
              {/if}
              Still doesn’t send email.
            </p>
            <label class="field">
              Email<input
                required
                type="text"
                inputmode="email"
                name="email"
                autocomplete="email"
                autocapitalize="none"
                spellcheck={false}
              />
            </label>
          {:else}
            {#if kind === 'invite'}
              <p class="text-secondary-foreground">
                Choose a display name and password for your invited email address. This invitation
                can only be used once.
              </p>
              <label class="field">Name<input required name="name" autocomplete="name" /></label>
            {:else}
              <p class="text-secondary-foreground">
                This one-time link changes your password and signs you out everywhere. Two-step
                sign-in stays on if enabled.
              </p>
            {/if}
            <NewPassword />
          {/if}
        </fieldset>
        {#if error}<p role="alert" class="text-destructive">{error}</p>{/if}
        <Button type="submit" disabled={pending} class="h-[34px]">
          {pending ? 'Submitting…' : action}
        </Button>
      </form>
    {/if}
    <Button
      href="/login"
      data-sveltekit-reload
      variant={done ? 'default' : 'ghost'}
      disabled={pending || session.signingOut}
      class="h-[34px]"
    >
      {done ? 'Sign in' : 'Back to sign in'}
    </Button>
  </div>
</main>
