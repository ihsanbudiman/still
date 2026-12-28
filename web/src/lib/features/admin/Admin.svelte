<script lang="ts">
  import Workspace from './Workspace.svelte';
  import People from './People.svelte';
  import Roles from './Roles.svelte';
  import Projects from './Projects.svelte';
  import Fields from './Fields.svelte';
  import Audit from './Audit.svelte';
  import Ai from './Ai.svelte';
  import Tokens from './Tokens.svelte';
  import Github from './Github.svelte';
  import Agents from './Agents.svelte';
  let {
    section
  }: {
    section:
      | 'general'
      | 'people'
      | 'roles'
      | 'projects'
      | 'fields'
      | 'security'
      | 'audit'
      | 'operations'
      | 'ai'
      | 'tokens'
      | 'github'
      | 'agents';
  } = $props();
</script>

{#if section === 'general' || section === 'security'}
  <Workspace security={section === 'security'} />
{:else if section === 'people'}
  <People />
{:else if section === 'roles'}
  <Roles />
{:else if section === 'projects'}
  <Projects />
{:else if section === 'fields'}
  <Fields />
{:else if section === 'ai'}
  <Ai />
{:else if section === 'tokens'}
  <Tokens />
{:else if section === 'github'}
  <Github />
{:else if section === 'agents'}
  <Agents />
{:else}
  <Audit />
{/if}
