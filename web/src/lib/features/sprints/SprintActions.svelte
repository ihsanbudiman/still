<script lang="ts">
  import { Ellipsis, Pencil, Trash2 } from '@lucide/svelte';
  import { buttonVariants } from '$lib/components/ui/button';
  import ActionMenu, { type MenuAction } from '../board/ActionMenu.svelte';

  let {
    planned,
    saving,
    blocked,
    run
  }: {
    planned: boolean;
    saving: boolean;
    blocked: boolean;
    run: (trigger: HTMLButtonElement, action: 'edit' | 'delete') => void;
  } = $props();

  let trigger = $state<HTMLButtonElement | null>(null);
  const items = $derived.by(() => {
    const choices: MenuAction[] = [
      {
        name: 'Edit sprint',
        icon: Pencil,
        disabled: saving,
        run: () => trigger && run(trigger, 'edit')
      }
    ];
    if (planned)
      choices.push({
        name: 'Delete sprint',
        icon: Trash2,
        destructive: true,
        disabled: saving || blocked,
        run: () => trigger && run(trigger, 'delete')
      });
    return choices;
  });
</script>

<ActionMenu
  label="Sprint actions"
  bind:trigger
  class={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}
  {items}
>
  <Ellipsis />
</ActionMenu>
