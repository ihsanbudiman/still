<script lang="ts">
  import { focusWhenScrollable } from '$lib/scrollable';
  import * as Dialog from './ui/dialog';
  import { Button } from './ui/button';

  let { canWrite }: { canWrite: boolean } = $props();
  const keys = $derived([
    ['Search issues, docs and commands', '⌘ / Ctrl', 'K'],
    ...(canWrite ? [['Create issue', 'C']] : []),
    ['Filter Board, Backlog or All issues', '/'],
    ['Next or previous issue', 'J', 'K'],
    ['Open focused issue', 'Enter'],
    ['Comment on open issue', 'M'],
    ...(canWrite ? [['Move focused card', 'M']] : []),
    ['Card actions', 'Shift', 'F10'],
    ...(canWrite ? [['Select issue in All issues', 'X']] : []),
    ['Show shortcuts', '?'],
    ['Close', 'Esc']
  ]);
</script>

<Dialog.Content class="max-w-[min(420px,100%_-_32px)]">
  <Dialog.Title class="px-[22px] pt-5 pb-4 font-semibold">Shortcuts</Dialog.Title>
  <div
    {@attach focusWhenScrollable}
    role="region"
    aria-label="Keyboard shortcuts"
    class="overflow-auto focus-visible:outline-offset-[-2px] px-[22px] pt-1 pb-5"
  >
    <dl class="divide-y rounded-[9px] shadow-raised">
      {#each keys as [name, ...shortcuts] (name)}
        <div class="flex items-center px-[11px] min-h-9">
          <dt class="grow">{name}</dt>
          <dd class="flex gap-2">
            {#each shortcuts as key}<kbd>{key}</kbd>{/each}
          </dd>
        </div>
      {/each}
    </dl>
  </div>
  <footer class="dialog-footer">
    <Dialog.Close>
      {#snippet child({ props })}<Button {...props}>Done</Button>{/snippet}
    </Dialog.Close>
  </footer>
</Dialog.Content>
