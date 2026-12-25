<script lang="ts">
  import { X } from '@lucide/svelte';

  let { label, remove }: { label: string; remove: () => void } = $props();
</script>

<div class="context" title={`Context: ${label}`}>
  <span class="label"><span class="prefix">Context:</span> {label}</span>
  <button type="button" aria-label="Remove context" title="Remove context" onclick={remove}>
    <X />
  </button>
</div>

<style>
  .context {
    display: flex;
    align-items: center;
    gap: 4px;
    max-width: 100%;
    height: 20px;
    color: var(--secondary-foreground);
    font-size: 12px;
    line-height: 18px;
  }
  .prefix {
    color: var(--muted-foreground);
  }
  .label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  button {
    position: relative;
    display: grid;
    place-items: center;
    flex: none;
    width: 20px;
    height: 20px;
    border-radius: 5px;
    color: var(--muted-foreground);
  }
  button:hover {
    background: var(--hover-strong);
    color: var(--foreground);
  }
  /* A larger touch target than the mark. */
  button::after {
    content: '';
    position: absolute;
    inset: -4px;
  }
  button :global(svg) {
    display: block;
    width: 12px;
    height: 12px;
  }
</style>
