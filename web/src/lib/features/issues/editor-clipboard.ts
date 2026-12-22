import type { Fragment, Slice } from '@tiptap/pm/model';
import type { EditorView } from '@tiptap/pm/view';
import { handlePaste as pasteCells } from '@tiptap/pm/tables';
import { newRetryKey } from '$lib/state/requests';

function referenceCount(content: Fragment) {
  let count = 0;
  content.descendants((node) => {
    if (['privateImage', 'mention', 'issueChip'].includes(node.type.name)) count++;
  });
  return count;
}

// Keep only the most recent rich selection, owned by one mounted editor.
// HTML carries a random capability, never a serialized set of trusted IDs.
export function editorClipboard(report: (problem: string) => void) {
  let saved: { handle: string; slice: Slice } | undefined;

  function copy(view: EditorView, event: ClipboardEvent) {
    const { selection } = view.state;
    if (selection.empty) return false;
    const slice = selection.content();
    if (!referenceCount(slice.content)) return false;
    event.preventDefault();
    const data = event.clipboardData;
    try {
      if (!data) throw new Error('Clipboard unavailable');
      const { dom } = view.serializeForClipboard(slice);
      // Other applications and other editors get a readable fallback, not
      // an authenticated image URL (which browsers may also paste as a file).
      dom.querySelectorAll('img').forEach((image) => image.replaceWith(image.alt));
      const handle = newRetryKey();
      const html = `<div data-still-clip="${handle}">${dom.innerHTML}</div>`;
      data.clearData();
      data.setData('text/plain', dom.innerText || dom.textContent || '');
      data.setData('text/html', html);
      if (!data.getData('text/html').includes(handle)) throw new Error('Clipboard write failed');
      saved = { handle, slice };
    } catch {
      report('Could not copy this selection. Nothing was cut.');
      return true;
    }
    if (event.type === 'cut' && event.isTrusted && view.editable && !view.composing)
      view.dispatch(view.state.tr.deleteSelection().scrollIntoView().setMeta('uiEvent', 'cut'));
    return true;
  }

  function paste(view: EditorView, event: ClipboardEvent, plain: boolean) {
    if (!saved || plain || view.state.selection.$from.parent.type.spec.code) return false;
    const html = event.clipboardData?.getData('text/html');
    if (!html?.includes(`data-still-clip="${saved.handle}"`)) return false;
    const { slice } = saved;
    if (pasteCells(view, event, slice)) return true;
    const { state } = view;
    const transaction = state.tr.replaceSelection(slice);
    // Fitting a slice into an incompatible selection may silently drop atoms.
    const expected =
      referenceCount(state.doc.content) -
      referenceCount(state.selection.content().content) +
      referenceCount(slice.content);
    if (referenceCount(transaction.doc.content) !== expected) {
      report('Choose another position to paste this selection.');
      return true;
    }
    view.dispatch(transaction.scrollIntoView().setMeta('paste', true).setMeta('uiEvent', 'paste'));
    return true;
  }

  return { copy, paste, clear: () => (saved = undefined) };
}
