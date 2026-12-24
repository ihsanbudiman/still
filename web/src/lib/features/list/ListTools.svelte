<script lang="ts">
  import { Code, Copy, Keyboard } from '@lucide/svelte';
  import type { IssueOptions } from '$lib/api/client';
  import { Button, restoreFocus } from '$lib/design-system';
  import ExportCsv from '../transfer/ExportCsv.svelte';
  import Popup from './Popup.svelte';
  import { choices, filterKeys, jql } from './filters';

  let {
    options,
    userId,
    params,
    exportIds,
    openShortcuts
  }: {
    options: IssueOptions;
    userId: string;
    params: URLSearchParams;
    exportIds?: string[];
    openShortcuts?: () => void;
  } = $props();

  const filtered = $derived(params.has('q') || filterKeys.some((key) => params.has(key)));
  const query = $derived(jql(options.project.key, params, choices(options, userId)));
  let anchor = $state<HTMLButtonElement>();
  let copyStatus = $state('');
  function close() {
    const previous = anchor;
    anchor = undefined;
    restoreFocus(previous);
  }
  async function copy() {
    try {
      await navigator.clipboard.writeText(query);
      copyStatus = 'Copied';
    } catch {
      copyStatus = 'Select the query and copy it manually.';
    }
  }
</script>

<div class="tools flex items-center ml-auto">
  <Button
    variant="ghost"
    size="sm"
    aria-label="JQL"
    title="JQL"
    aria-haspopup="dialog"
    onclick={(e) => {
      if (anchor) return close();
      copyStatus = '';
      if (e.currentTarget instanceof HTMLButtonElement) anchor = e.currentTarget;
    }}
  >
    <Code /><span class="label">JQL</span>
  </Button>
  {#if exportIds}
    <ExportCsv
      project={options.project}
      ids={exportIds}
      filters={filtered ? params.toString() : ''}
    />
  {/if}
  {#if openShortcuts}
    <Button
      variant="ghost"
      size="sm"
      aria-label="Shortcuts"
      title="Keyboard shortcuts"
      onclick={openShortcuts}
    >
      <Keyboard /><span class="shortcut">Shortcuts</span><kbd aria-hidden="true">?</kbd>
    </Button>
  {/if}
</div>
{#if anchor}
  <Popup {anchor} title="JQL" {close}>
    <div class="grid gap-2 p-2">
      <label class="field">
        These filters as a Jira query
        <textarea
          readonly
          value={query}
          rows={6}
          class="bg-muted p-2 rounded-md font-mono font-normal text-xs resize-y"
          onfocus={(e) => e.currentTarget.select()}></textarea>
      </label>
      <Button variant="outline" onclick={copy}><Copy />Copy JQL</Button>
      {#if copyStatus}<span role="status">{copyStatus}</span>{/if}
    </div>
  </Popup>
{/if}

<style>
  .tools :global(button) {
    color: inherit;
    font-size: inherit;
    font-weight: 400;
    height: 26px;
  }
  .tools :global(button:last-child) {
    margin-right: -8px;
  }
  @container (max-width:940px) {
    .label {
      display: none;
    }
  }
  @container (max-width:480px) {
    .tools :global(button) {
      padding-inline: 5px;
    }
    .tools :global(button:last-child) {
      margin-right: -5px;
    }
  }
  @container (max-width:375px) {
    .shortcut {
      display: none;
    }
  }
</style>
