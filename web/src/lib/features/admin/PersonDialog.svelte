<script module lang="ts">
  import type { DirectoryEntry } from '$lib/api/client';
  export type Selection =
    | { action: 'invite'; entry?: undefined }
    | { action: 'manage'; entry: DirectoryEntry; proposedRole?: string }
    | { action: 'issue' | 'dismiss' | 'revoke'; entry: DirectoryEntry };
</script>

<script lang="ts">
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import { Copy } from '@lucide/svelte';
  import {
    dismissAccessRequest,
    getMe,
    issueHandoff,
    revokeHandoff,
    updateMember
  } from '$lib/api/client';
  import { inForeground, sameSession, watchForeground } from '../account/credentials';
  import { unauthorized } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button } from '$lib/components/ui/button';
  import { prepareHandoff, recipient } from './handoff';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';

  let { selection, changes, close }: { selection: Selection; changes: Changes; close: () => void } =
    $props();
  const session = useSession();
  let owner = session.me;
  const { entry, action } = untrack(() => selection);
  const reset =
    entry?.kind === 'reset' || entry?.kind === 'resetRequest' || entry?.kind === 'member';
  const self = entry?.id === session.me.user.id;
  let managing = $state(action === 'manage');
  let email = $state(entry?.email ?? '');
  let active = $state(entry?.active ?? true);
  const proposedRole = untrack(() =>
    selection.action === 'manage' ? selection.proposedRole : undefined
  );
  let role = $state(proposedRole || entry?.role || 'viewer');
  let preparing = $state(false);
  let privateLink = $state('');
  let copyMessage = $state('');
  let linkField = $state<HTMLInputElement>();
  let pendingLink = '';
  let foreground = $state(false);
  let linkVerified = $state(false);
  let checkFailed = $state(false);
  let verification: AbortController | undefined;
  let disposed = false;

  const changed = $derived(active !== entry?.active || role !== entry?.role);
  const locked = $derived(preparing || changes.locked);
  const busy = $derived((preparing || changes.pending) && !privateLink);
  const title = $derived(
    privateLink
      ? reset
        ? 'Password reset link'
        : 'Invitation link'
      : managing
        ? 'Manage account'
        : action === 'dismiss'
          ? 'Dismiss request?'
          : action === 'revoke'
            ? 'Revoke link?'
            : reset
              ? 'Reset password'
              : action === 'invite'
                ? 'Invite a person'
                : entry?.kind === 'invite'
                  ? 'Resend invitation'
                  : 'Approve join request'
  );

  function clearDialog() {
    if (disposed) return;
    disposed = true;
    verification?.abort();
    pendingLink = '';
    privateLink = '';
    changes.retry = undefined;
    changes.error = '';
    close();
  }
  function dismiss() {
    if (changes.retry) void changes.refresh();
    clearDialog();
  }
  onDestroy(clearDialog);

  // A link can reset an account. Hide it before rechecking the shared
  // cookie, including when a response arrives in a background tab.
  async function verifyLink(focused: boolean) {
    verification?.abort();
    foreground = focused;
    linkVerified = false;
    checkFailed = false;
    if (!focused || !privateLink || disposed) return;
    verification = new AbortController();
    const { signal } = verification;
    const tag = session.me.sessionTag;
    try {
      const current = await getMe(signal);
      if (signal.aborted || !inForeground()) return;
      if (sameSession(owner, owner.sessionTag, current)) {
        linkVerified = true;
        await tick();
        if (!signal.aborted) linkField?.focus();
        return;
      }
    } catch (err) {
      if (signal.aborted) return;
      if (unauthorized(err)) {
        clearDialog();
        session.expire(tag);
      } else checkFailed = true;
      return;
    }
    clearDialog();
    void session.refresh();
  }
  onMount(() => watchForeground((focused) => void verifyLink(focused && session.verified)));
  $effect(() => {
    const verified = session.verified;
    untrack(() => {
      if (privateLink) void verifyLink(verified && inForeground());
    });
  });

  async function copy() {
    if (!linkVerified || !inForeground()) return;
    try {
      await navigator.clipboard.writeText(privateLink);
      copyMessage = 'Link copied.';
    } catch {
      linkField?.select();
      copyMessage = 'Select and copy the link manually.';
    }
  }
  async function createLink() {
    preparing = true;
    try {
      const prepared = await prepareHandoff(recipient(entry, email, role), window.location.origin);
      if (disposed) return;
      pendingLink = prepared.link;
      const input = prepared.input;
      await changes.save(
        (key) => {
          // Retry keeps the operation key, but can follow a password change.
          owner = session.me;
          return issueHandoff(input, key);
        },
        '',
        {
          success() {
            if (disposed) return;
            privateLink = pendingLink;
            pendingLink = '';
            void verifyLink(inForeground() && session.verified);
          }
        }
      );
      if (!changes.retry) pendingLink = '';
    } catch {
      pendingLink = '';
      changes.error = 'Could not create a secure link. Use HTTPS or localhost and try again.';
    } finally {
      preparing = false;
    }
  }
  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (locked || privateLink) return;
    if (managing && entry) {
      if (!changed) return;
      const input = { expectedVersion: entry.version, active, role };
      void changes.save((key) => updateMember(entry.id, input, key), 'Account updated.', {
        success: close,
        identity: self
      });
    } else if (action === 'dismiss') {
      void changes.save((key) => dismissAccessRequest(entry.id, key), 'Request dismissed.', {
        success: close
      });
    } else if (action === 'revoke') {
      void changes.save((key) => revokeHandoff(entry.id, key), 'Link revoked.', { success: close });
    } else {
      void createLink();
    }
  }
</script>

<svelte:window onpagehide={clearDialog} />

<Dialog.Root
  open={true}
  onOpenChange={(open) => {
    if (!open && !busy) dismiss();
  }}
>
  <Dialog.Content
    class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
    showCloseButton={!busy}
    escapeKeydownBehavior={busy ? 'ignore' : 'close'}
    interactOutsideBehavior={busy ? 'ignore' : 'close'}
  >
    <Dialog.Title class="px-5 pt-5 pr-12">{title}</Dialog.Title>
    {#if privateLink && !linkVerified}
      <div class="grid gap-4 p-5">
        <Dialog.Description>
          {foreground
            ? 'Still verifies your session before showing the link.'
            : 'Return to this tab to verify your session before viewing the link.'}
        </Dialog.Description>
        {#if checkFailed}
          <p role="alert" class="text-destructive">
            Could not verify your session. Check your connection and try again.
          </p>
          <Button onclick={() => verifyLink(inForeground())}>Retry</Button>
        {/if}
      </div>
    {:else if privateLink}
      <div class="grid gap-4 overflow-auto p-5">
        <Dialog.Description>
          Share this single-use link privately with <strong>{email}</strong> after verifying their
          identity. It expires in {reset ? '1 hour' : '72 hours'} and won’t be shown again.
        </Dialog.Description>
        <label class="field">
          Private link
          <input
            readonly
            autocomplete="off"
            spellcheck="false"
            bind:this={linkField}
            value={privateLink}
            onfocus={(event) => event.currentTarget.select()}
          />
        </label>
        {#if copyMessage}<p role="status">{copyMessage}</p>{/if}
      </div>
      <footer class="dialog-footer">
        <Button variant="outline" onclick={copy}><Copy />Copy link</Button>
        <Button onclick={dismiss}>Done</Button>
      </footer>
    {:else}
      <form class="flex min-h-0 flex-col" onsubmit={submit}>
        <div class="overflow-auto">
          <fieldset class="grid gap-4 p-5" disabled={locked}>
            {#if entry}
              <Dialog.Description>
                {#if entry.name}<span class="block font-medium text-foreground">
                    {entry.name}
                  </span>{/if}
                {entry.email}
              </Dialog.Description>
            {:else}
              <label class="field">
                Email<input
                  type="text"
                  inputmode="email"
                  required
                  maxlength="254"
                  autocomplete="off"
                  bind:value={email}
                />
              </label>
            {/if}
            {#if managing || action === 'invite'}
              <label class="field">
                Role
                <select bind:value={role}>
                  <option value="admin">Admin</option>
                  <option value="member">Member</option>
                  <option value="viewer">Viewer</option>
                </select>
              </label>
            {/if}
            {#if managing && entry}
              <label class="flex items-center gap-2 font-medium">
                <input type="checkbox" class="size-4 accent-primary" bind:checked={active} />Active
              </label>
              <p class="text-muted-foreground">
                Two-step sign-in: {entry.twoStep ? 'Set up' : 'Not set up'}
              </p>
              {#if changed}
                <p>
                  Saving ends {self ? 'your' : 'this person’s'} sessions and revokes outstanding links
                  issued by or for {self ? 'you' : 'them'}.
                </p>
                {#if entry.active !== active}
                  <p>Deactivation removes all project grants. Reactivation doesn’t restore them.</p>
                {/if}
                {#if entry.role === 'admin' && entry.active}
                  <p>Keep an active admin in the workspace and in every private project.</p>
                {/if}
              {:else if entry.active}
                <Button
                  variant="outline"
                  class="justify-self-start"
                  onclick={() => {
                    changes.clear();
                    managing = false;
                  }}
                >
                  Reset password
                </Button>
              {/if}
            {:else if action === 'dismiss'}
              <p>This removes the request without creating a link.</p>
            {:else if action === 'revoke'}
              <p>This link will stop working immediately.</p>
            {:else}
              {#if entry?.kind === 'invite' || entry?.kind === 'joinRequest'}
                <p>Invitation role: <span class="font-medium capitalize">{entry.role}</span></p>
              {/if}
              {#if entry?.kind === 'invite' || entry?.kind === 'reset'}
                <p>Creating a new link immediately revokes the previous one.</p>
              {/if}
              <p>
                Verify this person through a trusted channel before continuing.
                {#if reset}Using the link ends their sessions but keeps two-step sign-in in place.
                {:else if entry?.kind === 'joinRequest'}An email domain alone doesn’t prove
                  ownership.{/if}
              </p>
              <p class="text-muted-foreground">
                Share the link yourself. It works once and expires in {reset
                  ? '1 hour'
                  : '72 hours'}.
              </p>
            {/if}
          </fieldset>
          <Feedback {changes} modal />
        </div>
        <footer class="dialog-footer">
          <Button variant="outline" disabled={busy} onclick={dismiss}>Cancel</Button>
          <Button type="submit" disabled={locked || (managing && !changed)}>
            {busy
              ? 'Saving…'
              : managing
                ? 'Save changes'
                : action === 'dismiss'
                  ? 'Dismiss'
                  : action === 'revoke'
                    ? 'Revoke'
                    : 'Create link'}
          </Button>
        </footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>
