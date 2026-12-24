import { describe, expect, it } from 'vitest';
import type { DocSummary, IssueComment } from '$lib/api/client';
import { plain, textOf } from '../issues/document';
import {
  headings,
  inlineInput,
  issueSeed,
  pageTree,
  possibleParents,
  threadHighlights
} from './pages';
import { templates } from './templates';

const person = { id: 'person', name: 'Editor' };
function page(id: string, parentId: string | null = null): DocSummary {
  return {
    id,
    parentId,
    title: id,
    projectId: 'project',
    projectKey: 'DEMO',
    version: 1,
    creator: person,
    editor: person,
    createdAt: '',
    updatedAt: ''
  };
}

describe('page directory', () => {
  it('keeps partial branches visible and joins them when a later page includes the parent', () => {
    const child = page('child', 'parent');
    const nested = page('nested', 'child');
    const parent = page('parent');
    const partial = pageTree([child, nested]);
    expect(partial.children.get(null)).toEqual([child]);
    const tree = pageTree([child, nested, nested, parent]);
    expect(tree.children.get(null)).toEqual([parent]);
    expect(tree.children.get('parent')).toEqual([child]);
    expect(tree.children.get('child')).toEqual([nested]);
  });
  it('excludes the moving page and its descendants even with an incomplete directory', () => {
    const candidates = [page('child', 'moving'), page('leaf', 'child'), page('valid')];
    expect(possibleParents(candidates, 'moving')).toEqual([page('valid')]);
    expect(possibleParents([...candidates, page('moving')], 'moving')).toEqual([page('valid')]);
  });
  it('does not offer a parent on the last level', () => {
    const chain = Array.from({ length: 16 }, (_, i) => page(String(i), i ? String(i - 1) : null));
    expect(possibleParents(chain, 'moving')).toEqual(chain.slice(0, 15));
  });
});

describe('rich page templates and outline', () => {
  it('creates independent editable JSON for all five templates', () => {
    expect(templates.map((t) => t.name)).toEqual([
      'Blank page',
      'Meeting notes',
      'Decision',
      'Product requirements',
      'Retrospective'
    ]);
    for (const template of templates) expect(template.body()).not.toBe(template.body());
    expect(templates[0].body()).toEqual(plain());
    expect(textOf(templates[2].body())).toContain('Option\nBenefits\nDrawbacks');
    expect(headings(templates[3].body()).map((entry) => entry.label)).toEqual([
      'Goal',
      'In scope',
      'Not in scope',
      'Open questions'
    ]);
  });
  it('keeps heading indexes stable through duplicate, empty and nested headings', () => {
    const heading = {
      type: 'heading',
      attrs: { level: 2 },
      content: [{ type: 'text', text: 'Notes' }]
    };
    expect(
      headings({
        type: 'doc',
        content: [
          heading,
          { type: 'blockquote', content: [{ type: 'heading', attrs: { level: 3 } }] },
          heading
        ]
      })
    ).toEqual([
      { label: 'Notes', nested: false },
      { label: 'Untitled section', nested: true },
      { label: 'Notes', nested: false }
    ]);
  });
});

describe('issue from selected text', () => {
  const at = (quote: string) => ({ start: 2, end: 9, quote, prefix: '', suffix: '' });
  it('titles the issue with the first line and quotes everything with a link', () => {
    const seed = issueSeed(
      page('a'),
      at('\n Fix  the \uFFFC login\nIt loops'),
      'https://still.test'
    );
    expect(seed.title).toBe('Fix the login');
    expect(textOf(seed.body)).toBe('Fix the login\nIt loops\nFrom a');
    expect(JSON.stringify(seed.body)).toContain('"https://still.test/docs/a"');
    expect(seed.id).toBe('a/1/2/9');
  });
  it('shortens a long title without splitting a character', () => {
    const { title } = issueSeed(page('a'), at('🍎'.repeat(300)), 'https://still.test');
    expect(title).toBe('🍎'.repeat(127) + '…');
  });
  it('leaves the title empty when only an image is selected', () => {
    const seed = issueSeed(page('a'), at('\uFFFC'), 'https://still.test');
    expect(seed.title).toBe('');
    expect(textOf(seed.body)).toBe('From a');
  });
});

describe('inline discussions', () => {
  const passage = { start: 1, end: 4, quote: '🍌\n\uFFFC', prefix: 'a', suffix: 'b' };
  const text = 'a🍌\n\uFFFCb';
  const body = plain('Please explain');
  it('posts only a versioned Unicode quote, context and separate comment body', () => {
    const input = inlineInput(text, 7, passage, body);
    expect(input).toEqual({ ...passage, sourceVersion: 7, body });
    expect(inlineInput('different', 8, passage, body)).toBeUndefined();
    expect(inlineInput(text, 7, { ...passage, start: -1 }, body)).toBeUndefined();
  });
  it('bounds the context and selected length by code points, not UTF-16 units', () => {
    const quote = '🍎'.repeat(2048);
    const side = '😄'.repeat(70);
    const input = inlineInput(
      side + quote + side,
      1,
      { ...passage, start: 70, end: 2118, quote },
      body
    );
    expect(input?.prefix).toBe('😄'.repeat(64));
    expect(input?.suffix).toBe(input?.prefix);
    expect(
      inlineInput(
        side + quote + side,
        1,
        { ...passage, start: 70, end: 2119, quote: quote + '😄' },
        body
      )
    ).toBeUndefined();
  });
  it('never guesses ambiguous placements or decorates a mismatched read', () => {
    const anchor = { ...passage, sourceVersion: 7, placementVersion: 7, resolved: false };
    const comment: IssueComment = {
      id: 'unplaced',
      issueId: '',
      docId: 'doc',
      body,
      author: person,
      createdAt: '',
      editedAt: null,
      version: 1,
      anchor
    };
    const placed = {
      ...comment,
      id: 'placed',
      anchor: { ...anchor, currentStart: 0, currentEnd: 3 }
    };
    const resolved = { ...placed, id: 'resolved', anchor: { ...placed.anchor, resolved: true } };
    const threads = [
      comment,
      placed,
      resolved,
      { ...placed, id: 'retained', deleted: true, replyCount: 1 }
    ];
    // The server may place a comment on text edited after it was written.
    expect(threadHighlights(text, threads, 7)).toHaveLength(2);
    expect(threadHighlights(text, threads, 8)).toEqual([]);
    expect(threadHighlights('ab', threads, 7)).toEqual([]);
    expect(threadHighlights(passage.quote.repeat(2), threads, 8)).toEqual([]);
    expect(threadHighlights(passage.quote.repeat(2), threads, 7)).toEqual([
      { id: 'placed', start: 0, end: 3 },
      { id: 'retained', start: 0, end: 3 }
    ]);
    expect(threadHighlights(passage.quote, threads, 7, 'resolved')).toHaveLength(3);
  });
});
