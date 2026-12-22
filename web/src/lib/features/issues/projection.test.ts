import { describe, expect, it } from 'vitest';
import { getSchema } from '@tiptap/core';
import { extensions } from './extensions';
import { highlightsFor, passage, projection } from './projection';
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
  it('stores only authorized references on inline atoms', () => {
    for (const type of ['mention', 'issueChip', 'privateImage']) {
      expect(
        cleanDocument({ type, attrs: { id, url: 'data:...' }, marks: [{ type: 'italic' }] })
      ).toEqual({ type, attrs: { id } });
    }
  });
});
