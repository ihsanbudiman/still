<script lang="ts">
  import { untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { Folder, GitBranch } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';
  import GithubIcon from './GithubIcon.svelte';
  import {
    characters,
    draftProblem,
    edited,
    folderLabel,
    INSTRUCTIONS_LIMIT,
    NOTES_LIMIT,
    remaining,
    REPOSITORY_LIMIT,
    updateInput,
    type ProjectAgentSettings
  } from './project-agents';

  let {
    settings,
    changes,
    current,
    projectKey
  }: {
    settings: ProjectAgentSettings;
    changes: Changes;
    current: boolean;
    projectKey: string;
  } = $props();

  const session = useSession();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const writable = $derived(session.me.permissions.includes('issue.write'));

  // A saved result can be newer than the last read, until the next read arrives.
  let result = $state.raw<ProjectAgentSettings>();
  const latest = $derived(result && result.version > settings.version ? result : settings);
  const repositories = $derived(latest.repositories);
  const available = $derived(repositories.filter((repo) => repo.available).length);

  let version = $state(untrack(() => settings.version));
  let saved = $state(untrack(() => settings.instructions));
  let instructions = $state(untrack(() => settings.instructions));
  let notes = $state<Record<string, string>>({});

  const draft = $derived({ instructions, notes });
  const dirty = $derived(writable && edited(draft, saved, repositories));
  const problem = $derived(draftProblem(draft, repositories));
  const outdated = $derived(dirty && !changes.pending && latest.version > version);
  const left = $derived(remaining(instructions, INSTRUCTIONS_LIMIT));
  const uid = $props.id();

  function adopt() {
    version = latest.version;
    saved = instructions = latest.instructions;
    notes = {};
    changes.clear();
  }

  // Someone else's change replaces the form only while there is nothing to lose.
  $effect(() => {
    if (latest.version > version && !dirty && !changes.locked) untrack(adopt);
  });

  function keepMine() {
    if (instructions.trim() === saved) instructions = latest.instructions;
    version = latest.version;
    saved = latest.instructions;
    changes.clear();
  }

  async function save() {
    if (!dirty || problem || outdated || changes.locked || !current) return;
    const sent = $state.snapshot(draft);
    const data = updateInput(sent, latest, version);
    await changes.save(
      (retryKey) =>
        request<ProjectAgentSettings>('/api/v1/projects/{key}/agents', {
          method: 'PUT',
          path: { key: projectKey },
          data,
          retryKey
        }),
      'Agent instructions saved.',
      {
        keepDraft: true,
        success(value) {
          const next = value as ProjectAgentSettings;
          result = next;
          version = next.version;
          saved = next.instructions;
          // Keep what was typed while saving.
          if (instructions === sent.instructions) instructions = next.instructions;
          for (const [id, text] of Object.entries(sent.notes)) {
            if (notes[id] === text) delete notes[id];
          }
        }
      }
    );
  }

  beforeNavigate(({ cancel, willUnload }) => {
    if (!dirty) return;
    // The browser asks by itself when the page is closed.
    if (willUnload || !confirm('Leave without saving your changes to the agent instructions?'))
      cancel();
  });
</script>

<form
  class="grid gap-5"
  aria-label="Agent instructions"
  onsubmit={(event) => {
    event.preventDefault();
    void save();
  }}
>
  {#if !writable}
    <p class="text-muted-foreground">
      You can read these settings. Project members and administrators can edit them.
    </p>
  {/if}

  <section class="panel" aria-labelledby={`${uid}-instructions`}>
    <header class="card-head">
      <h2 id={`${uid}-instructions`}>Project instructions</h2>
      <p id={`${uid}-instructions-help`}>
        Every agent gets these with the issue. Do not put passwords or keys here.
      </p>
    </header>
    <div class="card-body field">
      {#if writable}
        <textarea
          rows="12"
          aria-label="Project instructions"
          aria-describedby={`${uid}-instructions-help`}
          aria-invalid={characters(instructions.trim()) > INSTRUCTIONS_LIMIT}
          placeholder={`Describe the architecture, how to run the tests and how the repositories work together. Such as:

The web app calls the API over HTTP. Change both when an endpoint changes.
Run “make check” before you finish.
Never edit generated files by hand.`}
          bind:value={instructions}></textarea>
        {#if left}
          <p class="text-xs font-normal text-muted-foreground" role="status">{left}</p>
        {/if}
      {:else if latest.instructions}
        <p class="saved">{latest.instructions}</p>
      {:else}
        <p class="font-normal text-muted-foreground">No project instructions yet.</p>
      {/if}
    </div>
  </section>

  <section class="panel" aria-labelledby={`${uid}-repositories`}>
    <header class="card-head">
      <h2 id={`${uid}-repositories`}>Repositories</h2>
      <p>
        {#if available > 1}
          Agents get all of these at once, each in its own folder. Tell them what each one is for.
        {:else}
          The code that agents work on, and what it is for.
        {/if}
      </p>
    </header>
    {#if !latest.githubConnected}
      <div class="connection-row">
        <span class="ds-icon-tile"><GithubIcon /></span>
        <div class="min-w-0 grow">
          <p class="font-medium">GitHub is not connected</p>
          <p class="text-muted-foreground">
            Agents need it to read the code. An admin connects it once for the workspace.
          </p>
        </div>
        {#if admin}<Button href="/admin/github">Open Admin</Button>{/if}
      </div>
    {:else if !repositories.length}
      <div class="connection-row">
        <span class="ds-icon-tile"><GitBranch /></span>
        <div class="min-w-0 grow">
          <p class="font-medium">No repositories are linked</p>
          <p class="text-muted-foreground">
            Agents can start once an admin links a repository to this project.
          </p>
        </div>
        {#if admin}<Button href="/admin/github">Manage repositories</Button>{/if}
      </div>
    {:else}
      {#if available > REPOSITORY_LIMIT}
        <p class="limit" role="note">
          This project has {available} repositories, and agents can work with at most {REPOSITORY_LIMIT}.
          They cannot start until an admin unlinks some.
        </p>
      {/if}
      <ul class="repo-list">
        {#each repositories as repo (repo.id)}
          {const folder = $derived(folderLabel(repo))}
          {const value = $derived(notes[repo.id] ?? repo.notes)}
          {const short = $derived(remaining(value, NOTES_LIMIT))}
          <li class="repo-row">
            <div class="repo-title">
              <GitBranch aria-hidden="true" />
              <div class="min-w-0 grow">
                <p class="font-medium">{repo.fullName}</p>
                <p class="text-muted-foreground">Base branch <code>{repo.baseBranch}</code></p>
                {#if !repo.available}
                  <p class="text-muted-foreground">
                    GitHub gives no access to it at the moment, so agents work without it.
                  </p>
                {/if}
              </div>
              {#if !repo.available}
                <Badge variant="tinted" tone="amber" dot>Unavailable</Badge>
              {:else}
                <Badge>
                  <Folder aria-hidden="true" />
                  <span class="sr-only">Folder for agents:</span>{folder}
                </Badge>
              {/if}
            </div>
            {#if writable}
              <label class="field">
                What this repo is for
                <input
                  autocomplete="off"
                  aria-label={`What ${repo.fullName} is for`}
                  placeholder="Such as “The public API, in Go”"
                  bind:value={() => value, (next) => (notes[repo.id] = next)}
                />
                {#if short}
                  <span class="text-xs font-normal text-muted-foreground" role="status">
                    {short}
                  </span>
                {/if}
              </label>
            {:else if repo.notes}
              <p>{repo.notes}</p>
            {:else}
              <p class="text-muted-foreground">No description yet.</p>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  {#if writable}
    <div class="save-bar">
      {#if outdated}
        <p role="alert" class="mr-auto">
          Someone else changed these settings while you were editing. Your text is still here, but
          not saved.
        </p>
        <Button variant="outline" disabled={!current} onclick={adopt}>Load latest</Button>
        <Button variant="outline" disabled={!current} onclick={keepMine}>Keep my changes</Button>
      {:else}
        <Feedback {changes} />
        {#if problem}
          <p class="text-destructive" role="alert">{problem}</p>
        {:else if changes.pending}
          <p class="text-muted-foreground" role="status">Saving…</p>
        {:else if dirty}
          <p class="text-muted-foreground" role="status">Unsaved changes</p>
        {/if}
      {/if}
      <Button
        type="submit"
        disabled={!dirty || !!problem || outdated || changes.locked || !current}
      >
        Save
      </Button>
    </div>
  {/if}
</form>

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
  .card-body {
    padding: 0 18px 18px;
  }
  .card-body textarea {
    line-height: 1.55;
  }
  .saved {
    font-weight: 400;
    color: var(--foreground);
    line-height: 1.55;
    white-space: pre-wrap;
  }
  .connection-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
    padding: 16px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .limit {
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--amber);
  }
  .repo-row {
    display: grid;
    gap: 10px;
    padding: 14px 18px 16px;
    border-top: 1px solid var(--border-subtle);
  }
  .repo-title {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }
  .repo-title > :global(.ds-badge) {
    flex: none;
    max-width: 45%;
  }
  .repo-title > :global(svg) {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .save-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: end;
    gap: 10px;
  }
</style>
