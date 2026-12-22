<script lang="ts">
  import { setProjectGrant, type ProjectSettings, type ProjectGrant } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import type { Changes } from './changes.svelte';
  import { requiredGrant, personLabels } from './project';
  import Feedback from './Feedback.svelte';
  let { settings, changes }: { settings: ProjectSettings; changes: Changes } = $props();

  const session = useSession();
  const actor = $derived(session.me.user.id);
  const project = $derived(settings.project);
  let search = $state('');
  const label = $derived(personLabels(settings.people.map((g) => g.person)));
  const people = $derived(
    settings.people.filter((g) =>
      label(g.person).toLowerCase().includes(search.trim().toLowerCase())
    )
  );
  function change(grant: ProjectGrant) {
    const userId = grant.person.id;
    if (changes.locked || requiredGrant(project, userId, actor)) return;
    const target = project.key;
    const input = { expectedRevision: project.revision, userId, granted: !grant.granted };
    void changes.save(
      (key) => setProjectGrant(target, input, key),
      (grant.granted ? 'Removed explicit access for ' : 'Granted explicit access to ') +
        label(grant.person) +
        '.'
    );
  }
</script>

<div class="panel">
  <div class="flex flex-wrap items-center gap-4 p-4">
    <div class="grow basis-72">
      <h2 class="font-medium">
        {project.name} · <span class="capitalize">{project.visibility}</span>
      </h2>
      <p class="mt-1 text-muted-foreground">
        {project.visibility === 'private'
          ? 'Only people with explicit grants can open this project. You and the lead must keep access.'
          : 'Everyone in the workspace has access. Explicit grants also apply if this project becomes private.'}
      </p>
    </div>
    <div class="field">
      <input
        type="search"
        aria-label="Find a person"
        placeholder="Find a person"
        bind:value={search}
      />
    </div>
  </div>
  <Feedback {changes} />
  {#if people.length}
    <table class="settings-table responsive">
      <thead>
        <tr>
          <th scope="col">Person</th><th scope="col">Role</th><th scope="col">Access</th><th
            scope="col"
          >
            <span class="sr-only">Actions</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {#each people as grant (grant.person.id)}
          {const id = $derived(grant.person.id)}
          <tr>
            <td>
              <div class="flex items-center gap-2">
                <Avatar person={grant.person} size={26} />
                <div>
                  <span class="font-medium">{label(grant.person)}</span>
                  {#if actor === id}<span class="text-muted-foreground"> (you)</span>{/if}
                  {#if project.lead.id === id}<span class="block text-xs text-muted-foreground">
                      Project lead
                    </span>{/if}
                </div>
              </div>
            </td>
            <td class="capitalize">{grant.role}</td>
            <td>
              {grant.granted
                ? 'Explicit'
                : project.visibility === 'private'
                  ? 'No access'
                  : 'Workspace'}
            </td>
            <td class="text-right">
              {#if requiredGrant(project, id, actor)}
                <span class="text-xs text-muted-foreground">Required</span>
              {:else}
                <Button
                  disabled={changes.locked}
                  variant={grant.granted ? 'ghost' : 'outline'}
                  onclick={() => change(grant)}
                >
                  {grant.granted ? 'Remove access' : 'Grant access'}
                </Button>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else}
    <p class="empty">No people match your search.</p>
  {/if}
</div>
