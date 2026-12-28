<script module lang="ts">
  import type { AgentInput } from './agents';

  export type AgentDraft = {
    input: AgentInput;
    cost: string;
    baseline: AgentInput;
    expectedVersion: number;
  };
</script>

<script lang="ts">
  import { untrack } from 'svelte';
  import { request } from '$lib/api/client';
  import { Button, Callout, Dialog, Select } from '$lib/design-system';
  import AgentAvatar from '../agents/AgentAvatar.svelte';
  import {
    AGENT_AVATAR_COLORS,
    AGENT_TOOLS,
    AGENT_TOOL_LABELS,
    agentInputFrom,
    agentInputProblem,
    agentInputsEqual,
    mergeAgentInput,
    defaultAgentInput,
    modelFor,
    providerHost,
    providersFor,
    startingChoice,
    type AgentConnection,
    type AgentProfile,
    type AgentProject,
    type AgentProvider,
    type AgentTool
  } from './agents';
  import { SANDBOXES, usesSavedKeys } from './sandbox';
  import Feedback from './Feedback.svelte';
  import type { Changes } from './changes.svelte';

  let {
    profile,
    agents,
    providers,
    connection,
    projects,
    restrictedProjects = 0,
    changes,
    close,
    editProvider,
    draft,
    onDraftChange
  }: {
    profile?: AgentProfile;
    /** All agents: a new one starts with what the workspace uses already. */
    agents: AgentProfile[];
    providers: AgentProvider[];
    /** The active sandbox decides where the AI key comes from. */
    connection: AgentConnection;
    projects: AgentProject[];
    restrictedProjects?: number;
    changes: Changes;
    close: () => void;
    /** Leaves this dialog to edit or add a provider, and comes back with the draft. */
    editProvider: (id?: string) => void;
    draft?: AgentDraft;
    onDraftChange?: (draft: AgentDraft) => void;
  } = $props();

  const uid = $props.id();
  const initial = untrack(() => {
    if (!profile) {
      const base = draft?.baseline ?? defaultAgentInput(providers, agents);
      const value = draft ? draft.input : base;
      return {
        input: structuredClone(value),
        cost: draft?.cost ?? (value.maxCostCents / 100).toFixed(2),
        baseline: structuredClone(base),
        expectedVersion: draft?.expectedVersion ?? 0
      };
    }
    const incoming = agentInputFrom(profile);
    if (draft && profile.version > draft.expectedVersion) {
      const merged = mergeAgentInput(draft.baseline, draft.input, incoming);
      const costChanged = draft.input.maxCostCents !== draft.baseline.maxCostCents;
      return {
        input: merged,
        cost: costChanged ? draft.cost : (merged.maxCostCents / 100).toFixed(2),
        baseline: incoming,
        expectedVersion: profile.version
      };
    }
    if (draft) {
      return {
        input: structuredClone(draft.input),
        cost: draft.cost,
        baseline: structuredClone(draft.baseline),
        expectedVersion: draft.expectedVersion
      };
    }
    return {
      input: structuredClone(incoming),
      cost: (incoming.maxCostCents / 100).toFixed(2),
      baseline: incoming,
      expectedVersion: profile.version
    };
  });
  let baseline = $state.raw<AgentInput>(initial.baseline);
  let expectedVersion = $state(initial.expectedVersion);
  let input = $state<AgentInput>(structuredClone(initial.input));
  let cost = $state(initial.cost);
  const savedKeys = $derived(usesSavedKeys(connection));
  const sandboxLabel = $derived(
    connection.provider ? SANDBOXES[connection.provider].label : 'InstaBox'
  );
  const dirty = $derived(!agentInputsEqual(input, baseline));
  const problem = $derived(agentInputProblem(input, providers, connection.connected && !savedKeys));
  const outdated = $derived(!!profile && !changes.pending && profile.version > expectedVersion);
  const canSave = $derived(dirty && !problem && !changes.locked && !changes.resetting && !outdated);
  const toolOptions = AGENT_TOOLS.map((tool) => ({
    value: tool,
    label: AGENT_TOOL_LABELS[tool]
  }));
  const provider = $derived(providers.find((item) => item.id === input.provider));
  const usable = $derived(providersFor(input.tool, providers));
  // Show what is saved, even if it is no longer set up.
  const providerOptions = $derived([
    ...usable.map((item) => ({ value: item.id, label: item.name })),
    ...(input.provider && !usable.some((item) => item.id === input.provider)
      ? [{ value: input.provider, label: (provider?.name ?? input.provider) + ' (not available)' }]
      : [])
  ]);
  const modelOptions = $derived([
    ...(provider?.models ?? []).map((model) => ({ value: model.id, label: model.id })),
    ...(input.model && !provider?.models.some((model) => model.id === input.model)
      ? [{ value: input.model, label: input.model + ' (not available)' }]
      : [])
  ]);
  const hiddenProjectCount = $derived(
    input.projectIds.filter((id) => !projects.some((project) => project.id === id)).length
  );

  $effect(() => {
    onDraftChange?.({
      input: $state.snapshot(input),
      cost,
      baseline: $state.snapshot(baseline),
      expectedVersion
    });
  });

  // Going back to an earlier choice brings back what was there.
  const lastModel: Record<string, string> = {};
  const lastProvider: Partial<Record<AgentTool, string>> = {};

  function choose(tool: AgentTool, id: string) {
    lastModel[input.provider] = input.model;
    lastProvider[input.tool] = input.provider;
    const next = providers.find((item) => item.id === id);
    input.tool = tool;
    input.provider = id;
    if (next) input.model = modelFor(tool, next, lastModel[id] ?? '', input.model);
  }

  function setTool(tool: AgentTool) {
    const options = providersFor(tool, providers);
    const start = startingChoice(tool, providers, agents);
    // Claude Code has a provider of its own. The other tools can share one.
    const wanted = [
      lastProvider[tool],
      input.tool === 'claude-code' ? undefined : input.provider
    ].find((id) => id && options.some((item) => item.id === id));
    if (!wanted) lastModel[start.provider] ??= start.model;
    choose(tool, wanted ?? start.provider);
  }

  function setCost(value: string) {
    cost = value;
    const parsed = Number(value);
    if (Number.isFinite(parsed)) input.maxCostCents = Math.round(parsed * 100);
  }

  function toggleProject(id: string, checked: boolean) {
    input.projectIds = checked
      ? [...new Set([...input.projectIds, id])]
      : input.projectIds.filter((item) => item !== id);
  }

  async function save() {
    if (!canSave) return;
    onDraftChange?.({
      input: $state.snapshot(input),
      cost,
      baseline: $state.snapshot(baseline),
      expectedVersion
    });
    if (profile) {
      const id = profile.id;
      const body = { agent: $state.snapshot(input), expectedVersion };
      await changes.save(
        (token) =>
          request<AgentProfile>('/api/v1/admin/agents/{id}', {
            method: 'PUT',
            path: { id },
            data: body,
            retryKey: token
          }),
        'Agent saved. New sessions use these settings.',
        { success: () => close() }
      );
    } else {
      const agent = $state.snapshot(input);
      await changes.save(
        (token) =>
          request<AgentProfile>('/api/v1/admin/agents', {
            method: 'POST',
            data: agent,
            retryKey: token
          }),
        'Agent created.',
        { success: () => close() }
      );
    }
  }
</script>

<Dialog.Root
  open={true}
  onOpenChange={(open) => {
    if (!open && !changes.pending) close();
  }}
>
  <Dialog.Content
    class="max-w-[min(560px,100%_-_32px)] wrap-anywhere max-h-[calc(100dvh_-_32px)] overflow-auto"
    showCloseButton={!changes.pending}
    escapeKeydownBehavior={changes.pending ? 'ignore' : 'close'}
    interactOutsideBehavior={changes.pending ? 'ignore' : 'close'}
  >
    <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-1">
      {profile ? 'Edit ' + profile.name : 'New agent'}
    </Dialog.Title>
    <Dialog.Description class="px-[22px] pb-3 text-muted-foreground">
      A profile is a name, a coding tool, a model and the rules for each session.
    </Dialog.Description>
    <form
      onsubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <div class="grid gap-3.5 px-[22px] pt-1 pb-5 sm:grid-cols-2">
        <label class="field sm:col-span-full">
          Name
          <input
            type="text"
            autocomplete="off"
            maxlength="100"
            aria-label="Agent name"
            placeholder="Such as Calvin"
            bind:value={input.name}
          />
        </label>

        <div class="field sm:col-span-full">
          <span>Avatar</span>
          <div class="flex flex-wrap items-center gap-2" role="group" aria-label="Avatar color">
            <AgentAvatar name={input.name || 'Agent'} color={input.avatarColor} size={30} />
            {#each AGENT_AVATAR_COLORS as color (color)}
              <button
                type="button"
                class={[
                  'swatch',
                  { selected: input.avatarColor.toLowerCase() === color.toLowerCase() }
                ]}
                style:--swatch={color}
                aria-label={'Use avatar color ' + color}
                aria-pressed={input.avatarColor.toLowerCase() === color.toLowerCase()}
                onclick={() => (input.avatarColor = color)}
              ></button>
            {/each}
          </div>
        </div>

        <div class="field">
          <span>Coding tool</span>
          <Select
            label="Coding tool"
            options={toolOptions}
            value={input.tool}
            onchange={(next) => setTool(next as AgentTool)}
          />
        </div>

        <div class="field">
          <span>Provider</span>
          <Select
            label="Provider"
            options={providerOptions}
            value={input.provider}
            placeholder="Choose a provider"
            onchange={(id) => choose(input.tool, id)}
          />
        </div>

        <div class="field sm:col-span-full">
          {#if input.tool === 'claude-code'}
            <label class="contents">
              Model
              <input
                type="text"
                autocomplete="off"
                spellcheck="false"
                aria-label="Model"
                list={uid + '-models'}
                placeholder="Such as claude-opus-5-6"
                bind:value={input.model}
              />
            </label>
            <datalist id={uid + '-models'}>
              {#each provider?.models ?? [] as model (model.id)}<option value={model.id}
                ></option>{/each}
            </datalist>
          {:else}
            <span>Model</span>
            <Select
              label="Model"
              options={modelOptions}
              value={input.model}
              placeholder={provider ? 'No models yet' : 'Choose a provider first'}
              disabled={!modelOptions.length}
              onchange={(id) => (input.model = id)}
            />
          {/if}
          <div class="flex flex-wrap items-center gap-x-1 font-normal text-muted-foreground">
            <span class="mr-auto">
              {provider ? 'Runs at ' + providerHost(provider.baseUrl) : ''}
            </span>
            {#if provider}
              <Button
                variant="ghost"
                size="sm"
                disabled={changes.locked}
                onclick={() => editProvider(input.provider)}
              >
                Add a model or edit {provider.name}
              </Button>
            {/if}
            <Button
              variant="ghost"
              size="sm"
              disabled={changes.locked}
              onclick={() => editProvider()}
            >
              Add provider
            </Button>
          </div>
        </div>

        {#if savedKeys && provider}
          <Callout tone={provider.hasApiKey ? 'blue' : 'amber'} compact class="sm:col-span-full">
            {#if provider.hasApiKey}
              Uses the saved API key from {provider.name} via {sandboxLabel} Credential Vault.
            {:else}
              <div class="flex flex-wrap items-center gap-2">
                <span class="mr-auto">
                  {provider.name} has no saved API key, so {sandboxLabel} cannot start this agent.
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={changes.locked}
                  onclick={() => editProvider(provider.id)}
                >
                  Add API key
                </Button>
              </div>
            {/if}
          </Callout>
        {/if}
        <!-- A name from before a switch stays visible, so it can be seen and removed. -->
        {#if !savedKeys || baseline.keyName}
          <label class="field sm:col-span-full">
            InstaBox key name
            <input
              type="text"
              autocomplete="off"
              spellcheck="false"
              aria-label="InstaBox key name"
              placeholder="Such as CALVIN_KEY"
              bind:value={input.keyName}
            />
            <span class="font-normal text-muted-foreground">
              {#if savedKeys}
                Only InstaBox uses this. {sandboxLabel} ignores it.
              {:else}
                The name of the key saved in InstaBox, such as CALVIN_KEY. Not the key itself.
                {#if provider}Allow it there for {providerHost(provider.baseUrl)}.{/if}
                {#if !connection.connected}Not needed for OpenSandbox.{/if}
              {/if}
            </span>
          </label>
        {/if}

        <label class="field sm:col-span-full">
          Instructions
          <textarea
            rows="4"
            maxlength="10000"
            aria-label="Instructions"
            placeholder="Such as “Fix bugs. Always add a test.”"
            bind:value={input.instructions}></textarea>
        </label>

        <label class="field">
          Time limit (minutes)
          <input
            type="number"
            inputmode="numeric"
            min="1"
            max="1440"
            aria-label="Time limit in minutes"
            bind:value={input.maxMinutes}
          />
        </label>

        <label class="field">
          Cost limit per session (USD)
          <input
            type="number"
            inputmode="decimal"
            min="0.01"
            max="1000"
            step="0.01"
            aria-label="Cost limit in US dollars"
            value={cost}
            oninput={(event) => setCost(event.currentTarget.value)}
          />
        </label>

        <fieldset class="field sm:col-span-full">
          <legend>Allowed projects</legend>
          {#if projects.length}
            <div class="grid gap-1.5 sm:grid-cols-2">
              {#each projects as project (project.id)}
                <label class="flex items-center gap-2 font-normal">
                  <input
                    type="checkbox"
                    checked={input.projectIds.includes(project.id)}
                    onchange={(event) => toggleProject(project.id, event.currentTarget.checked)}
                  />
                  <span class="truncate">{project.name}</span>
                  <span class="text-muted-foreground">{project.key}</span>
                </label>
              {/each}
            </div>
          {:else}
            <p class="font-normal text-muted-foreground">No projects you can access yet.</p>
          {/if}
          {#if restrictedProjects > 0}
            <p class="font-normal text-muted-foreground">
              {restrictedProjects} private {restrictedProjects === 1
                ? 'project is'
                : 'projects are'}
              kept allowed, but hidden from you.
            </p>
          {/if}
          {#if hiddenProjectCount > 0}
            <div class="flex flex-wrap items-center gap-2 font-normal text-muted-foreground">
              <span>
                {hiddenProjectCount} allowed {hiddenProjectCount === 1
                  ? 'project is'
                  : 'projects are'}
                no longer visible. Saving will be refused until they are removed.
              </span>
              <Button
                variant="outline"
                size="sm"
                onclick={() =>
                  (input.projectIds = input.projectIds.filter((id) =>
                    projects.some((project) => project.id === id)
                  ))}
              >
                Remove hidden projects
              </Button>
            </div>
          {/if}
        </fieldset>
      </div>
      {#if dirty && problem}
        <p class="px-[22px] pb-2 text-destructive" role="alert">{problem}</p>
      {/if}
      {#if outdated && !changes.locked}
        <div class="flex flex-wrap items-center gap-2 px-[22px] pb-2" role="alert">
          <span class="mr-auto">This agent changed elsewhere. Reload before saving.</span>
          <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
        </div>
      {/if}
      {#if changes.conflict}
        <p class="px-[22px] pb-2 text-destructive" role="alert">{changes.conflict}</p>
      {/if}
      <Feedback {changes} modal />
      <footer class="dialog-footer">
        <Button variant="outline" disabled={changes.pending} onclick={close}>Cancel</Button>
        <Button type="submit" disabled={!canSave}>
          {changes.pending ? 'Saving…' : profile ? 'Save agent' : 'Create agent'}
        </Button>
      </footer>
    </form>
  </Dialog.Content>
</Dialog.Root>

<style>
  .swatch {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: var(--swatch);
    box-shadow: 0 0 0 1px color-mix(in oklab, var(--swatch) 65%, var(--foreground));
  }
  .swatch.selected {
    outline: 2px solid var(--foreground);
    outline-offset: 2px;
  }
</style>
