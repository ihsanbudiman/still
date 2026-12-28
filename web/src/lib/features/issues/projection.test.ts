import { describe, expect, it } from 'vitest';
import { getSchema } from '@tiptap/core';
import { extensions } from './extensions';
import type { EditorSource } from './editor';
import { highlightsFor, nextThread, passage, projection } from './projection';
import { cleanDocument, plain, textOf } from './document';

const schema = getSchema(extensions(true, () => undefined));
const text = (text: string) => ({ type: 'text', text });
const id = 'a44d4a55-819d-44ae-b359-19154b386797';
describe('discussion anchors', () => {
  it('maps marks, astral characters, hard breaks, links, atoms and empty cells like the server', () => {
    const body = {
      type: 'doc',
      content: [
        {
          type: 'heading',
          attrs: { level: 1 },
          content: [text('🪶'), { ...text('e\u0301'), marks: [{ type: 'bold' }] }]
        },
        {
          type: 'paragraph',
          content: [
            text('A'),
            { type: 'hardBreak' },
            ...['mention', 'issueChip', 'privateImage'].map((type) => ({ type, attrs: { id } }))
          ]
        },
        { type: 'horizontalRule' },
        {
          type: 'table',
          content: [
            {
              type: 'tableRow',
              content: [
                { type: 'tableHeader', content: [{ type: 'paragraph' }] },
                {
                  type: 'tableCell',
                  content: [
                    {
                      type: 'paragraph',
                      content: [
                        {
                          ...text('link'),
                          marks: [{ type: 'link', attrs: { href: 'https://example.test' } }]
                        }
                      ]
                    }
                  ]
                }
              ]
            }
          ]
        }
      ]
    };
    const doc = schema.nodeFromJSON(body);
    doc.check();
    const { characters, positions } = projection(doc);
    const canonical = '🪶e\u0301\nA\n\uFFFC\uFFFC\uFFFC\n\n\nlink';
    expect(characters.join('')).toBe(canonical);
    expect(textOf(body)).toBe(canonical);
    expect(positions).toHaveLength(characters.length + 1);
    expect(passage(doc, 1, 3)).toMatchObject({ start: 0, end: 1, quote: '🪶' });
    expect(passage(doc, 2, 4)).toBeUndefined();
    expect(passage(doc, positions[4], positions.at(-1)!)).toEqual({
      start: 4,
      end: characters.length,
      quote: canonical.slice('🪶e\u0301\n'.length),
      prefix: '🪶e\u0301\n',
      suffix: ''
    });
    expect(passage(doc, positions[9], positions[12])).toBeUndefined();
  });
  it('counts a story block as one empty line, so text after it keeps its place', () => {
    const body = {
      type: 'doc',
      content: [
        { type: 'paragraph', content: [text('Goal')] },
        { type: 'issueChildren', attrs: { id } },
        { type: 'paragraph', content: [text('Notes')] }
      ]
    };
    const doc = schema.nodeFromJSON(body);
    doc.check();
    const { characters, positions } = projection(doc);
    expect(characters.join('')).toBe('Goal\n\nNotes');
    expect(textOf(body)).toBe('Goal\n\nNotes');
    expect(passage(doc, positions[6], positions[11])).toMatchObject({
      start: 6,
      end: 11,
      quote: 'Notes'
    });
    expect(cleanDocument(doc.toJSON())).toEqual(body);
  });
  it('bounds context by code point and skips malformed decorations without touching content', () => {
    const doc = schema.nodeFromJSON(plain('🪶'.repeat(66) + 'ok' + '字'.repeat(67)));
    const before = doc.toJSON();
    expect(passage(doc, 133, 135)).toEqual({
      start: 66,
      end: 68,
      quote: 'ok',
      prefix: '🪶'.repeat(64),
      suffix: '字'.repeat(64)
    });
    const anchors = [
      [-3, 3],
      [2, 2],
      [2, 1],
      [3, 900],
      [1, 1.5],
      [NaN, 2],
      [66, 68]
    ].map(([start, end]) => ({ id, start, end }));
    const marks = highlightsFor(doc, anchors, id).find();
    expect(marks).toHaveLength(1);
    expect(marks[0]).toMatchObject({ from: 133, to: 135 });
    expect(doc.toJSON()).toEqual(before);
  });
  it('keeps exact selectors for identical and overlapping passages and cycles in discussion order', () => {
    const doc = schema.nodeFromJSON(plain('abcdef'));
    const before = doc.toJSON();
    const anchors = [
      { id: 'first', start: 0, end: 4 },
      { id: 'second', start: 0, end: 4 },
      { id: 'third', start: 2, end: 6 }
    ];
    const decorations = highlightsFor(doc, anchors, 'second').find();
    for (const { id } of anchors) {
      expect(decorations).toContainEqual(
        expect.objectContaining({
          type: expect.objectContaining({
            attrs: {
              nodeName: 'span',
              'data-thread': id,
              class: id === 'second' ? 'passage selected' : 'passage'
            }
          })
        })
      );
    }
    const hits = new Set(['third', 'second', 'first']);
    expect(nextThread(anchors, hits)).toBe('first');
    expect(nextThread(anchors, hits, 'first')).toBe('second');
    expect(nextThread(anchors, hits, 'second')).toBe('third');
    expect(nextThread(anchors, hits, 'third')).toBe('first');
    expect(nextThread(anchors, new Set(['second']))).toBe('second');
    expect(doc.toJSON()).toEqual(before);
  });
  it('resolves labels from current authorized data without changing stored atoms', () => {
    let source: EditorSource | undefined;
    const live = getSchema(extensions(true, () => source));
    const mention = live.node('mention', { id });
    const chip = live.node('issueChip', { id });
    const render = (node: typeof chip) => JSON.stringify(node.type.spec.toDOM!(node));
    const grant = (name: string, title: string) =>
      ({
        options: {
          project: { key: 'PROJ' },
          people: [{ id, name }],
          columns: [{ id: 'done', name: 'Shipped', category: 'done', color: 'green', position: 2 }]
        },
        issues: [{ id, key: 'PROJ-1', title, columnId: 'done' }]
      }) as unknown as EditorSource;
    expect(render(mention)).toContain('@Unavailable member');
    expect(render(chip)).toContain('Unavailable issue');
    source = grant('Alex', 'Initial');
    expect(render(mention)).toContain('@Alex');
    expect(render(chip)).toContain('PROJ-1 · Initial');
    expect(render(chip)).toContain('Shipped');
    source = grant('Alexandra', 'Renamed');
    expect(render(mention)).toContain('@Alexandra');
    expect(render(chip)).toContain('PROJ-1 · Renamed');
    source = undefined;
    expect(render(mention)).toContain('@Unavailable member');
    expect(render(chip)).toContain('Unavailable issue');
    expect(mention.toJSON()).toEqual({ type: 'mention', attrs: { id } });
    expect(chip.toJSON()).toEqual({ type: 'issueChip', attrs: { id } });
  });
  it('marks a mentioned agent with its color and only when the project offers it', () => {
    let source: EditorSource | undefined;
    const mention = getSchema(extensions(true, () => source)).node('mention', { id });
    const render = () => JSON.stringify(mention.type.spec.toDOM!(mention));
    const agent = { id, name: 'Calvin', avatarColor: '#465BC9', paused: true };
    source = { options: { people: [], agents: [agent] } } as unknown as EditorSource;
    expect(render()).toContain('@Calvin');
    expect(render()).toContain('mention mention-agent');
    expect(render()).toContain('--agent-color: #465BC9');
    source = { options: { people: [], agents: [] } } as unknown as EditorSource;
    expect(render()).toContain('@Unavailable member');
    expect(render()).not.toContain('mention-agent');
    expect(mention.toJSON()).toEqual({ type: 'mention', attrs: { id } });
  });
  it('stores only authorized references on inline atoms', () => {
    for (const type of ['mention', 'issueChip', 'privateImage']) {
      expect(
        cleanDocument({ type, attrs: { id, url: 'data:...' }, marks: [{ type: 'italic' }] })
      ).toEqual({ type, attrs: { id } });
    }
  });
});
