<script lang="ts">
  import { tick } from 'svelte';
  import { Trash2 } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import { relativeTime } from '$lib/relative-time';
  import type { Conversation } from './types';

  let {
    item,
    confirming,
    pending,
    open,
    confirm,
    cancel,
    remove
  }: {
    item: Conversation;
    confirming: boolean;
    pending: boolean;
    open: () => void;
    confirm: () => void;
    cancel: () => void;
    remove: () => void;
  } = $props();

  const title = $derived(item.title || 'Untitled conversation');
  let cancelButton = $state<HTMLButtonElement | null>(null);

  async function ask() {
    confirm();
    await tick();
    cancelButton?.focus();
  }
</script>

<li class={['row', { confirming }]}>
  {#if confirming}
    <div class="confirm" role="group" aria-label={'Delete conversation ' + title}>
      <p>Delete “{title}”?</p>
      <Button
        variant="outline"
        size="sm"
        bind:ref={cancelButton}
        disabled={pending}
        onclick={cancel}
      >
        Cancel
      </Button>
      <Button variant="destructive" size="sm" disabled={pending} onclick={remove}>
        {pending ? 'Deleting…' : 'Delete'}
      </Button>
    </div>
  {:else}
    <button type="button" class="open" onclick={open}>
      <span class="truncate">{title}</span>
      <time datetime={item.updatedAt}>{relativeTime(item.updatedAt)}</time>
    </button>
    <Button
      class="delete"
      variant="ghost"
      size="icon-sm"
      aria-label={'Delete conversation ' + title}
      title="Delete conversation"
      onclick={() => void ask()}
    >
      <Trash2 />
    </Button>
  {/if}
</li>

<style>
  .row {
    display: flex;
    align-items: center;
    margin-inline: -8px;
    padding-right: 2px;
    border-radius: 7px;
  }
  .row:not(.confirming):hover {
    background: var(--hover);
  }
  .open {
    display: flex;
    flex: 1;
    align-items: center;
    gap: 12px;
    height: 34px;
    padding-inline: 8px 6px;
    border-radius: 7px;
    line-height: 18px;
  }
  .open > span {
    flex: 1;
  }
  time {
    flex: none;
    color: var(--muted-foreground);
    font-size: 11.5px;
  }
  .row :global(.delete) {
    color: var(--muted-foreground);
  }
  .row :global(.delete svg) {
    width: 14px;
    height: 14px;
  }
  .confirm {
    display: flex;
    flex: 1;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 4px 6px 4px 8px;
  }
  .confirm p {
    flex: 1 1 180px;
    font-weight: 500;
    line-height: 18px;
    overflow-wrap: anywhere;
  }
</style>
