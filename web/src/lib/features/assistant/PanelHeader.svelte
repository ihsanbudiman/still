<script lang="ts">
  import { ArrowLeft, History, SquarePen, X } from '@lucide/svelte';
  import { Button } from '$lib/design-system';

  let {
    issueKey,
    historyOpen,
    close,
    toggleHistory,
    startNew
  }: {
    /** The issue whose panel this one covers. */
    issueKey?: string;
    historyOpen: boolean;
    close: () => void;
    toggleHistory: () => void;
    startNew: () => void;
  } = $props();
</script>

<header class="header-row assistant-header">
  <Button
    class="mobile-back"
    variant="ghost"
    size="icon"
    aria-label="Back"
    title="Back"
    onclick={close}
  >
    <ArrowLeft />
  </Button>
  {#if issueKey}
    <a
      class="back"
      href={'/issue/' + encodeURIComponent(issueKey)}
      aria-label={'Back to issue ' + issueKey}
      title={'Back to issue ' + issueKey}
      onclick={(event) => {
        event.preventDefault();
        close();
      }}
    >
      <ArrowLeft /><span class="truncate">{issueKey}</span>
    </a>
    <span class="slash" aria-hidden="true">/</span>
  {/if}
  <span class="title">Assistant</span>
  <span class="grow"></span>
  <Button
    variant="ghost"
    size="icon"
    aria-label="New conversation"
    title="New conversation"
    onclick={startNew}
  >
    <SquarePen />
  </Button>
  <Button
    variant="ghost"
    size="icon"
    class="aria-pressed:bg-hover-strong aria-pressed:text-foreground"
    aria-label="History"
    title="History"
    aria-pressed={historyOpen}
    onclick={toggleHistory}
  >
    <History />
  </Button>
  <Button
    class="desktop-close"
    variant="ghost"
    size="icon"
    aria-label="Close"
    title="Close"
    onclick={close}
  >
    <X />
  </Button>
</header>

<style>
  .assistant-header {
    padding-left: var(--assistant-inset);
  }
  .title {
    font-weight: 500;
    line-height: 20px;
  }
  .back {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    margin-inline: -6px;
    padding-inline: 6px;
    border-radius: 6px;
    color: var(--muted-foreground);
    line-height: 20px;
  }
  .back:hover {
    background: var(--hover);
    color: var(--foreground);
  }
  .slash {
    color: var(--muted-foreground);
  }
  .assistant-header :global(svg) {
    display: block;
  }
  .assistant-header :global(.mobile-back) {
    display: none;
  }
  @media (max-width: 860px) {
    .assistant-header :global(.mobile-back) {
      display: inline-flex;
      /* The arrow, not its button, sits on the text edge. */
      margin-left: -7.5px;
    }
    .assistant-header :global(.desktop-close),
    .back > :global(svg) {
      display: none;
    }
  }
</style>
