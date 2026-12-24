<script lang="ts">
  let {
    done,
    total,
    label,
    showCount = true
  }: {
    done: number;
    total: number;
    label?: string;
    showCount?: boolean;
  } = $props();

  const ratio = $derived(total > 0 ? Math.min(1, Math.max(0, done / total)) : 0);
  const description = $derived(label ?? `${done} of ${total} done`);
</script>

<span
  class="ds-progress-ring"
  role="img"
  aria-label={description}
  title={description}
  data-tip={description}
>
  <svg viewBox="0 0 14 14" aria-hidden="true">
    <circle cx="7" cy="7" r="5.2" fill="none" stroke="var(--input)" stroke-width="2" />
    <circle
      cx="7"
      cy="7"
      r="5.2"
      fill="none"
      stroke="var(--green)"
      stroke-width="2"
      stroke-dasharray={`${ratio * 32.67} 40`}
    />
  </svg>
  {#if showCount}{done}/{total}{/if}
</span>
