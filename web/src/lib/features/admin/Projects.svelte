<script lang="ts">
  import TableScroll from './TableScroll.svelte';
  import { Plus, Search } from '@lucide/svelte';
  import { getAdminProjects } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import CreateProject from '$lib/features/projects/CreateProject.svelte';
  import Page from './Page.svelte';
  const session = useSession();
  const create = $derived(session.me.permissions.includes('project.create'));
  const manage = $derived(session.me.permissions.includes('project.manage'));
  let creating = $state(false);
  let search = $state('');
  const term = $derived(search.trim().toLowerCase());
</script>

<Page
  title="Projects"
  description="Projects you can access in this workspace."
  resource={['projects']}
  load={getAdminProjects}
>
  {#snippet actions()}
    <div class="field search-field">
      <Search aria-hidden="true" />
      <input
        type="search"
        aria-label="Find a project"
        placeholder="Find a project"
        bind:value={search}
      />
    </div>
    {#if create}
      <Button onclick={() => (creating = true)}><Plus />New project</Button>
    {/if}
  {/snippet}
  {#snippet children(data, changes)}
    {const matches = $derived(
      data.items.filter(({ project }) =>
        [project.key, project.name, project.lead.name].some((v) => v.toLowerCase().includes(term))
      )
    )}
    <div class="panel">
      {#if matches.length}
        <TableScroll label="Workspace projects">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Project</th><th scope="col">Lead</th><th scope="col">
                  Visibility
                </th><th scope="col" class="text-right">Issues</th>
                {#if manage}<th scope="col"><span class="sr-only">Actions</span></th>{/if}
              </tr>
            </thead>
            <tbody>
              {#each matches as { project, issueCount } (project.id)}
                <tr>
                  <td>
                    <a
                      class="flex items-center gap-2.5 font-medium hover:underline"
                      href={'/p/' + project.key + '/board'}
                    >
                      <span class="project-mark" style:--project={project.color} aria-hidden="true">
                        {project.key[0]}
                      </span>
                      <span>
                        {project.name}
                        <span class="ml-1.5 font-normal text-muted-foreground">
                          {project.key}
                        </span>
                      </span>
                    </a>
                  </td>
                  <td>
                    <div class="flex items-center gap-2">
                      <Avatar person={project.lead} />{project.lead.name}
                    </div>
                  </td>
                  <td class="text-muted-foreground capitalize">{project.visibility}</td>
                  <td class="text-right tabular-nums">
                    {issueCount}
                  </td>
                  {#if manage}<td class="text-right">
                      <Button variant="ghost" href={'/p/' + project.key + '/settings/general'}>
                        Settings
                      </Button>
                    </td>{/if}
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else if term}
        <p class="empty">No projects match your search.</p>
      {:else}
        <p class="empty">
          No visible projects yet.{create ? ' Create a project to get started.' : ''}
        </p>
      {/if}
    </div>
    {#if create}
      <Dialog.Root bind:open={creating}>
        {#if creating}
          <CreateProject
            created={async () => {
              creating = false;
              search = '';
              await changes.refresh();
            }}
          />
        {/if}
      </Dialog.Root>
    {/if}
  {/snippet}
</Page>
