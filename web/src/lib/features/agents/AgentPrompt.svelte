<script lang="ts">
  import { PROMPT_LIMIT } from './delegation';

  let { value = $bindable(''), disabled = false }: { value?: string; disabled?: boolean } =
    $props();
  const left = $derived(PROMPT_LIMIT - Array.from(value).length);
</script>

<label class="field">
  Additional instructions (optional)
  <textarea
    rows="2"
    maxlength={PROMPT_LIMIT}
    placeholder="Anything the issue doesn’t say, such as where to start…"
    bind:value
    {disabled}></textarea>
</label>
{#if left < 200}
  <p class="mt-1 text-xs text-muted-foreground">{left} characters left</p>
{/if}
