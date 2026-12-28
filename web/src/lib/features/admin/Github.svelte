<script lang="ts">
  import { onDestroy } from 'svelte';
  import { useQueryClient } from '@tanstack/svelte-query';
  import {
    ArrowRight,
    Check,
    Copy,
    Eye,
    GitBranch,
    LockKeyhole,
    TriangleAlert
  } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, Callout, Dialog } from '$lib/design-system';
  import { relativeTime } from '$lib/relative-time';
  import { useSession } from '$lib/state/session';
  import Feedback from './Feedback.svelte';
  import GithubForm from './GithubForm.svelte';
  import GithubIcon from './GithubIcon.svelte';
  import GithubRepositories from './GithubRepositories.svelte';
  import Page from './Page.svelte';
  import type { Changes } from './changes.svelte';
  import type { GithubConnection, GithubProjectRef } from './github';

  const session = useSession();
  const client = useQueryClient();
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });

  let editing = $state(false);
  let confirming = $state(false);
  let copyStatus = $state('');
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  function load(signal: AbortSignal) {
    return request<GithubConnection>('/api/v1/admin/github', { signal });
  }

  function sync(next: GithubConnection) {
    client.setQueryData([...session.scope, 'admin', 'github'], next);
  }

  function linkedProjects(connection: GithubConnection) {
    const seen = new Set<string>();
    const projects: GithubProjectRef[] = [];
    for (const repo of connection.repositories) {
      for (const { project } of repo.links) {
        if (seen.has(project.id)) continue;
        seen.add(project.id);
        projects.push(project);
      }
    }
    return projects;
  }

  async function copyWebhook(url: string) {
    clearTimeout(copyTimer);
    try {
      await navigator.clipboard.writeText(url);
      copyStatus = 'Webhook URL copied.';
    } catch {
      copyStatus = 'Could not copy the webhook URL. Check clipboard access.';
    }
    copyTimer = setTimeout(() => (copyStatus = ''), 4000);
  }

  async function disconnect(connection: GithubConnection, changes: Changes) {
    if (changes.locked) return;
    await changes.save(
      (token) =>
        request<GithubConnection>('/api/v1/admin/github', {
          method: 'DELETE',
          data: { expectedVersion: connection.version },
          retryKey: token
        }),
      'GitHub disconnected.',
      {
        success(result) {
          confirming = false;
          editing = false;
          sync(result as GithubConnection);
        }
      }
    );
  }

  onDestroy(() => clearTimeout(copyTimer));
</script>

<Page
  title="GitHub"
  description="Connect once here. Each project then sets its own rules."
  resource={['github']}
  {load}
>
  {#snippet children(connection, changes, current)}
    {#if !confirming}<Feedback {changes} />{/if}
    {#if !connection.connected}
      <section class="panel" aria-labelledby="github-setup-title">
        <header class="card-head">
          <h2 id="github-setup-title">Connect GitHub</h2>
          <p>
            See branches, pull requests and checks on every issue. An admin connects it once for the
            whole workspace.
          </p>
        </header>
        <div class="px-[18px] pb-[18px]">
          <h3 class="mb-2 font-medium">Set up a GitHub App</h3>
          <ol class="setup-steps">
            <li>
              In GitHub, open your organization’s settings, then <b>Developer settings</b> →
              <b>GitHub Apps</b> → <b>New GitHub App</b>.
            </li>
            <li>
              Set these repository permissions exactly: <b>Contents: Read and write</b>,
              <b>Pull requests: Read and write</b>, <b>Checks: Read-only</b>,
              <b>Commit statuses: Read-only</b>. GitHub adds <b>Metadata: Read-only</b> automatically.
              Still uses pull request write access only to open draft pull requests for delegated agents.
            </li>
            <li>
              <div class="flex flex-wrap items-center gap-2">
                <span>Webhook URL</span>
                <code class="webhook-url">{connection.webhookUrl}</code>
                <Button
                  variant="outline"
                  size="sm"
                  aria-label="Copy webhook URL"
                  onclick={() => void copyWebhook(connection.webhookUrl)}
                >
                  {#if copyStatus === 'Webhook URL copied.'}
                    <Check aria-hidden="true" />Copied
                  {:else}
                    <Copy aria-hidden="true" />Copy
                  {/if}
                </Button>
                <span role="status" class="text-xs text-muted-foreground">{copyStatus}</span>
              </div>
              <p class="mt-1 text-muted-foreground">
                Only useful when GitHub can reach this server. Otherwise turn Webhook off; Still
                checks every minute.
              </p>
            </li>
            <li>
              Select these events: <b>Create</b>, <b>Delete</b>, <b>Push</b>, <b>Pull request</b>,
              <b>Check suite</b>, <b>Status</b>.
            </li>
            <li>Save the app, then install it on the repositories you want Still to use.</li>
          </ol>
        </div>
      </section>

      <section class="panel" aria-labelledby="github-connect-title">
        <header class="card-head">
          <h2 id="github-connect-title">Connect your GitHub App</h2>
          <p>Enter the App ID and private key from the app you created.</p>
        </header>
        <GithubForm {connection} {changes} mode="connect" {sync} />
      </section>
    {:else}
      <section class="panel" aria-label="GitHub connection">
        <div class="connection-row">
          <span class="ds-icon-tile"><GithubIcon /></span>
          <div class="min-w-0 grow">
            <p class="font-medium">
              {connection.appName ??
                (connection.appId ? `GitHub App ${connection.appId}` : 'GitHub App')}
            </p>
            <p class="text-muted-foreground">
              {#if connection.connectedBy}Connected by {connection.connectedBy
                  .name}{:else}Connected{/if}
              {#if connection.connectedAt}
                {' '}
                <time
                  datetime={connection.connectedAt}
                  title={date.format(new Date(connection.connectedAt))}
                >
                  {relativeTime(connection.connectedAt)}
                </time>
              {/if}
            </p>
          </div>
          <Badge variant="tinted" tone="green" dot>Connected</Badge>
          <div class="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              aria-expanded={editing}
              disabled={changes.locked}
              onclick={() => (editing = !editing)}
            >
              Edit credentials
            </Button>
            <Button
              variant="outline"
              class="text-destructive"
              disabled={changes.locked}
              onclick={() => {
                changes.clear();
                confirming = true;
              }}
            >
              Disconnect
            </Button>
          </div>
        </div>
        <div class="connection-details">
          <div class="detail-row">
            <span class="font-medium">Webhook</span>
            <span class="text-muted-foreground">
              {#if connection.lastDeliveryAt}
                Last delivery
                <time
                  datetime={connection.lastDeliveryAt}
                  title={date.format(new Date(connection.lastDeliveryAt))}
                >
                  {relativeTime(connection.lastDeliveryAt)}
                </time>
              {:else}
                Checking every minute
              {/if}
              {#if connection.webhookSecretConfigured}
                · Secret saved
              {:else}
                · No webhook secret
              {/if}
            </span>
          </div>
          <div class="detail-row">
            <span class="font-medium">Webhook URL</span>
            <code class="webhook-url">{connection.webhookUrl}</code>
            <Button
              variant="outline"
              size="sm"
              aria-label="Copy webhook URL"
              onclick={() => void copyWebhook(connection.webhookUrl)}
            >
              {#if copyStatus === 'Webhook URL copied.'}
                <Check aria-hidden="true" />Copied
              {:else}
                <Copy aria-hidden="true" />Copy
              {/if}
            </Button>
            <span role="status" class="text-xs text-muted-foreground">{copyStatus}</span>
          </div>
          {#if connection.syncedAt}
            <div class="detail-row">
              <span class="font-medium">Last checked</span>
              <span class="text-muted-foreground">
                <time
                  datetime={connection.syncedAt}
                  title={date.format(new Date(connection.syncedAt))}
                >
                  {relativeTime(connection.syncedAt)}
                </time>
              </span>
            </div>
          {/if}
        </div>
        {#if connection.error}
          <div class="px-[18px] pb-[18px]">
            <Callout tone="destructive" compact>
              {#snippet icon()}<TriangleAlert aria-hidden="true" />{/snippet}
              {connection.error}
            </Callout>
          </div>
        {/if}
        {#if editing}
          <div class="border-t border-border-subtle">
            <GithubForm
              {connection}
              {changes}
              mode="edit"
              {sync}
              onSaved={() => (editing = false)}
              onCancel={() => (editing = false)}
            />
          </div>
        {/if}
      </section>

      <GithubRepositories {connection} {changes} {current} />

      <section class="panel" aria-labelledby="github-access-title">
        <header class="card-head">
          <h2 id="github-access-title">What Still can access</h2>
        </header>
        <div class="access-row">
          <Eye aria-hidden="true" />
          <div>
            <b>Pull requests</b>
            <span>Read, and write only to open draft pull requests for delegated agents</span>
          </div>
        </div>
        <div class="access-row">
          <Eye aria-hidden="true" />
          <div>
            <b>Checks</b>
            <span>Read only</span>
          </div>
        </div>
        <div class="access-row">
          <GitBranch aria-hidden="true" />
          <div>
            <b>Commits and branches</b>
            <span>
              Read, and write only to create branches for issues and agent draft pull requests
            </span>
          </div>
        </div>
        <div class="access-row">
          <Eye aria-hidden="true" />
          <div>
            <b>Repository metadata</b>
            <span>Read only</span>
          </div>
        </div>
        <div class="access-row">
          <LockKeyhole aria-hidden="true" />
          <div>
            <b>Secrets and repository settings</b>
            <span>No access</span>
          </div>
        </div>
        <div class="access-note">
          <p>
            GitHub grants the app write access to code and pull requests. Still uses it only to
            create a branch when someone asks or to open a draft pull request for a delegated agent.
            It never merges or approves a pull request.
          </p>
          <p>Still cannot use workflow permissions, so it cannot change workflow files.</p>
        </div>
      </section>

      {#if linkedProjects(connection).length}
        <div class="flex flex-wrap gap-2">
          {#each linkedProjects(connection) as project (project.id)}
            <Button variant="outline" href={`/p/${project.key}/settings/github`}>
              Set rules for {project.name}<ArrowRight aria-hidden="true" />
            </Button>
          {/each}
        </div>
      {/if}

      <Dialog.Root
        open={confirming}
        onOpenChange={(open) => {
          if (!open && !changes.locked) {
            changes.clear();
            confirming = false;
          }
        }}
      >
        <Dialog.Content
          class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
          showCloseButton={!changes.locked}
          escapeKeydownBehavior={changes.locked ? 'ignore' : 'close'}
          interactOutsideBehavior={changes.locked ? 'ignore' : 'close'}
        >
          <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Disconnect GitHub?</Dialog.Title>
          <div class="grid gap-3 px-[22px] pt-1 pb-4">
            <Dialog.Description>
              Issues will stop showing branches and pull requests. Nothing on GitHub changes.
            </Dialog.Description>
          </div>
          <Feedback {changes} modal />
          <footer class="dialog-footer">
            <Button
              variant="outline"
              disabled={changes.locked}
              onclick={() => {
                changes.clear();
                confirming = false;
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={changes.locked}
              onclick={() => void disconnect(connection, changes)}
            >
              {changes.pending ? 'Disconnecting…' : 'Disconnect'}
            </Button>
          </footer>
        </Dialog.Content>
      </Dialog.Root>
    {/if}
  {/snippet}
</Page>

<style>
  .card-head {
    padding: 16px 18px 13px;
  }
  .card-head h2 {
    font-size: 14px;
    font-weight: 600;
  }
  .card-head p {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .setup-steps {
    padding-inline-start: 20px;
    list-style: decimal;
  }
  .setup-steps li + li {
    margin-top: 8px;
  }
  .setup-steps b {
    font-weight: 500;
  }
  .webhook-url {
    font-family: var(--font-mono);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .connection-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
    padding: 16px 18px;
  }
  .connection-details {
    border-top: 1px solid var(--border-subtle);
  }
  .detail-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    padding: 11px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .detail-row:first-child {
    border-top: 0;
  }
  .access-row {
    display: flex;
    align-items: flex-start;
    gap: 11px;
    padding: 12px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .access-row :global(svg) {
    margin-top: 1px;
    color: var(--muted-foreground);
  }
  .access-row b {
    display: block;
    font-weight: 500;
  }
  .access-row span {
    color: var(--muted-foreground);
  }
  .access-note {
    display: grid;
    gap: 4px;
    padding: 12px 18px 16px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
</style>
