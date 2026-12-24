<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { cn } from '$lib/utils.js';

  let {
    active = false,
    disabled = false,
    class: className,
    children,
    onclick,
    type = 'button',
    ...restProps
  }: Omit<HTMLButtonAttributes, 'children'> & {
    active?: boolean;
    class?: string;
    children?: Snippet;
  } = $props();
</script>

<button
  {...restProps}
  {type}
  class={cn('ds-chip', className)}
  aria-pressed={active}
  {disabled}
  {onclick}
>
  {@render children?.()}
</button>
