<script lang="ts">
  import type { RichText } from '$lib/api/client';
  import { textOf } from './document';

  let props: {
    body: RichText;
    label?: string;
    placeholder?: string;
    disabled?: boolean;
    focus?: boolean;
    update?: (body: RichText) => void;
    submit?: () => void;
  } = $props();
</script>

{#await import('./Tiptap.svelte')}
  <div class="whitespace-pre-wrap">{textOf(props.body)}</div>
{:then editor}
  <editor.default {...props} />
{:catch}
  <p role="alert">Couldn’t load the rich text editor. Reload to try again.</p>
  <div class="whitespace-pre-wrap">{textOf(props.body)}</div>
{/await}
