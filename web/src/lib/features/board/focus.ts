import { tick } from 'svelte';

export function reveal(target?: HTMLElement | null) {
  target?.focus({ preventScroll: true });
  target?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

export function destinationMenu(trigger: HTMLElement, id: string) {
  return trigger
    .closest('[role="region"]')
    ?.querySelector<HTMLElement>(
      '[data-column-header="' + CSS.escape(id) + '"] [aria-haspopup="menu"]'
    );
}

// A keyed reorder can blur a still-connected button. Moving between cells
// destroys the button entirely, sometimes along with its portalled editor.
// Snapshot the *current* focus just before reconciliation, not when a request
// starts: the user may have moved on while a write or refresh was in flight.
export async function preserveFocus(board: HTMLElement) {
  const origin =
    board.querySelector<HTMLElement>(
      '[data-board-editing], [aria-haspopup="menu"][aria-expanded="true"]'
    ) ?? document.activeElement;
  if (!(origin instanceof HTMLElement) || !board.contains(origin)) return;
  const adding = origin.matches('[data-add-issue]');
  if (!adding && !origin.matches('[data-issue-key], [aria-haspopup="menu"]')) return;

  const column = origin.closest<HTMLElement>('[data-column-header]');
  const control = column ?? origin.parentElement?.querySelector<HTMLElement>('[data-issue-key]');
  if (!control) return;
  const selector = column ? '[data-column-header]' : '[data-issue-key]';
  const identity = column ? 'columnHeader' : 'issueKey';
  const controls = () => Array.from(board.querySelectorAll<HTMLElement>(selector));
  const before = controls();
  const index = before.indexOf(control);

  await tick();
  if (!board.isConnected || document.querySelector('[role="dialog"], [role="menu"]')) return;
  const active = document.activeElement;
  if (active !== document.body && active !== origin) return;
  const after = controls();
  if (active === origin && after[index] === control) return;

  const target =
    after.find((node) => node.dataset[identity] === control.dataset[identity]) ??
    before.slice(index + 1).find((node) => board.contains(node)) ??
    before.slice(0, index).findLast((node) => board.contains(node)) ??
    after[0];
  const button = column
    ? target?.querySelector<HTMLElement>(adding ? '[data-add-issue]' : '[aria-haspopup="menu"]')
    : target;
  reveal(button ?? board.querySelector<HTMLElement>('.summary button'));
}

export function recoveryFocus() {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement) || !active.closest('[data-board-id]')) return;
  const id = active.closest<HTMLElement>('[data-board-id]')?.dataset.boardId;
  if (!id) return;
  const column = active.closest<HTMLElement>('[data-column-header]')?.dataset.columnHeader;
  const control = active.matches('[data-add-issue]')
    ? '[data-add-issue]'
    : '[aria-haspopup="menu"]';
  const issue = active.closest<HTMLElement>('[data-issue-key]')?.dataset.issueKey;
  return () => {
    const board = document.querySelector<HTMLElement>('[data-board-id="' + CSS.escape(id) + '"]');
    const original = column
      ? '[data-column-header="' + CSS.escape(column) + '"] ' + control
      : issue
        ? '[data-issue-key="' + CSS.escape(issue) + '"]'
        : undefined;
    return (
      (original && board?.querySelector<HTMLElement>(original)) ||
      board?.querySelector<HTMLElement>('.summary [aria-haspopup="menu"]') ||
      null
    );
  };
}
