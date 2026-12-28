<script lang="ts">
  let {
    name,
    color,
    size = 20
  }: {
    name: string;
    color: string;
    size?: number;
  } = $props();
  const initials = $derived(
    name
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((word) => Array.from(word)[0] ?? '')
      .join('')
      .toUpperCase() || 'A'
  );
</script>

<span
  class="agent-avatar"
  title={name}
  aria-hidden="true"
  style:--agent-color={color}
  style:width={size + 'px'}
  style:height={size + 'px'}
  style:font-size={size <= 18 ? '8px' : size <= 20 ? '9px' : '10px'}
>
  {initials}
</span>

<style>
  .agent-avatar {
    display: inline-grid;
    place-items: center;
    flex: none;
    border-radius: 50%;
    font-weight: 600;
    letter-spacing: 0.01em;
    color: color-mix(in oklab, var(--agent-color) 60%, var(--foreground));
    background: color-mix(in oklab, var(--agent-color) 24%, var(--card));
  }
</style>
