import { QueryClient, QueryObserver } from '@tanstack/svelte-query';
import { describe, expect, it } from 'vitest';
import { ApiError } from '$lib/api/client';
import { sessionCache } from './session-cache';

const scope = ['test-workspace', 'test-user'];
const chart = [...scope, 'burndown', 'p', 's', 'unit=points'];
const timeline = [...scope, 'timeline', 'p'];
const client = () =>
  new QueryClient({
    queryCache: sessionCache(scope, () => {}),
    defaultOptions: { queries: { retry: false } }
  });
const denied = new ApiError(404, { code: 'not_found', message: 'Not found.' });

describe('session snapshot eviction', () => {
  it.each(['timeline', 'projectSettings'])(
    'discards active and inactive views and late results for a denied %s read',
    async (kind) => {
      const c = client();
      c.setQueryData(chart, 'cached chart');
      c.setQueryData([...scope, 'timeline', 'other'], 'unrelated');
      const options = [...scope, 'issueOptions', 'p'];
      c.setQueryData(options, 'private directory');
      let release!: (value: string) => void;
      const wait = new Promise<string>((resolve) => {
        release = resolve;
      });
      const observer = new QueryObserver(c, { queryKey: options, queryFn: () => wait });
      const detach = observer.subscribe(() => {});
      expect(c.getQueryState(options)?.fetchStatus).toBe('fetching');
      await expect(
        c.fetchQuery({ queryKey: [...scope, kind, 'p'], queryFn: () => Promise.reject(denied) })
      ).rejects.toBe(denied);
      release('late directory');
      await wait;
      await Promise.resolve();
      expect(c.getQueryData(chart)).toBeUndefined();
      expect(c.getQueryData(options)).toBeUndefined();
      expect(c.getQueryState(options)?.status).toBe('error');
      expect(c.getQueryData([...scope, 'timeline', 'other'])).toBe('unrelated');
      detach();
      c.clear();
    }
  );
  it('invalidates inactive project snapshots when membership disappears from the directory', async () => {
    const c = client();
    const directory = [...scope, 'projects'];
    const projects = (ids: string[]) =>
      c.fetchQuery({ queryKey: directory, queryFn: async () => ids.map((id) => ({ id })) });
    await projects(['p', 'other']);
    c.setQueryData(chart, 'cached chart');
    c.setQueryData([...scope, 'timeline', 'other'], 'unrelated');
    await projects(['other']);
    expect(c.getQueryData(chart)).toBeUndefined();
    expect(c.getQueryData([...scope, 'timeline', 'other'])).toBe('unrelated');
    c.clear();
  });
  it('preserves transiently stale reads and does not close a board for one missing issue', async () => {
    const c = client();
    const board = [...scope, 'board', 'p', 'b'];
    c.setQueryData(board, 'current board');
    c.setQueryData(chart, 'cached chart');
    const observer = new QueryObserver(c, {
      queryKey: board,
      queryFn: async () => 'current board',
      staleTime: Infinity
    });
    const detach = observer.subscribe(() => {});
    await expect(
      c.fetchQuery({ queryKey: timeline, queryFn: () => Promise.reject(new Error('offline')) })
    ).rejects.toThrow('offline');
    expect(c.getQueryData(chart)).toBe('cached chart');
    await expect(
      c.fetchQuery({ queryKey: [...scope, 'issue', 'p', 7], queryFn: () => Promise.reject(denied) })
    ).rejects.toBe(denied);
    expect(c.getQueryData(board)).toBe('current board');
    expect(c.getQueryData(chart)).toBeUndefined();
    detach();
    c.clear();
  });
});
