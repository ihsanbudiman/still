<script lang="ts">
  import type { Snippet } from 'svelte';
  let {
    title,
    description,
    summary,
    actions,
    children
  }: {
    title: string;
    description: string;
    summary?: Snippet;
    actions?: Snippet;
    children: Snippet;
  } = $props();
</script>

<div class="admin-page grid gap-5 wrap-anywhere">
  <header class="flex flex-wrap items-end gap-3">
    <div class="grow basis-[280px]">
      <h1 class="text-xl leading-[1.45] font-semibold tracking-[-0.02em]">{title}</h1>
      <p class="mt-[3px] text-muted-foreground">
        {#if summary}{@render summary()}{:else}{description}{/if}
      </p>
    </div>
    {#if actions}
      <div class="flex flex-wrap items-center gap-3">{@render actions()}</div>
    {/if}
  </header>
  {@render children()}
</div>

<style>
  .admin-page {
    container-type: inline-size;
  }
  .admin-page :global(.panel) {
    background: var(--card);
    box-shadow: var(--raised);
    border-radius: 12px;
    overflow: clip;
  }
  .admin-page :global(p.empty),
  .admin-page :global(.panel.empty) {
    padding: 40px 16px;
    text-align: center;
    color: var(--muted-foreground);
  }
  .admin-page :global(.settings-fields) {
    display: grid;
    gap: 14px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    padding: 18px 18px 32px;
  }
  .admin-page :global(.dialog-footer) {
    padding: 11px 18px;
  }
  header > div:empty {
    display: none;
  }
  header :global(.field :is(input, select)) {
    height: 30px;
  }
  .admin-page :global(.search-field) {
    position: relative;
    display: flex;
    align-items: center;
    width: 190px;
  }
  .admin-page :global(.search-field input) {
    padding-inline-start: 29px;
  }
  .admin-page :global(.search-field svg) {
    position: absolute;
    left: 9px;
    width: 14px;
    color: var(--muted-foreground);
    pointer-events: none;
  }
  .admin-page :global(.settings-table) {
    width: 100%;
    text-align: left;
  }
  .admin-page :global(.settings-table thead th) {
    white-space: nowrap;
    padding: 0 var(--cell-pad, 18px);
    height: 34px;
    border-bottom: 1px solid var(--border);
    background: color-mix(in oklab, var(--card), var(--muted) 55%);
    color: var(--muted-foreground);
    font-size: 12px;
    font-weight: 500;
  }
  .admin-page :global(.settings-table tbody :is(td, th)) {
    height: 48px;
    padding: 6px var(--cell-pad, 18px);
  }
  .admin-page :global(.settings-table tbody tr + tr) {
    border-top: 1px solid color-mix(in oklab, var(--border) 68%, transparent);
  }
  .admin-page :global(.settings-table tbody tr:hover) {
    background: color-mix(in oklab, var(--card), var(--foreground) 1.8%);
  }
  @container (width < 700px) {
    .admin-page :global(.search-field) {
      width: 150px;
    }
  }

  @container (width < 500px) {
    .admin-page :global(.settings-fields) {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @media (pointer: coarse) {
    .admin-page :global([data-slot='button']) {
      min-height: 34px;
    }
  }
</style>
