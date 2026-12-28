<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { GitBranch, GitMerge, GitPullRequest, GitPullRequestDraft } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Button, Select, Switch } from '$lib/design-system';
  import Feedback from './Feedback.svelte';
  import {
    GITHUB_RULE_LABELS,
    githubRuleFor,
    githubRules,
    githubRulesEqual,
    githubRulesInput,
    githubRulesProblem,
    setGithubRuleColumn,
    setGithubRuleEnabled,
    type GithubRule,
    type GithubRuleEvent,
    type ProjectGithub
  } from './github';
  import type { Changes } from './changes.svelte';

  const RULE_ICONS = {
    branch_created: GitBranch,
    pull_opened: GitPullRequest,
    pull_merged: GitMerge,
    pull_closed: GitPullRequestDraft
  };

  let {
    settings,
    changes,
    current,
    projectKey
  }: {
    settings: ProjectGithub;
    changes: Changes;
    current: boolean;
    projectKey: string;
  } = $props();

  const initial = untrack(() => settings);
  let baseline = $state.raw(initial);
  let expectedVersion = $state(initial.version);
  let rules = $state<GithubRule[]>(githubRules(initial.rules));
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  const columnOptions = $derived(
    settings.columns.map((column) => ({ value: column.id, label: column.name }))
  );
  const dirty = $derived(!githubRulesEqual(rules, baseline.rules));
  const problem = $derived(githubRulesProblem(rules, settings.columns));
  const valid = $derived(!problem);
  const changed = $derived(dirty && valid);
  const outdated = $derived(!changes.pending && settings.version > expectedVersion);
  const locked = $derived(outdated || changes.locked || changes.resetting);

  function adopt(next: ProjectGithub) {
    baseline = next;
    expectedVersion = next.version;
    rules = githubRules(next.rules);
  }

  $effect(() => {
    const next = settings;
    if (next.version < expectedVersion) return;
    // Deleting a status clears its rule without changing the version.
    if (next.version === expectedVersion && githubRulesEqual(next.rules, baseline.rules)) return;
    if (changes.pending || changes.retry || changes.resetting) return;
    if (!dirty) untrack(() => adopt(next));
  });

  function updateColumn(event: GithubRuleEvent, columnId: string) {
    rules = setGithubRuleColumn(rules, event, columnId);
  }

  function updateEnabled(event: GithubRuleEvent, enabled: boolean) {
    rules = setGithubRuleEnabled(rules, event, enabled);
  }

  async function flush() {
    if (!changed || outdated || changes.locked || !current || !valid) return;
    const input = githubRulesInput(rules, settings.columns, expectedVersion);
    const key = JSON.stringify(input);
    attempted = key;
    await changes.save(
      (token) =>
        request<ProjectGithub>('/api/v1/projects/{key}/github/rules', {
          method: 'PUT',
          path: { key: projectKey },
          data: input,
          retryKey: token
        }),
      'GitHub rules saved.',
      {
        success(result) {
          attempted = '';
          adopt(result as ProjectGithub);
        }
      }
    );
  }

  beforeNavigate(() => void flush());

  $effect(() => {
    const key = changed
      ? JSON.stringify(githubRulesInput(rules, settings.columns, expectedVersion))
      : '';
    const ready =
      changed && current && !outdated && !changes.pending && !changes.retry && !changes.resetting;
    const failed = !!changes.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (key === attempted || changes.retry)) return;
    timer = setTimeout(() => void flush(), 350);
    return () => clearTimeout(timer);
  });

  onDestroy(() => clearTimeout(timer));
</script>

<section class="panel" aria-labelledby="project-github-rules-title">
  <header class="card-head">
    <h2 id="project-github-rules-title">Move issues automatically</h2>
    <p>When this happens on GitHub, change the issue status.</p>
  </header>
  <fieldset class="plain" disabled={locked}>
    {#each rules as rule (rule.event)}
      {const label = $derived(GITHUB_RULE_LABELS[rule.event])}
      {const Icon = $derived(RULE_ICONS[rule.event])}
      <div class="rule-row">
        <span class="rule-icon"><Icon aria-hidden="true" /></span>
        <div class="min-w-0 grow">
          <p class="font-medium">{label}</p>
        </div>
        <div class="rule-controls">
          <Select
            variant="compact"
            class="w-[170px] max-w-full"
            label={`Status for ${label}`}
            options={columnOptions}
            bind:value={
              () => githubRuleFor(rules, rule.event).columnId ?? '',
              (value) => updateColumn(rule.event, value)
            }
            placeholder="Choose a status"
            unavailableLabel="Unavailable"
            disabled={locked}
          />
          <Switch
            aria-label={label}
            aria-describedby={!rule.columnId ? `rule-hint-${rule.event}` : undefined}
            bind:checked={() => rule.enabled, (enabled) => updateEnabled(rule.event, enabled)}
            disabled={locked || !rule.columnId}
          />
        </div>
        {#if !rule.columnId}
          <span id={`rule-hint-${rule.event}`} class="sr-only">
            Choose a status before turning this rule on.
          </span>
        {/if}
      </div>
    {/each}
  </fieldset>
  <ul class="rule-notes">
    <li>Rules never move an issue backwards, except the closed-without-merging rule.</li>
    <li>Forks never move issues.</li>
    <li>Moves are recorded under the name of the person who last saved the rules.</li>
  </ul>
  {#if dirty && problem && !changes.error}
    <p role="alert" class="px-[18px] pb-3 text-destructive">{problem}</p>
  {/if}
  <Feedback {changes} />
  {#if outdated && !changes.locked}
    <div class="card-foot flex-wrap" role="alert">
      <span class="mr-auto">GitHub rules changed elsewhere. Reload before editing.</span>
      <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
    </div>
  {:else if changes.pending}
    <div class="card-foot" role="status">Saving…</div>
  {/if}
</section>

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
  .plain {
    border: 0;
    margin: 0;
    min-width: 0;
    padding: 0;
  }
  .rule-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    padding: 11px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .rule-icon {
    display: grid;
    place-items: center;
    color: var(--muted-foreground);
  }
  .rule-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
  }
  .rule-notes {
    display: grid;
    gap: 4px;
    padding: 12px 18px 14px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
  .card-foot {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
</style>
