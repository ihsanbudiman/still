<script lang="ts">
  import type { SvelteSet } from 'svelte/reactivity';
  import {
    SHORTENED_LIMIT,
    shortenedText,
    type ActionChanges,
    type ChangeRow
  } from './action-card';
  import { valueText, type ChangeValue as Value } from './change-values';
  import { shortenedDiff, textDiff } from './text-diff';
  import ChangeValue from './ChangeValue.svelte';

  let {
    changes,
    shown,
    references = false
  }: {
    changes: ActionChanges;
    /** Keys of the long values that were opened. A high-impact approval needs all of them. */
    shown: SvelteSet<string>;
    references?: boolean;
  } = $props();

  const rows = $derived(changes.rows.map((row) => ({ row, ...layout(row) })));

  const isBlock = (value?: Value) =>
    !!value && value.kind !== 'none' && /\n|[\s\S]{72}/.test(valueText(value));

  function layout(row: ChangeRow) {
    const block = isBlock(row.before) || isBlock(row.after);
    const parts =
      block && row.before?.kind === 'text' && row.after?.kind === 'text'
        ? textDiff(row.before.text, row.after.text)
        : undefined;
    // Nothing to compare with: the new text alone says everything.
    const added = !!row.after && (!row.before || row.before.kind === 'none');
    return { block, parts, added };
  }

  function toggle(row: ChangeRow, open: boolean) {
    for (const key of row.long) {
      if (open) shown.add(key);
      else shown.delete(key);
    }
  }
</script>

{#snippet content(value: Value, open: boolean)}
  {const text = $derived(valueText(value))}
  {#if open || text.length <= SHORTENED_LIMIT}<ChangeValue {value} />
  {:else}<span class="pre">{shortenedText(text)}…</span>{/if}
{/snippet}

{#if changes.removal}<p class="caption">Will be removed</p>{/if}
{#if rows.length}
  <ul class="changes" aria-label="Changes">
    {#each rows as { row, block, parts, added }, index (index)}
      {const open = $derived(row.long.every((key) => shown.has(key)))}
      <li class={{ block }}>
        <span class="label">{row.label}</span>
        <div class="value">
          {#if parts}
            <p class="text">
              {#each open ? parts : shortenedDiff(parts, SHORTENED_LIMIT * 2) as part, at (at)}{#if part.type === 'removed'}<del>
                    <span class="sr-only">Removed: </span>{part.text}
                  </del>{:else if part.type === 'added'}<ins>
                    <span class="sr-only">Added: </span>{part.text}
                  </ins>{:else}{part.text}{/if}{/each}
            </p>
          {:else if block && row.before && row.after && !added}
            <div class="side">Before</div>
            <div class="text old">{@render content(row.before, open)}</div>
            <div class="side">After</div>
            <div class="text">{@render content(row.after, open)}</div>
          {:else}
            <div class="text">
              {#if row.before && row.after && !(block && added)}
                <del class="plain">{@render content(row.before, open)}</del>
                <span class="arrow" aria-hidden="true">→</span><span class="sr-only">to</span>
              {/if}
              {@render content(row.after ?? row.before ?? { kind: 'none' }, open)}
            </div>
          {/if}
          {#if row.long.length}
            <button type="button" class="ds-text-button" onclick={() => toggle(row, !open)}>
              {open ? 'Show less' : 'Show all'}
            </button>
          {/if}
        </div>
      </li>
    {/each}
  </ul>
{/if}
{#if references && changes.references.length}
  <ul class="changes references" aria-label="IDs and versions">
    {#each changes.references as item, index (index)}
      <li>
        <span class="label">{item.label}</span>
        <div class="value">
          {#if item.name}{item.name}{/if}
          <code>{item.value}</code>
        </div>
      </li>
    {/each}
  </ul>
{/if}

<style>
  /* The same label column as the properties of an issue. */
  .changes {
    display: grid;
    gap: 6px;
  }
  .changes > li {
    display: grid;
    grid-template-columns: min(112px, 34%) minmax(0, 1fr);
    line-height: 20px;
  }
  .changes > li.block {
    grid-template-columns: minmax(0, 1fr);
    row-gap: 2px;
  }
  .changes > li.block:not(:first-child) {
    margin-top: 4px;
  }
  .label,
  .side,
  .caption,
  .plain,
  .arrow,
  .old {
    color: var(--muted-foreground);
  }
  .label {
    padding-right: 12px;
    overflow-wrap: anywhere;
  }
  .caption {
    margin-bottom: 6px;
    font-weight: 500;
    line-height: 20px;
  }
  .side {
    font-size: 11.5px;
    font-weight: 500;
    line-height: 18px;
  }
  .side:not(:first-child) {
    margin-top: 6px;
  }
  .text {
    overflow-wrap: anywhere;
  }
  p.text,
  .pre {
    white-space: pre-wrap;
  }
  .arrow {
    margin-inline: 3px;
  }
  .plain {
    text-decoration: none;
  }
  p del {
    color: var(--muted-foreground);
    text-decoration-color: color-mix(in oklab, var(--destructive) 70%, transparent);
  }
  del + ins {
    margin-left: 4px;
  }
  ins {
    border-radius: 3px;
    background: color-mix(in oklab, var(--green) 16%, transparent);
    text-decoration: none;
  }
  .references {
    margin-top: 10px;
    font-size: 12px;
    color: var(--muted-foreground);
  }
  .references > li {
    line-height: 18px;
  }
  code {
    font-family: 'Geist Mono Variable', ui-monospace, monospace;
    font-size: 11px;
    overflow-wrap: anywhere;
    user-select: all;
  }
</style>
