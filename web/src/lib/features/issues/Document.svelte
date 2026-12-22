<script lang="ts">
  import type { DocumentProps } from './editor';
  import { textOf } from './document';

  let props: DocumentProps = $props();
</script>

{#await import('./Tiptap.svelte')}
  <div class="whitespace-pre-wrap">{textOf(props.body)}</div>
{:then editor}
  <editor.default {...props} />
{:catch}
  <p role="alert">Couldn’t load the rich text editor. Reload to try again.</p>
  <div class="whitespace-pre-wrap">{textOf(props.body)}</div>
{/await}
