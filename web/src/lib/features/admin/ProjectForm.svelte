<script lang="ts">
  import { untrack } from 'svelte';
  import { updateProjectSettings, type ProjectSettings } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { eligibleLead, personLabels } from './project';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';

  let { settings, changes }: { settings: ProjectSettings; changes: Changes } = $props();
  const initial = untrack(() => settings.project);
  const expectedRevision = initial.revision;
  let name = $state(initial.name);
  let color = $state(initial.color);
  let leadId = $state(initial.lead.id);
  let visibility = $state(initial.visibility);

  const label = $derived(personLabels(settings.people.map((g) => g.person)));
  const leads = $derived(settings.people.filter((grant) => eligibleLead(initial, grant)));
  const outdated = $derived(settings.project.revision !== expectedRevision);
  const changed = $derived(
    !!name.trim() &&
      leads.some((g) => g.person.id === leadId) &&
      (name.trim() !== initial.name ||
        color.toLowerCase() !== initial.color.toLowerCase() ||
        leadId !== initial.lead.id ||
        visibility !== initial.visibility)
  );
  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (changes.locked || !changed || outdated) return;
    const input = { expectedRevision, name: name.trim(), color, leadId, visibility };
    void changes.save(
      (key) => updateProjectSettings(initial.key, input, key),
      'Project settings saved.',
      { resetForm: true }
    );
  }
</script>

<form class="panel" onsubmit={submit}>
  <fieldset disabled={changes.locked || outdated}>
    <div class="settings-fields">
      <label class="field">
        Project name<input required maxlength="100" autocomplete="off" bind:value={name} />
      </label>
      <label class="field">
        Project key<input readonly value={initial.key} aria-describedby="key-help" />
      </label>
      <label class="field">
        Lead
        <select required bind:value={leadId}>
          {#each leads as grant (grant.person.id)}
            <option value={grant.person.id}>{label(grant.person)}</option>
          {/each}
        </select>
      </label>
      <div class="field">
        <label for="project-color">Color</label>
        <div class="flex items-center gap-3">
          <input
            id="project-color"
            type="color"
            class="max-w-16 cursor-pointer"
            bind:value={color}
          />
          <span class="font-mono text-xs font-normal uppercase">{color}</span>
        </div>
      </div>
      <label class="field">
        Visibility
        <select bind:value={visibility} aria-describedby="visibility-help">
          <option value="workspace">Workspace</option>
          <option value="private">Private</option>
        </select>
      </label>
    </div>
    <div class="grid gap-2 px-5 pb-5 text-muted-foreground">
      <p id="visibility-help">
        {#if visibility === 'workspace'}
          All active workspace members can open this project.
          {#if initial.visibility === 'private'}Saving will make it visible to everyone in the
            workspace.{/if}
        {:else if initial.visibility === 'workspace'}
          Only you, the lead and people with explicit grants will keep access.
        {:else}
          Only people with explicit grants can open this project.
        {/if}
        <a href={'/p/' + initial.key + '/settings/access'} class="underline underline-offset-2">
          Manage access
        </a>
      </p>
      <p id="key-help">
        The key stays fixed so issue links keep working. Leads need access and get no extra
        permissions.
      </p>
    </div>
  </fieldset>
  <Feedback {changes} />
  <footer class="dialog-footer flex-wrap">
    {#if outdated && !changes.locked}
      <span role="alert" class="mr-auto">Project changed elsewhere. Reload before editing.</span>
      <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
    {:else}
      <Button type="submit" disabled={changes.locked || !changed}>
        {changes.pending ? 'Saving…' : 'Save changes'}
      </Button>
    {/if}
  </footer>
</form>
