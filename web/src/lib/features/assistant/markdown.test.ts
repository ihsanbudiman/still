import { describe, expect, it } from 'vitest';
import { parseMarkdown, type Block, type InlineNode } from './markdown';

function inlineOf(block: Block): InlineNode[] {
  if (block.type === 'paragraph' || block.type === 'heading') return block.children;
  return [];
}

function flattenInline(nodes: InlineNode[]): InlineNode[] {
  const result: InlineNode[] = [];
  for (const node of nodes) {
    result.push(node);
    if (node.type === 'strong' || node.type === 'em' || node.type === 'link')
      result.push(...flattenInline(node.children));
  }
  return result;
}

function textOf(nodes: InlineNode[]): string {
  return flattenInline(nodes)
    .map((node) => {
      if (node.type === 'text' || node.type === 'code') return node.text;
      if (node.type === 'issue') return node.key;
      return '';
    })
    .join('');
}

describe('parseMarkdown', () => {
  it('parses headings, paragraphs, nested lists, quotes, code, tables and rules', () => {
    const blocks = parseMarkdown(
      '# Heading **bold**\n\n' +
        'Paragraph with **bold** and *italic* and `code` and [link](/p/WAR/board) and WAR-12.\n\n' +
        '- one\n  - nested\n- two\n\n' +
        '1. first\n2. second\n\n' +
        '> quoted **text**\n\n' +
        '```ts\nconst x = 1;\n```\n\n' +
        '| Name | Value |\n| :--- | ---: |\n| A | 1 |\n\n' +
        '---\n'
    );
    expect(blocks.map((block) => block.type)).toEqual([
      'heading',
      'paragraph',
      'list',
      'list',
      'blockquote',
      'code',
      'table',
      'rule'
    ]);
    expect(blocks[0]).toMatchObject({
      type: 'heading',
      level: 1,
      children: [
        { type: 'text', text: 'Heading ' },
        { type: 'strong', children: [{ type: 'text', text: 'bold' }] }
      ]
    });
    expect(inlineOf(blocks[1])).toEqual(
      expect.arrayContaining([
        { type: 'strong', children: [{ type: 'text', text: 'bold' }] },
        { type: 'em', children: [{ type: 'text', text: 'italic' }] },
        { type: 'code', text: 'code' },
        { type: 'link', href: '/p/WAR/board', children: [{ type: 'text', text: 'link' }] },
        { type: 'issue', key: 'WAR-12', href: '/issue/WAR-12' }
      ])
    );
    const unordered = blocks[2];
    if (unordered.type !== 'list') throw new Error('expected list');
    expect(unordered.ordered).toBe(false);
    expect(unordered.items).toHaveLength(2);
    expect(unordered.items[0].children.map((block) => block.type)).toEqual(['paragraph', 'list']);
    const nested = unordered.items[0].children[1];
    if (nested.type !== 'list') throw new Error('expected nested list');
    expect(nested.items[0].children[0]).toMatchObject({
      type: 'paragraph',
      children: [{ type: 'text', text: 'nested' }]
    });
    const ordered = blocks[3];
    if (ordered.type !== 'list') throw new Error('expected ordered list');
    expect(ordered.ordered).toBe(true);
    expect(ordered.start).toBe(1);
    expect(ordered.items).toHaveLength(2);
    expect(blocks[4]).toMatchObject({
      type: 'blockquote',
      children: [
        {
          type: 'paragraph',
          children: [
            { type: 'text', text: 'quoted ' },
            { type: 'strong', children: [{ type: 'text', text: 'text' }] }
          ]
        }
      ]
    });
    expect(blocks[5]).toEqual({ type: 'code', language: 'ts', text: 'const x = 1;' });
    expect(blocks[6]).toMatchObject({
      type: 'table',
      align: ['left', 'right'],
      header: [[{ type: 'text', text: 'Name' }], [{ type: 'text', text: 'Value' }]],
      rows: [[[{ type: 'text', text: 'A' }], [{ type: 'text', text: '1' }]]]
    });
    expect(blocks[7]).toEqual({ type: 'rule' });
  });

  it('handles CRLF and unfinished streaming markdown safely', () => {
    expect(parseMarkdown('```js\r\nconst a = 1;\r\nconst b = 2;')).toEqual([
      { type: 'code', language: 'js', text: 'const a = 1;\nconst b = 2;' }
    ]);
    const half = parseMarkdown('Before [label](https://evil.example/path');
    expect(half).toHaveLength(1);
    expect(flattenInline(inlineOf(half[0])).some((node) => node.type === 'link')).toBe(false);
    expect(textOf(inlineOf(half[0]))).toContain('[label](https://evil.example/path');
    const bold = parseMarkdown('**bold');
    expect(bold).toEqual([{ type: 'paragraph', children: [{ type: 'text', text: '**bold' }] }]);
    const partialTable = parseMarkdown('| a | b |\n| --- |');
    expect(partialTable[0].type).toBe('paragraph');
  });

  it('renders images as plain text and never as links', () => {
    const blocks = parseMarkdown('![chart](https://evil.example/chart.png)');
    const nodes = flattenInline(inlineOf(blocks[0]));
    expect(nodes).toEqual([{ type: 'text', text: 'chart' }]);
    const empty = parseMarkdown('![](https://evil.example/x.png)');
    expect(textOf(inlineOf(empty[0]))).toBe('https://evil.example/x.png');
  });

  it('only makes same-origin relative app paths clickable', () => {
    const blocks = parseMarkdown('[Issue](/issue/WAR-12?x=1#frag)');
    expect(inlineOf(blocks[0])).toEqual([
      {
        type: 'link',
        href: '/issue/WAR-12?x=1#frag',
        children: [{ type: 'text', text: 'Issue' }]
      }
    ]);
  });

  it.each([
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    '//evil.example/path',
    '/\\evil.example',
    '/%2f%2fevil.example',
    '%2f%2fevil.example',
    '/%5cevil.example',
    'https://user:pass@evil.example/path',
    'https://user@evil.example/path',
    'https://evil.example/\tfoo',
    'https://evil.example/\nfoo',
    '/\tevil.example',
    '/%0aevil.example',
    '/%0devil.example',
    '/%2e%2e//evil.example',
    '/..//evil.example'
  ])('keeps hostile link %s as non-clickable text showing label and URL', (url) => {
    const blocks = parseMarkdown(`[label](${url})`);
    const nodes = flattenInline(inlineOf(blocks[0]));
    expect(nodes.some((node) => node.type === 'link')).toBe(false);
    const text = textOf(inlineOf(blocks[0]));
    expect(text).toContain('label');
    expect(text).toContain(url);
  });

  it('turns issue keys outside code into issue links and leaves code alone', () => {
    const blocks = parseMarkdown(
      'See WAR-12, AB-3 and `WAR-13` and [WAR-14](https://evil.example).\n\n' +
        '```\nWAR-15\n```\n\n' +
        'WAR-12-extra WAR-0 WAR-01 /issue/WAR-16'
    );
    const first = flattenInline(inlineOf(blocks[0]));
    expect(first).toEqual(
      expect.arrayContaining([
        { type: 'issue', key: 'WAR-12', href: '/issue/WAR-12' },
        { type: 'issue', key: 'AB-3', href: '/issue/AB-3' },
        { type: 'code', text: 'WAR-13' }
      ])
    );
    expect(first.filter((node) => node.type === 'issue')).toHaveLength(2);
    expect(blocks[1]).toEqual({ type: 'code', language: '', text: 'WAR-15' });
    expect(flattenInline(inlineOf(blocks[2])).some((node) => node.type === 'issue')).toBe(false);
  });

  it('limits nesting and stays fast on hostile input', () => {
    const started = performance.now();
    const deep = parseMarkdown('> '.repeat(200) + 'deep');
    expect(deep[0].type).toBe('blockquote');
    const brackets = parseMarkdown('['.repeat(20000) + ']'.repeat(20000));
    expect(brackets.length).toBe(1);
    const stars = parseMarkdown('*'.repeat(50000));
    expect(stars.length).toBe(1);
    const links = parseMarkdown('['.repeat(10000) + '](x)');
    expect(links.length).toBe(1);
    expect(performance.now() - started).toBeLessThan(2000);
  });
});
