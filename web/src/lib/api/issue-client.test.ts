import { afterEach, expect, it, vi } from 'vitest';
import {
  bulkIssues,
  createComment,
  deleteIssue,
  duplicateIssue,
  editIssue,
  getIssueView,
  restoreBatch,
  saveBody,
  searchIssues
} from './client';

afterEach(() => {
  vi.unstubAllGlobals();
});

it('keeps repeated filter values and safely encodes literal searches', async () => {
  const fetcher = vi.fn<typeof fetch>(async () => Response.json({}));
  vi.stubGlobal('fetch', fetcher);
  const query = new URLSearchParams();
  query.append('type', 'story');
  query.append('type', 'bug');
  query.set('q', '% + cat/猫');
  const signal = new AbortController().signal;
  await getIssueView('AA', query, signal);
  await searchIssues(query, signal);
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual([
    '/api/v1/projects/AA/issue-view?' + query,
    '/api/v1/search?' + query
  ]);
  for (const [, init] of fetcher.mock.calls) {
    expect(init?.signal).toBe(signal);
    expect(init?.method).toBe('GET');
  }
});

it('sends expected values, nulls, body versions and list operations with distinct action keys', async () => {
  const fetcher = vi.fn<typeof fetch>(async () => Response.json({}));
  vi.stubGlobal('fetch', fetcher);
  const body = {
    type: 'doc',
    content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Saved' }] }]
  };
  const edit = {
    changes: [{ field: 'points' as const, expected: 0, value: null }],
    addLabelIds: ['x']
  };
  await editIssue('item', edit, 'e');
  await saveBody('item', { expectedBodyVersion: 2, body }, 'b');
  await duplicateIssue('item', 'd');
  await deleteIssue('item', 'x');
  await restoreBatch('batch', 'u');
  await bulkIssues('AA', { action: 'edit', items: [{ id: 'item', edit }] }, 'm');
  await createComment('item', { body }, 'c');
  expect(
    fetcher.mock.calls.map(([url, init]) => [
      init?.method,
      url,
      new Headers(init?.headers).get('Idempotency-Key'),
      JSON.parse(init?.body as string)
    ])
  ).toEqual([
    ['PATCH', '/api/v1/issues/item', 'e', edit],
    ['PUT', '/api/v1/issues/item/body', 'b', { expectedBodyVersion: 2, body }],
    ['POST', '/api/v1/issues/item/duplicate', 'd', {}],
    ['DELETE', '/api/v1/issues/item', 'x', {}],
    ['POST', '/api/v1/delete-batches/batch/restore', 'u', {}],
    [
      'POST',
      '/api/v1/projects/AA/issues/bulk',
      'm',
      { action: 'edit', items: [{ id: 'item', edit }] }
    ],
    ['POST', '/api/v1/issues/item/comments', 'c', { body }]
  ]);
});
