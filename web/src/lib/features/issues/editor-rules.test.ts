import { describe, expect, it, vi } from 'vitest';
import { getSchema } from '@tiptap/core';
import { EditorState } from '@tiptap/pm/state';
import { addColumnAfter, addRowAfter } from '@tiptap/pm/tables';
import { extensions } from './extensions';
import { canInsertTable, contentGuard, contentProblem } from './editor-rules';
import { pasted } from './document';

const schema = getSchema(extensions(true, () => undefined));
const paragraph = schema.node('paragraph');
function table(rows: number, columns: number) {
  const cell = schema.node('tableCell', null, paragraph);
  const row = schema.node('tableRow', null, Array(columns).fill(cell));
  return schema.node('table', null, Array(rows).fill(row));
}

describe('page table constraints', () => {
  it('allows top-level insertion but not the same command inside cells, quotes or lists', () => {
    for (const [node, allowed] of [
      [paragraph, true],
      [table(1, 1), false],
      [schema.node('blockquote', null, paragraph), false],
      [schema.node('bulletList', null, schema.node('listItem', null, paragraph)), false]
    ] as const) {
      const state = EditorState.create({ doc: schema.node('doc', null, node) });
      expect(canInsertTable(state.selection)).toBe(allowed);
    }
  });

  it('keeps story lists at the top level and counts them as references', () => {
    const story = schema.node('issueChildren', { id: 'a44d4a55-819d-44ae-b359-19154b386797' });
    expect(contentProblem(schema.node('doc', null, story).content)).toBeUndefined();
    const quote = schema.node('blockquote', null, story);
    expect(contentProblem(schema.node('doc', null, quote).content)).toContain('top level');
    const many = schema.node('doc', null, Array(257).fill(story));
    expect(contentProblem(many.content)).toContain('at most 256');
  });

  it('rejects growth past each limit without changing the document or selection', () => {
    for (const [node, command] of [
      [table(1, 20), addColumnAfter],
      [table(100, 1), addRowAfter]
    ] as const) {
      const report = vi.fn();
      const state = EditorState.create({
        doc: schema.node('doc', null, node),
        plugins: [contentGuard(report)]
      });
      expect(contentProblem(state.doc.content)).toBeUndefined();
      expect(command(state, (transaction) => expect(state.apply(transaction)).toBe(state))).toBe(
        true
      );
      expect(report).toHaveBeenCalledWith(expect.stringContaining('100 rows and 20 columns'));
    }
  });

  it('rejects nested and ragged tables even if the editor schema permits them', () => {
    const nested = schema.node('tableCell', null, table(1, 1));
    const row = schema.node('tableRow', null, nested);
    const problem = (...rows: (typeof row)[]) =>
      contentProblem(schema.node('doc', null, schema.node('table', null, rows)).content);
    expect(problem(row)).toMatch(/top level/);
    expect(problem(table(1, 1).child(0), table(1, 2).child(0))).toMatch(/same number/);
  });

  it('normalizes pasted widths without hiding merged cells or unsupported alignment', () => {
    for (const type of ['tableHeader', 'tableCell']) {
      const cell = (attrs: Record<string, unknown>) =>
        schema.nodeFromJSON(
          pasted({
            type,
            attrs,
            content: [{ type: 'paragraph' }]
          })
        );
      const problem = (attrs: Record<string, unknown>) =>
        contentProblem(schema.node('tableRow', null, cell(attrs)).content);
      expect(cell({ colwidth: [180], align: 'right', extra: 'ignored' }).attrs).toEqual({
        colspan: 1,
        rowspan: 1,
        colwidth: null,
        align: 'right'
      });
      expect(problem({ colwidth: [180] })).toBeUndefined();
      expect(problem({ colspan: 2 })).toMatch(/Unmerge/);
      expect(problem({ rowspan: 3 })).toMatch(/Unmerge/);
      expect(problem({ align: 'justify' })).toMatch(/alignment/);
    }
  });
});

describe('code block formatting', () => {
  for (const atom of ['mention', 'issueChip', 'privateImage']) {
    it('keeps ' + atom + ' even when selection excludes it', () => {
      const p = schema.node('paragraph', null, [
        schema.text('before'),
        schema.node(atom, { id: 'a44d4a55-819d-44ae-b359-19154b386797' }),
        schema.text('after')
      ]);
      const report = vi.fn();
      const state = EditorState.create({
        doc: schema.node('doc', null, [p, paragraph]),
        plugins: [contentGuard(report)]
      });
      const conversion = state.tr.setBlockType(1, 1, schema.nodes.codeBlock);
      expect(state.apply(conversion).doc.toJSON()).toEqual(state.doc.toJSON());
      expect(report).toHaveBeenCalledWith(expect.stringContaining('code block'));
      expect(
        state.apply(state.tr.setBlockType(p.nodeSize + 1, p.nodeSize + 1, schema.nodes.codeBlock))
          .doc.lastChild?.type.name
      ).toBe('codeBlock');
      expect(state.apply(state.tr.delete(7, 8)).doc.firstChild?.textContent).toBe('beforeafter');
    });
  }
});
