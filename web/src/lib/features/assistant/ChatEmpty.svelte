<script lang="ts">
  let {
    context,
    suggestions,
    disabled = false,
    choose
  }: {
    /** What the answers will be about, such as "issue". */
    context?: string;
    suggestions: string[];
    disabled?: boolean;
    choose: (text: string) => void;
  } = $props();
</script>

<div class="empty">
  <h3>Ask about your work</h3>
  <p>
    {#if context}
      Use the current {context} as context, or start with a suggestion.
    {:else}
      Start with a suggestion or ask anything about Still.
    {/if}
  </p>
  {#if suggestions.length}
    <div class="suggestions" role="group" aria-label="Suggestions">
      {#each suggestions as suggestion (suggestion)}
        <button type="button" {disabled} onclick={() => choose(suggestion)}>{suggestion}</button>
      {/each}
    </div>
  {/if}
</div>

<style>
  /* Sits on the composer, where the next action is. */
  .empty {
    margin-top: auto;
  }
  h3 {
    font-size: 14px;
    font-weight: 600;
    line-height: 20px;
  }
  p {
    margin-top: 2px;
    color: var(--muted-foreground);
    line-height: 20px;
  }
  .suggestions {
    display: grid;
    margin-top: 12px;
    border-top: 1px solid var(--border-subtle);
  }
  button {
    display: flex;
    align-items: center;
    height: 34px;
    margin-inline: -8px;
    padding-inline: 8px;
    border-radius: 7px;
    color: var(--secondary-foreground);
    font-weight: 500;
  }
  .suggestions > button:first-child {
    margin-top: 4px;
  }
  button:hover:enabled {
    background: var(--hover);
    color: var(--foreground);
  }
  button:disabled {
    opacity: 0.45;
  }
</style>
