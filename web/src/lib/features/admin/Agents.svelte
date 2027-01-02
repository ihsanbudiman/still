<script lang="ts">
  import { Ellipsis, FlaskConical, Pause, Pencil, Play, Trash2 } from '@lucide/svelte';
  import { request, getAdminProjects } from '$lib/api/client';
  import { Badge, Button, buttonVariants, Callout, Dialog, DropdownMenu } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import AgentAvatar from '../agents/AgentAvatar.svelte';
  import AgentConnectionForm from './AgentConnectionForm.svelte';
  import AgentSessionsPanel from './AgentSessionsPanel.svelte';
  import AgentDialog, { type AgentDraft } from './AgentDialog.svelte';
  import ProviderDialog, { type ProviderDraft } from './ProviderDialog.svelte';
  import { usesSavedKeys } from './sandbox';
  import { PROTOCOL_OPTIONS } from './providers';
  import Page from './Page.svelte';
  import Feedback from './Feedback.svelte';
  import TableScroll from './TableScroll.svelte';
  import {
    AGENT_TOOL_LABELS,
    formatCost,
    formatMinutes,
    modelFor,
    providerHost,
    providersFor,
    type AgentConnection,
    type AgentDirectory,
    type AgentProfile,
    type AgentProject,
    type AgentProvider,
    type AgentTestResult
  } from './agents';
  import type { Changes } from './changes.svelte';

  type AgentsData = {
    directory: AgentDirectory;
    connection: AgentConnection;
    projects: AgentProject[];
  };

  let editingId = $state('');
  let creating = $state(false);
  let deletingId = $state('');
  let editDraft = $state.raw<AgentDraft | undefined>();
  // Undefined while no provider dialog is open; an empty ID adds a provider.
  let providerId = $state<string>();
  let providerDraft = $state.raw<ProviderDraft | undefined>();
  let deletingProviderId = $state('');
  let connectionDialog = $state(false);
  let currentChanges = $state.raw<Changes>();
  let testing = $state<string>();
  let testResult = $state<{ id: string; ok: boolean; message: string }>();
  let testError = $state<{ id: string; message: string }>();

  function load(signal: AbortSignal) {
    return Promise.all([
      request<AgentDirectory>('/api/v1/admin/agents', { signal }),
      request<AgentConnection>('/api/v1/admin/agent-connection', { signal }),
      getAdminProjects(signal)
    ]).then(([directory, connection, adminProjects]): AgentsData => ({
      directory,
      connection,
      projects: adminProjects.items.map((item) => ({
        id: item.project.id,
        key: item.project.key,
        name: item.project.name
      }))
    }));
  }

  async function togglePaused(profile: AgentProfile, changes: Changes) {
    if (changes.locked) return;
    await changes.save(
      (token) =>
        request<AgentProfile>('/api/v1/admin/agents/{id}/paused', {
          method: 'PUT',
          path: { id: profile.id },
          data: { paused: !profile.paused, expectedVersion: profile.version },
          retryKey: token
        }),
      profile.paused ? `${profile.name} resumed.` : `${profile.name} paused.`
    );
  }

  async function testAgent(profile: AgentProfile) {
    if (testing) return;
    testing = profile.id;
    testError = undefined;
    testResult = undefined;
    try {
      const result = await request<AgentTestResult>('/api/v1/admin/agents/{id}/test', {
        method: 'POST',
        path: { id: profile.id },
        data: { expectedVersion: profile.version },
        retryKey: newRetryKey()
      });
      testResult = { id: profile.id, ok: result.ok, message: result.message };
    } catch (error) {
      testError = { id: profile.id, message: failure(error) };
    } finally {
      testing = undefined;
    }
  }

  function rememberChanges(changes: Changes) {
    return (_node: HTMLElement) => {
      currentChanges = changes;
    };
  }

  function clearChanges(changes: Changes | undefined) {
    if (changes && !changes.retry) changes.clear();
  }

  function closeAgentDialog(changes: Changes) {
    clearChanges(changes);
    creating = false;
    editingId = '';
    editDraft = undefined;
  }

  function closeRemove(changes: Changes) {
    clearChanges(changes);
    deletingId = '';
    deletingProviderId = '';
  }

  function openProvider(id: string, changes: Changes) {
    clearChanges(changes);
    providerDraft = undefined;
    providerId = id;
  }

  function closeProvider() {
    providerId = undefined;
    providerDraft = undefined;
  }

  // The agent dialog waits underneath. What was just added is what it is for.
  function providerSaved(saved: AgentProvider, before?: AgentProvider) {
    closeProvider();
    if (!editDraft) return;
    const input = editDraft.input;
    if (before && input.provider !== saved.id) return;
    const known = new Set(before?.models.map((model) => model.id));
    const added = saved.models.filter((model) => !known.has(model.id)).map((model) => model.id);
    // Claude Code cannot use other providers, but Pi can.
    const tool =
      input.tool === 'claude-code' && !providersFor(input.tool, [saved]).length ? 'pi' : input.tool;
    editDraft = {
      ...editDraft,
      input: {
        ...input,
        tool,
        provider: saved.id,
        model: modelFor(tool, saved, before ? (added.at(-1) ?? input.model) : '')
      }
    };
  }

  async function removeProvider(provider: AgentProvider, changes: Changes) {
    if (changes.locked) return;
    await changes.save(
      (token) =>
        request('/api/v1/admin/agent-providers/{id}', {
          method: 'DELETE',
          path: { id: provider.id },
          data: { expectedVersion: provider.version },
          retryKey: token
        }),
      `${provider.name} removed.`,
      { success: () => closeRemove(changes) }
    );
  }

  async function removeAgent(profile: AgentProfile, changes: Changes) {
    if (changes.locked) return;
    await changes.save(
      (token) =>
        request('/api/v1/admin/agents/{id}', {
          method: 'DELETE',
          path: { id: profile.id },
          data: { expectedVersion: profile.version },
          retryKey: token
        }),
      `${profile.name} removed.`,
      {
        success() {
          closeRemove(changes);
        }
      }
    );
  }
</script>

<Page
  title="Agents"
  description="Create coding agents people can hand tickets to."
  resource={['agents']}
  {load}
>
  {#snippet actions(data)}
    <Button
      disabled={!data || !!currentChanges?.locked}
      onclick={() => {
        if (currentChanges?.locked) return;
        clearChanges(currentChanges);
        editDraft = undefined;
        creating = true;
      }}
    >
      New agent
    </Button>
  {/snippet}
  {#snippet children(data, changes)}
    {const editing = $derived(
      editingId ? data.directory.items.find((item) => item.id === editingId) : undefined
    )}
    {const deleting = $derived(
      deletingId ? data.directory.items.find((item) => item.id === deletingId) : undefined
    )}
    {const providers = $derived(data.directory.providers)}
    {const savedKeys = $derived(usesSavedKeys(data.connection))}
    {const editingProvider = $derived(providers.find((item) => item.id === providerId))}
    {const deletingProvider = $derived(providers.find((item) => item.id === deletingProviderId))}
    {const providerOpen = $derived(providerId === '' || !!editingProvider)}
    {const dialogOpen = $derived(
      creating || connectionDialog || providerOpen || !!editing || !!deleting || !!deletingProvider
    )}
    {#if !dialogOpen}<Feedback {changes} />{/if}
    {#if !data.directory.available}
      <Callout tone="amber" compact>
        Agents are turned off on this server. Profiles can be saved, but people cannot delegate work
        until the server runs without <code>STILL_AGENT_RUNNER=off</code>.
      </Callout>
    {/if}
    <AgentConnectionForm
      connection={data.connection}
      {changes}
      onDialogChange={(open) => (connectionDialog = open)}
    />

    <AgentSessionsPanel />

    <section class="panel" aria-labelledby="agents-list-title" {@attach rememberChanges(changes)}>
      <header class="card-head">
        <div class="grow">
          <h2 id="agents-list-title">Agent profiles</h2>
          <p>
            Editing a profile changes new sessions only. Each session keeps a copy of the settings
            it started with.
          </p>
        </div>
      </header>
      {#if data.directory.items.length}
        <TableScroll label="Agent profiles">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Agent</th>
                <th scope="col">Tool and model</th>
                <th scope="col">{savedKeys ? 'API key' : 'InstaBox key'}</th>
                <th scope="col">Limits</th>
                <th scope="col">Projects</th>
                <th scope="col">Status</th>
                <th scope="col"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {#each data.directory.items as agent (agent.id)}
                {const provider = $derived(providers.find((item) => item.id === agent.provider))}
                <tr>
                  <td>
                    <div class="flex items-center gap-2">
                      <AgentAvatar name={agent.name} color={agent.avatarColor} size={24} />
                      <span class="font-medium">{agent.name}</span>
                    </div>
                  </td>
                  <td>
                    <div class="font-medium">{AGENT_TOOL_LABELS[agent.tool]}</div>
                    <div class="text-muted-foreground">
                      {provider?.name ?? agent.provider} ·
                      {agent.model}
                    </div>
                  </td>
                  <td>
                    {#if savedKeys}
                      <Badge variant="tinted" tone={provider?.hasApiKey ? 'green' : 'amber'}>
                        {provider?.hasApiKey ? 'Saved' : 'Missing'}
                      </Badge>
                    {:else if agent.keyName}
                      <code class="text-xs">{agent.keyName}</code>
                    {:else}
                      <span class="text-muted-foreground">None</span>
                    {/if}
                  </td>
                  <td class="text-muted-foreground">
                    {formatMinutes(agent.maxMinutes)} · {formatCost(agent.maxCostCents)}
                  </td>
                  <td class="text-muted-foreground">
                    {agent.projects.length}
                    {#if agent.restrictedProjects}
                      + {agent.restrictedProjects} hidden
                    {/if}
                  </td>
                  <td>
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Badge variant="tinted" tone={agent.paused ? 'amber' : 'green'} dot>
                        {agent.paused ? 'Paused' : 'Active'}
                      </Badge>
                      {#if agent.unfinishedSessions}
                        <Badge variant="outline">
                          {agent.unfinishedSessions} running
                        </Badge>
                      {/if}
                      {#if testing === agent.id}
                        <Badge variant="outline">Testing…</Badge>
                      {/if}
                    </div>
                    {#if testResult?.id === agent.id}
                      <p
                        class={[
                          'mt-1 max-w-[260px] whitespace-normal text-xs',
                          { 'text-destructive': !testResult.ok }
                        ]}
                        role="status"
                      >
                        {testResult.message}
                      </p>
                    {/if}
                    {#if testError?.id === agent.id}
                      <p
                        class="mt-1 max-w-[260px] whitespace-normal text-xs text-destructive"
                        role="alert"
                      >
                        {testError.message}
                      </p>
                    {/if}
                  </td>
                  <td class="actions-cell">
                    <DropdownMenu
                      align="end"
                      label={'Actions for ' + agent.name}
                      class={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}
                      disabled={changes.locked}
                      items={[
                        {
                          name: 'Edit',
                          icon: Pencil,
                          disabled: changes.locked,
                          run: () => {
                            clearChanges(changes);
                            editDraft = undefined;
                            editingId = agent.id;
                          }
                        },
                        {
                          name: testing === agent.id ? 'Testing…' : 'Test',
                          icon: FlaskConical,
                          disabled: !!testing,
                          run: () => void testAgent(agent)
                        },
                        {
                          name: agent.paused ? 'Resume' : 'Pause',
                          icon: agent.paused ? Play : Pause,
                          disabled: changes.locked,
                          run: () => void togglePaused(agent, changes)
                        },
                        {
                          name: 'Remove',
                          icon: Trash2,
                          destructive: true,
                          divider: true,
                          disabled: changes.locked,
                          run: () => {
                            clearChanges(changes);
                            deletingId = agent.id;
                          }
                        }
                      ]}
                    >
                      <Ellipsis aria-hidden="true" />
                    </DropdownMenu>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else}
        <p class="empty">No agents yet. Create one, then pick it as Delegate on a ticket.</p>
      {/if}
    </section>

    <section class="panel" aria-labelledby="providers-list-title">
      <header class="card-head">
        <div class="min-w-[220px] flex-1">
          <h2 id="providers-list-title">Model providers</h2>
          <p>
            The AI services agents can use, with their models and prices. Any service with an
            OpenAI-compatible or Anthropic-compatible API works.
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={changes.locked}
          onclick={() => openProvider('', changes)}
        >
          Add provider
        </Button>
      </header>
      {#if providers.length}
        <TableScroll label="Model providers">
          <table class="settings-table providers">
            <thead>
              <tr>
                <th scope="col">Provider</th>
                <th scope="col">API</th>
                <th scope="col">API key</th>
                <th scope="col">Models</th>
                <th scope="col">Used by</th>
                <th scope="col"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {#each providers as provider (provider.id)}
                {const users = $derived(
                  data.directory.items.filter((agent) => agent.provider === provider.id).length
                )}
                <tr>
                  <td>
                    <div class="font-medium">{provider.name}</div>
                    <div class="text-muted-foreground">{providerHost(provider.baseUrl)}</div>
                  </td>
                  <td class="text-muted-foreground">
                    {PROTOCOL_OPTIONS.find((option) => option.value === provider.protocol)?.label}
                  </td>
                  <td class="text-muted-foreground">
                    {#if provider.hasApiKey}
                      <Badge variant="tinted" tone="green">Saved</Badge>
                    {:else}
                      None
                    {/if}
                  </td>
                  <td class="text-muted-foreground">{provider.models.length}</td>
                  <td class="text-muted-foreground">
                    {users ? `${users} ${users === 1 ? 'agent' : 'agents'}` : 'No agents'}
                  </td>
                  <td class="actions-cell">
                    <DropdownMenu
                      align="end"
                      label={'Actions for ' + provider.name}
                      class={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}
                      disabled={changes.locked}
                      items={[
                        {
                          name: 'Edit',
                          icon: Pencil,
                          disabled: changes.locked,
                          run: () => openProvider(provider.id, changes)
                        },
                        {
                          name: 'Remove',
                          icon: Trash2,
                          destructive: true,
                          divider: true,
                          disabled: changes.locked,
                          run: () => {
                            clearChanges(changes);
                            deletingProviderId = provider.id;
                          }
                        }
                      ]}
                    >
                      <Ellipsis aria-hidden="true" />
                    </DropdownMenu>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else}
        <p class="empty">No providers yet. Add one before you create an agent.</p>
      {/if}
    </section>

    {#if providerOpen}
      {#key editingProvider?.id}
        <ProviderDialog
          provider={editingProvider}
          {changes}
          close={() => {
            clearChanges(changes);
            closeProvider();
          }}
          saved={providerSaved}
          back={creating || !!editing}
          draft={providerDraft}
          onDraftChange={(next) => (providerDraft = next)}
        />
      {/key}
    {:else if creating}
      <AgentDialog
        agents={data.directory.items}
        {providers}
        connection={data.connection}
        projects={data.projects}
        {changes}
        editProvider={(id = '') => openProvider(id, changes)}
        draft={editDraft}
        onDraftChange={(next) => (editDraft = next)}
        close={() => closeAgentDialog(changes)}
      />
    {:else if editing}
      <AgentDialog
        profile={editing}
        agents={data.directory.items}
        {providers}
        connection={data.connection}
        editProvider={(id = '') => openProvider(id, changes)}
        projects={data.projects}
        restrictedProjects={editing.restrictedProjects}
        {changes}
        draft={editDraft}
        onDraftChange={(next) => (editDraft = next)}
        close={() => closeAgentDialog(changes)}
      />
    {/if}

    {#snippet removal(title: string, text: string, action: string, remove: () => void)}
      <Dialog.Root
        open={true}
        onOpenChange={(open) => {
          if (!open && !changes.pending) closeRemove(changes);
        }}
      >
        <Dialog.Content
          class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
          showCloseButton={!changes.pending}
          escapeKeydownBehavior={changes.pending ? 'ignore' : 'close'}
          interactOutsideBehavior={changes.pending ? 'ignore' : 'close'}
        >
          <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">{title}</Dialog.Title>
          <div class="grid gap-3 px-[22px] pt-1 pb-4">
            <Dialog.Description>{text}</Dialog.Description>
          </div>
          {#if changes.conflict}
            <p class="px-[22px] pb-2 text-destructive" role="alert">{changes.conflict}</p>
          {/if}
          <Feedback {changes} modal />
          <footer class="dialog-footer">
            <Button
              variant="outline"
              disabled={changes.pending}
              onclick={() => closeRemove(changes)}
            >
              Cancel
            </Button>
            <Button variant="destructive" disabled={changes.locked} onclick={remove}>
              {changes.pending ? 'Removing…' : action}
            </Button>
          </footer>
        </Dialog.Content>
      </Dialog.Root>
    {/snippet}
    {#if deleting}
      {@render removal(
        `Remove ${deleting.name}?`,
        (deleting.unfinishedSessions
          ? `${deleting.unfinishedSessions} unfinished ${deleting.unfinishedSessions === 1 ? 'session' : 'sessions'} will stop. `
          : '') + 'The agent disappears from project pickers. Past sessions stay on tickets.',
        'Remove agent',
        () => void removeAgent(deleting, changes)
      )}
    {:else if deletingProvider}
      {@render removal(
        `Remove ${deletingProvider.name}?`,
        'Agents can no longer choose this provider and its models. Sessions that already started keep their copy.',
        'Remove provider',
        () => void removeProvider(deletingProvider, changes)
      )}
    {/if}
  {/snippet}
</Page>

<style>
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 10px;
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
  table {
    --table-min: 720px;
  }
  table.providers {
    --table-min: 560px;
  }
  th,
  td {
    white-space: nowrap;
  }
  .actions-cell {
    width: 1%;
    text-align: right;
  }
</style>
