<script lang="ts">
  // Gives a button-based control a value in its form, with native required validation.
  let {
    name,
    value,
    required = false,
    disabled = false,
    invalid = $bindable(false),
    control
  }: {
    name?: string | null;
    value: string;
    required?: boolean;
    disabled?: boolean | null;
    invalid?: boolean;
    control: HTMLElement | null;
  } = $props();

  $effect(() => {
    if (value) invalid = false;
  });
</script>

{#if name || required}
  <input
    class="sr-only"
    tabindex="-1"
    aria-hidden="true"
    autocomplete="off"
    {name}
    {required}
    {disabled}
    {value}
    onfocus={() => control?.focus()}
    oninvalid={(event) => {
      // The browser cannot point its message at this input. Mark the control instead.
      event.preventDefault();
      invalid = true;
      const { form } = event.currentTarget;
      if (form?.querySelector(':invalid:not(fieldset)') === event.currentTarget) control?.focus();
    }}
  />
{/if}
