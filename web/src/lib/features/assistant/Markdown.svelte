<script lang="ts">
  import { parseMarkdown, type Block, type InlineNode } from './markdown';

  let { text }: { text: string } = $props();
  const blocks = $derived(parseMarkdown(text));
</script>

{#snippet inlineNodes(nodes: InlineNode[])}
  {#each nodes as node, index (index)}
    {#if node.type === 'text'}{node.text}{:else if node.type === 'code'}<code class="md-code">
        {node.text}
      </code>{:else if node.type === 'strong'}<strong>
        {@render inlineNodes(node.children)}
      </strong>{:else if node.type === 'em'}<em>
        {@render inlineNodes(node.children)}
      </em>{:else if node.type === 'link'}<a href={node.href}>
        {@render inlineNodes(node.children)}
      </a>{:else if node.type === 'issue'}<a class="issue-link" href={node.href}>{node.key}</a>{/if}
  {/each}
{/snippet}

{#snippet blockList(list: Block[])}
  {#each list as block, index (index)}
    {#if block.type === 'paragraph'}
      <p>{@render inlineNodes(block.children)}</p>
    {:else if block.type === 'heading'}
      <svelte:element this={`h${Math.min(6, Math.max(1, block.level))}`}>
        {@render inlineNodes(block.children)}
      </svelte:element>
    {:else if block.type === 'code'}
      <pre><code class={block.language ? `language-${block.language}` : undefined}
          >{block.text}</code
        ></pre>
    {:else if block.type === 'list'}
      <svelte:element
        this={block.ordered ? 'ol' : 'ul'}
        start={block.ordered ? block.start : undefined}
      >
        {#each block.items as item, itemIndex (itemIndex)}
          <li>{@render blockList(item.children)}</li>
        {/each}
      </svelte:element>
    {:else if block.type === 'blockquote'}
      <blockquote>{@render blockList(block.children)}</blockquote>
    {:else if block.type === 'table'}
      <div class="md-table">
        <table>
          <thead>
            <tr>
              {#each block.header as cell, cellIndex (cellIndex)}
                <th style:text-align={block.align[cellIndex] ?? undefined}>
                  {@render inlineNodes(cell)}
                </th>
              {/each}
            </tr>
          </thead>
          <tbody>
            {#each block.rows as row, rowIndex (rowIndex)}
              <tr>
                {#each row as cell, cellIndex (cellIndex)}
                  <td style:text-align={block.align[cellIndex] ?? undefined}>
                    {@render inlineNodes(cell)}
                  </td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else if block.type === 'rule'}
      <hr />
    {/if}
  {/each}
{/snippet}

<div class="markdown">
  {@render blockList(blocks)}
</div>

<style>
  .markdown {
    overflow-wrap: anywhere;
    line-height: 20px;
  }
  .markdown > :global(*:first-child) {
    margin-top: 0;
  }
  .markdown > :global(*:last-child) {
    margin-bottom: 0;
  }
  .markdown :global(p) {
    margin-block: 8px;
  }
  /* Answers sit below the panel's own headings, so weight separates levels, not size. */
  .markdown :global(:is(h1, h2, h3, h4, h5, h6)) {
    margin-block: 16px 4px;
    font-weight: 600;
  }
  .markdown :global(h1) {
    font-size: 15px;
  }
  .markdown :global(h2) {
    font-size: 14px;
  }
  .markdown :global(:is(ul, ol)) {
    margin-block: 8px;
    padding-left: 18px;
  }
  .markdown :global(ul) {
    list-style: disc;
  }
  .markdown :global(ol) {
    list-style: decimal;
  }
  .markdown :global(li) {
    margin-block: 4px;
  }
  .markdown :global(li::marker) {
    color: var(--muted-foreground);
  }
  .markdown :global(li > :is(p, ul, ol)) {
    margin-block: 0;
  }
  .markdown :global(blockquote) {
    margin-block: 8px;
    padding-left: 12px;
    border-left: 2px solid var(--border);
    color: var(--secondary-foreground);
  }
  .markdown :global(:is(pre, code)) {
    font-family: 'Geist Mono Variable', ui-monospace, monospace;
    font-size: 12px;
  }
  .markdown :global(pre) {
    margin-block: 8px;
    padding: 8px 12px;
    overflow-x: auto;
    border-radius: 7px;
    background: var(--muted);
    line-height: 18px;
  }
  .markdown :global(code.md-code) {
    padding: 1px 4px;
    border-radius: 4px;
    background: var(--muted);
  }
  .markdown :global(a) {
    color: var(--accent-foreground);
    text-decoration: underline;
    text-decoration-color: color-mix(in oklab, currentColor 40%, transparent);
    text-underline-offset: 2px;
  }
  .markdown :global(a:hover) {
    text-decoration-color: currentColor;
  }
  .markdown :global(a.issue-link) {
    font-weight: 500;
    text-decoration: none;
    white-space: nowrap;
  }
  .markdown :global(a.issue-link:hover) {
    text-decoration: underline;
  }
  .markdown :global(.md-table) {
    margin-block: 8px;
    overflow-x: auto;
  }
  .markdown :global(table) {
    width: 100%;
    border-collapse: collapse;
    font-variant-numeric: tabular-nums;
  }
  .markdown :global(:is(th, td)) {
    min-width: 64px;
    padding: 5px 16px 5px 0;
    border-bottom: 1px solid var(--border-subtle);
    text-align: left;
    vertical-align: top;
    overflow-wrap: break-word;
  }
  .markdown :global(:is(th, td):last-child) {
    padding-right: 0;
  }
  .markdown :global(th) {
    color: var(--muted-foreground);
    font-weight: 500;
  }
  .markdown :global(hr) {
    margin-block: 16px;
    border: 0;
    border-top: 1px solid var(--border);
  }
  .markdown :global(strong) {
    font-weight: 600;
  }
  .markdown :global(em) {
    font-style: italic;
  }
</style>
