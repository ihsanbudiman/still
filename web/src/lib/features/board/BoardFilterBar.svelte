<script lang="ts">
  import { Search, X } from '@lucide/svelte';
  import type { Snippet } from 'svelte';

  let {
    preset,
    faces,
    children,
    search,
    value,
    maxlength,
    backlog = false,
    input = $bindable()
  }: {
    preset: Snippet;
    faces: Snippet;
    children: Snippet;
    search: (query: string) => void;
    value: string;
    maxlength?: number;
    backlog?: boolean;
    input?: HTMLInputElement;
  } = $props();
  let width = $state(190);
</script>

<div class="controls">
  <span class="divider"></span>
  {@render preset()}
  <span class="space grow"></span>
  <div class="people" role="group" aria-label="Filter by person">
    {@render faces()}
  </div>
  <div class="filter-text" bind:clientWidth={width}>
    <Search class="loupe size-3.5" />
    <input
      bind:this={input}
      type={backlog ? 'search' : 'text'}
      data-backlog-filter={backlog || undefined}
      {maxlength}
      {value}
      placeholder={width < 170 ? 'Filter' : 'Filter by text or name'}
      aria-label={backlog ? 'Search backlog' : 'Filter by text or name'}
      oninput={(event) => search(event.currentTarget.value)}
      onkeydown={(event) => {
        if (event.key === 'Escape' && !event.isComposing && !(backlog && value)) {
          event.preventDefault();
          event.currentTarget.blur();
        }
      }}
    />
    {#if value}
      <button
        aria-label="Clear text filter"
        onclick={() => {
          search('');
          input?.focus();
        }}
      >
        <X class="size-3.5" />
      </button>
    {/if}
  </div>

  {@render children()}
</div>

<style>
  .controls {
    display: contents;
  }
  input::-webkit-search-cancel-button {
    display: none;
  }
  .divider {
    flex: none;
    width: 1px;
    height: 18px;
    background: var(--border);
  }
  .people {
    display: flex;
    align-items: center;
    flex: none;
    padding-left: 2px;
  }
  .people :global(.face),
  .people :global(.more-people) {
    position: relative;
    display: grid;
    place-items: center;
    margin-left: -2px;
  }
  .people :global(.face) {
    border-radius: 50%;
    transition: transform 0.12s;
  }
  .people :global(.face .avatar) {
    outline: 2px solid var(--background);
  }
  .people :global(.face[aria-pressed='true'] .avatar) {
    outline: 2px solid var(--accent-foreground);
  }
  .people :global(.face:hover) {
    transform: translateY(-2px);
    z-index: 2;
  }
  .people :global(button:focus-visible) {
    z-index: 3;
  }
  .people :global([aria-pressed='true']) {
    z-index: 1;
  }
  .people :global(.more-people) {
    height: 26px;
    min-width: 26px;
    padding: 0 5px;
    border-radius: 13px;
    box-shadow: 0 0 0 2px var(--background);
    background: var(--muted);
    color: var(--muted-foreground);
    font-size: 11px;
    font-weight: 500;
  }
  .people :global(.more-people:hover) {
    color: var(--foreground);
    z-index: 2;
  }
  .people :global(.more-people.has) {
    background: var(--accent);
    color: var(--accent-foreground);
  }
  .people :global(.more-people:has(span:not(.sr-only)) svg) {
    display: none;
  }
  .filter-text {
    position: relative;
    min-width: 0;
    width: 190px;
    transition: width 0.18s;
    color: var(--muted-foreground);
  }
  .filter-text:focus-within {
    width: 250px;
  }
  .filter-text :global(.loupe) {
    position: absolute;
    top: 8px;
    left: 9px;
    pointer-events: none;
  }
  input {
    width: 100%;
    height: 30px;
    padding: 0 11px 0 29px;
    border-radius: 7px;
    background: var(--card);
    color: var(--foreground);
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
    transition: box-shadow 0.12s;
  }
  input:focus {
    outline: 0;
    box-shadow: var(--focus-ring-input);
  }
  input:not(:placeholder-shown) {
    padding-right: 30px;
  }
  .filter-text button {
    position: absolute;
    right: 3px;
    top: 3px;
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 6px;
  }
  .filter-text button:hover {
    background: var(--hover-strong);
  }
  @container (max-width:1120px) {
    .people {
      padding: 0;
    }
    .people :global(.face),
    .people :global(.extra) {
      display: none;
    }
    .people :global(.more-people) {
      height: 30px;
      min-width: 32px;
      margin: 0;
      border-radius: 8px;
      background: none;
      box-shadow: none;
    }
    .people :global(.more-people:has(span:not(.sr-only)) svg) {
      display: block;
    }
  }
  @container (max-width:1000px) {
    .controls :global(.toolbar-action) {
      width: 30px;
      padding: 0;
    }
    .controls :global(.action-label) {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
  @container (min-width:561px) and (max-width:900px) {
    .filter-text:not(:focus-within) {
      width: 32px;
      flex: none;
      border-radius: 8px;
    }
    .filter-text:not(:focus-within) input {
      padding: 0;
      color: transparent;
      box-shadow: none;
      background: none;
      cursor: pointer;
    }
    .filter-text:not(:focus-within) input::placeholder {
      color: transparent;
    }
    .filter-text:not(:focus-within) button {
      display: none;
    }
    .filter-text:not(:focus-within):hover {
      background: var(--hover);
    }
    .filter-text:not(:focus-within):has(input:not(:placeholder-shown)) {
      background: var(--accent);
      color: var(--accent-foreground);
    }
    .filter-text:focus-within {
      position: absolute;
      inset: 0;
      width: auto;
      padding: 8px 12px;
      background: var(--background);
      z-index: 5;
      transition: none;
    }
    .filter-text:focus-within :global(.loupe) {
      left: 21px;
      top: 16px;
    }
    .filter-text:focus-within button {
      right: 16px;
      top: 11px;
    }
  }
  @container (max-width:560px) {
    .divider,
    .space {
      display: none;
    }
    .filter-text,
    .filter-text:focus-within {
      flex: 1;
      width: auto;
    }
  }
  @container (width < 390px) {
    .controls :global(.preset-label) {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
</style>
