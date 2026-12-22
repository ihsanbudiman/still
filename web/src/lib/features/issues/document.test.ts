import { describe, expect, it } from 'vitest';
import { emptyDocument, pasted, plain, safeLink, textOf } from './document';
describe('rich text', () => {
  it('keeps M1 paragraph boundaries including empty lines', () => {
    expect(textOf(plain('one\r\n\r\ntwo\r'))).toBe('one\n\ntwo\n');
    expect(textOf(plain('<img src=bad>'))).toBe('<img src=bad>');
    expect(emptyDocument(plain())).toBe(true);
    expect(emptyDocument({ type: 'doc', content: [{ type: 'horizontalRule' }] })).toBe(false);
  });
  it('matches the server’s projection of nested blocks, marks and hard breaks', () => {
    const text = (value: string) => ({ type: 'text', text: value });
    const body = {
      type: 'doc',
      content: [
        { type: 'heading', attrs: { level: 2 }, content: [text('Notes')] },
        { type: 'horizontalRule' },
        {
          type: 'bulletList',
          content: [
            {
              type: 'listItem',
              content: [
                {
                  type: 'paragraph',
                  content: [
                    { ...text('One'), marks: [{ type: 'bold' }] },
                    { type: 'hardBreak' },
                    text('Two')
                  ]
                }
              ]
            }
          ]
        },
        { type: 'codeBlock', content: [text('A\nB')] }
      ]
    };
    expect(textOf(body)).toBe('Notes\n\nOne\nTwo\nA\nB');
  });
  it('normalizes formatting from clipboard content without changing text', () => {
    const text = {
      type: 'text',
      text: 'visit',
      marks: [
        { type: 'link', attrs: { href: 'https://example.org', class: 'hidden', target: 'bad' } }
      ]
    };
    expect(pasted(text)).toEqual({
      ...text,
      marks: [{ type: 'link', attrs: { href: 'https://example.org' } }]
    });
    expect(
      pasted({ ...text, marks: [{ type: 'link', attrs: { href: 'data:text/html' } }] }).marks
    ).toEqual([]);
    expect(pasted({ type: 'orderedList', attrs: { start: 0 } }).attrs).toEqual({ start: 1 });
    expect(pasted({ type: 'codeBlock', attrs: { language: 'not supported' } }).attrs).toEqual({
      language: null
    });
  });
  it('only accepts safe HTTP(S) links', () => {
    expect(safeLink('https://example.org/path?query=term#section')).toBe(true);
    expect(safeLink('http://example.org')).toBe(true);
    for (const href of [
      'javascript:alert(1)',
      'data:text/plain,x',
      '/relative',
      '//host',
      'http://name:pass@host',
      'http://@host',
      'http:///host',
      'https://a b',
      'https://a\\b',
      'https://example.org/' + 'é'.repeat(1050)
    ])
      expect(safeLink(href)).toBe(false);
  });
});
