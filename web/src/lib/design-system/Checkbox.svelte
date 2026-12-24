<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { ClassValue, HTMLInputAttributes } from 'svelte/elements';

  let {
    checked = $bindable(false),
    indeterminate = $bindable(false),
    onchange,
    label,
    class: className,
    labelClass,
    ...rest
  }: Omit<HTMLInputAttributes, 'type' | 'checked' | 'onchange' | 'class'> & {
    checked?: boolean;
    indeterminate?: boolean;
    onchange?: (checked: boolean) => void;
    /** Visible text beside the control. Without it, pass `aria-label` or an outside label. */
    label?: string | Snippet;
    class?: ClassValue;
    labelClass?: ClassValue;
  } = $props();
</script>

{#snippet control()}
  <input
    {...rest}
    type="checkbox"
    bind:checked
    bind:indeterminate
    onchange={(event) => onchange?.(event.currentTarget.checked)}
    class={['ds-checkbox', className]}
  />
{/snippet}

{#if label}
  <label class={['inline-flex items-center gap-2 cursor-pointer', labelClass]}>
    {@render control()}
    {#if typeof label === 'string'}{label}{:else}{@render label()}{/if}
  </label>
{:else}{@render control()}{/if}
