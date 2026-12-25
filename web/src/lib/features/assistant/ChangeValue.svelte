<script lang="ts">
  import { valueText, type ChangeValue as Value } from './change-values';
  import ChangeValue from './ChangeValue.svelte';

  let { value }: { value: Value } = $props();
  // Names flow on one line; anything a comma would blur gets its own line.
  const inline = $derived(
    value.kind === 'list' &&
      value.items.every((item) => item.kind === 'text' && !/[,\n]|.{28}/.test(item.text))
  );
</script>

{#if value.kind === 'none'}<span class="none">None</span>
{:else if value.kind === 'text'}<span class="text">{value.text}</span>
{:else if value.kind === 'list' && inline}<span>{valueText(value)}</span>
{:else if value.kind === 'list'}
  <ul>
    {#each value.items as item, index (index)}<li><ChangeValue value={item} /></li>{/each}
  </ul>
{:else if value.kind === 'record'}
  <dl>
    {#each value.entries as entry, index (index)}
      <div>
        <dt>{entry.label}</dt>
        <dd>
          {#if entry.before}<del><ChangeValue value={entry.before} /></del>
            <span class="arrow" aria-hidden="true">→</span><span class="sr-only">to</span>
          {/if}
          {#if entry.after}<ChangeValue value={entry.after} />{/if}
        </dd>
      </div>
    {/each}
  </dl>
{/if}

<style>
  .none,
  dt,
  del,
  .arrow {
    color: var(--muted-foreground);
  }
  del {
    text-decoration: none;
  }
  .arrow {
    margin-inline: 3px;
  }
  .text {
    white-space: pre-wrap;
  }
  ul {
    display: grid;
    gap: 2px;
  }
  dl > div {
    display: flex;
    gap: 8px;
  }
  dt {
    flex: none;
  }
</style>
