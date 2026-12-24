import { describe, expect, it, vi } from 'vitest';
import { getSchema } from '@tiptap/core';
import { EditorState, NodeSelection, TextSelection, type Transaction } from '@tiptap/pm/state';
import type { EditorView } from '@tiptap/pm/view';
import { extensions } from './extensions';
import { editorClipboard } from './editor-clipboard';

const schema = getSchema(extensions(true, () => undefined));
const id = 'a44d4a55-819d-44ae-b359-19154b386797';
const doc = schema.node(
  'doc',
  null,
  schema.node('paragraph', null, [
    schema.text('before', [schema.mark('bold')]),
    ...['mention', 'issueChip', 'privateImage'].map((type) => schema.node(type, { id })),
    schema.text('after')
  ])
);

function fixture() {
  let state = EditorState.create({
    doc,
    selection: TextSelection.create(doc, 1, doc.content.size - 1)
  });
  const view = {
    get state() {
      return state;
    },
    editable: true,
    dispatch(transaction: Transaction) {
      state = state.apply(transaction);
    },
    serializeForClipboard: () => ({
      dom: {
        querySelectorAll: () => [],
        textContent: 'before @Member after',
        innerHTML: '<p>before @Member after</p>'
      }
    })
  } as unknown as EditorView;
  const data = new Map<string, string>();
  const event = {
    type: 'cut',
    isTrusted: true,
    preventDefault: vi.fn(),
    clipboardData: {
      clearData: () => data.clear(),
      setData: (key: string, value: string) => data.set(key, value),
      getData: (key: string) => data.get(key) ?? ''
    }
  } as unknown as ClipboardEvent;
  const report = vi.fn();
  return { view, event, data, report, clipboard: editorClipboard(report) };
}

describe('editor clipboard', () => {
  it('round-trips mixed atoms and marks without serializing reference IDs', () => {
    const { view, event, clipboard, data, report } = fixture();
    expect(clipboard.copy(view, event)).toBe(true);
    expect(view.state.doc.firstChild?.childCount).toBe(0);
    expect(data.get('text/html')).not.toContain(id);
    expect(clipboard.paste(view, event, false)).toBe(true);
    expect(view.state.doc.eq(doc)).toBe(true);
    expect(report).not.toHaveBeenCalled();
  });

  it('cuts and pastes a story list', () => {
    const { view, event, clipboard } = fixture();
    const page = schema.node('doc', null, [
      schema.node('issueChildren', { id }),
      schema.node('paragraph')
    ]);
    view.dispatch(view.state.tr.replaceWith(0, view.state.doc.content.size, page.content));
    view.dispatch(view.state.tr.setSelection(NodeSelection.create(view.state.doc, 0)));
    expect(clipboard.copy(view, event)).toBe(true);
    expect(view.state.doc.textContent).toBe('');
    expect(view.state.doc.firstChild?.type.name).toBe('paragraph');
    expect(clipboard.paste(view, event, false)).toBe(true);
    let found = 0;
    view.state.doc.descendants((node) => {
      if (node.type.name === 'issueChildren' && node.attrs.id === id) found++;
    });
    expect(found).toBe(1);
  });

  it('rejects foreign, revoked, forged and plain-text pastes', () => {
    const { view, event, clipboard, data } = fixture();
    clipboard.copy(view, event);
    const html = data.get('text/html')!;
    expect(fixture().clipboard.paste(view, event, false)).toBe(false);
    expect(clipboard.paste(view, event, true)).toBe(false);
    data.set('text/html', '<span data-still-clip="forged" data-id="' + id + '"></span>');
    expect(clipboard.paste(view, event, false)).toBe(false);
    data.set('text/html', html);
    clipboard.clear();
    expect(clipboard.paste(view, event, false)).toBe(false);
    expect(view.state.doc.firstChild?.childCount).toBe(0);
  });

  it('consumes an unsafe cut without deleting the selection', () => {
    const { view, event, clipboard, report } = fixture();
    event.clipboardData!.setData = () => {};
    expect(clipboard.copy(view, event)).toBe(true);
    expect(event.preventDefault).toHaveBeenCalled();
    expect(report).toHaveBeenCalled();
    expect(view.state.doc.eq(doc)).toBe(true);
  });
});
