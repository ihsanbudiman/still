import type { Node as PMNode } from '@tiptap/pm/model';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import type { Passage, Highlight } from './editor';

// ProseMirror counts structural tokens and UTF-16 units. The API stores
// code-point offsets into a flat document with one separator per text block.
export function projection(doc: PMNode) {
  const characters: string[] = [];
  const positions: number[] = [];
  function append(text: string, end: number) {
    characters.push(text);
    positions.push(end);
  }
  doc.descendants((node, pos) => {
    if (!node.isTextblock && !['horizontalRule', 'issueChildren'].includes(node.type.name))
      return true;
    const start = pos + (node.isLeaf ? 0 : 1);
    if (positions.length) append('\n', start);
    else positions.push(start);
    node.forEach((child, offset) => {
      let next = start + offset;
      if (child.isText) {
        for (const rune of child.text ?? '') {
          next += rune.length;
          append(rune, next);
        }
      } else append(child.type.name === 'hardBreak' ? '\n' : '\uFFFC', next + child.nodeSize);
    });
    return false;
  });
  return { characters, positions };
}

export function passage(doc: PMNode, from: number, to: number): Passage | undefined {
  if (from >= to) return;
  const { characters, positions } = projection(doc);
  const start = positions.indexOf(from),
    end = positions.indexOf(to);
  if (start < 0 || end <= start) return;
  const quote = characters.slice(start, end).join('');
  if (!quote.trim()) return;
  return {
    start,
    end,
    quote,
    prefix: characters.slice(Math.max(0, start - 64), start).join(''),
    suffix: characters.slice(end, end + 64).join('')
  };
}

export function highlightsFor(doc: PMNode, highlights: Highlight[], active?: string) {
  if (!highlights.length) return DecorationSet.empty;
  const { positions } = projection(doc);
  const annotations = highlights.flatMap(({ start, end, id }) => {
    if (
      !Number.isInteger(start) ||
      !Number.isInteger(end) ||
      start < 0 ||
      end <= start ||
      end >= positions.length
    )
      return [];
    return [
      Decoration.inline(positions[start], positions[end], {
        // A wrapper per annotation prevents ProseMirror from combining
        // overlapping data-thread attributes on the same DOM element.
        nodeName: 'span',
        class: id === active ? 'passage selected' : 'passage',
        'data-thread': id
      })
    ];
  });
  return DecorationSet.create(doc, annotations);
}

// A click on nested wrappers targets the innermost one. Follow the same
// order as keyboard navigation, independent of ProseMirror's nesting order.
export function nextThread(highlights: Highlight[], hits: Set<string>, previous?: string) {
  const ids = highlights.filter(({ id }) => hits.has(id)).map(({ id }) => id);
  if (!ids.length) return;
  const index = previous ? ids.indexOf(previous) : -1;
  return ids[(index + 1) % ids.length];
}
