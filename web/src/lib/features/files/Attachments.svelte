<script lang="ts">
  import type { IssueOptions } from '$lib/api/client';
  import type { AttachmentTarget } from './transport';
  import FilePanel from './FilePanel.svelte';

  let {
    options,
    target,
    refresh
  }: {
    options: IssueOptions;
    target: AttachmentTarget;
    refresh: () => Promise<void>;
  } = $props();
</script>

<!-- A page switch must not carry a selected file, confirmation or retry key to its new parent. -->
{#key options.project.id + ':' + target.kind + ':' + target.id}
  <FilePanel projectId={options.project.id} {target} {refresh} />
{/key}
