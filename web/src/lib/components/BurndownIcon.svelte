<script lang="ts">
  let { class: className }: { class?: string } = $props();
</script>

<svg
  class={['lucide', className]}
  aria-hidden="true"
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-linecap="round"
  stroke-linejoin="round"
>
  <path d="M3 3v16a2 2 0 0 0 2 2h16M7 5h5v5h5v5h4" />
</svg>
