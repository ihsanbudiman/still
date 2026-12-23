import { QueryClient, QueryObserver } from '@tanstack/svelte-query';
import { describe, expect, it } from 'vitest';
import { ApiError } from '$lib/api/client';
import { sessionCache } from './session-cache';

const scope = ['test-workspace', 'test-user'];
const chart = [...scope, 'burndown', 'p', 's', 'unit=points'];
const timeline = [...scope, 'timeline', 'p'];
const client = (inbox = false) =>
  new QueryClient({
    queryCache: sessionCache(
      scope,
      () => {},
      () => inbox
    ),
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
  it('retires both directories and ignores a late refresh after a project settings denial', async () => {
    const c = client();
    const directory = [...scope, 'projects'];
    const admin = [...scope, 'admin', 'projects'];
    const p = { id: 'p' };
    c.setQueryData(directory, [p]);
    c.setQueryData(admin, { items: [{ project: p }] });
    let release!: (value: { id: string }[]) => void;
    const wait = new Promise<{ id: string }[]>((resolve) => {
      release = resolve;
    });
    const observer = new QueryObserver(c, { queryKey: directory, queryFn: () => wait });
    const detach = observer.subscribe(() => {});
    expect(c.getQueryState(directory)?.fetchStatus).toBe('fetching');
    await expect(
      c.fetchQuery({
        queryKey: [...scope, 'projectSettings', 'p'],
        queryFn: () => Promise.reject(denied)
      })
    ).rejects.toBe(denied);
    release([p]);
    await wait;
    await Promise.resolve();
    expect(c.getQueryData(directory)).toBeUndefined();
    expect(c.getQueryState(directory)?.error).toBe(denied);
    expect(c.getQueryData(admin)).toBeUndefined();
    detach();
    c.clear();
  });
  it.each(['empty', 'offline', 'retained'])(
    'rechecks the directory once for an open Inbox after denial (%s)',
    async (result) => {
      const c = client(true);
      const directory = [...scope, 'projects'];
      const original = [{ id: 'p' }];
      c.setQueryData(directory, original);
      let reads = 0;
      const old = Promise.withResolvers<typeof original>();
      const fresh = Promise.withResolvers<typeof original>();
      const list = new QueryObserver(c, {
        queryKey: directory,
        queryFn: () => (++reads === 1 ? old.promise : fresh.promise)
      });
      const detach = list.subscribe(() => {});
      const observe = (variant: string) =>
        new QueryObserver(c, {
          queryKey: [...scope, 'inbox', null, variant],
          queryFn: async () => 'visible only'
        }).subscribe(() => {});
      const detachSidebar = observe('count');
      const detachInbox = observe('page');
      const deny = () =>
        expect(
          c.fetchQuery({
            queryKey: [...scope, 'issueOptions', 'p'],
            queryFn: () => Promise.reject(denied)
          })
        ).rejects.toBe(denied);
      await deny();
      detachInbox();
      expect(reads).toBe(2);
      old.resolve(original);
      await old.promise;
      await Promise.resolve();
      expect(list.getCurrentResult()).toMatchObject({ status: 'pending', data: undefined });
      const refresh = list.getCurrentQuery().promise;
      if (result === 'offline') {
        fresh.reject(new Error('offline'));
        await expect(refresh).rejects.toThrow('offline');
        expect(c.getQueryData(directory)).toBeUndefined();
      } else {
        const projects = result === 'empty' ? [] : original;
        fresh.resolve(projects);
        await refresh;
        expect(c.getQueryData(directory)).toEqual(projects);
        if (result === 'retained') {
          // A repeated denial from the same shell cannot start a fetch loop.
          await deny();
          expect(c.getQueryState(directory)?.error).toBe(denied);
          expect(c.getQueryData(directory)).toBeUndefined();
        }
      }
      expect(reads).toBe(2);
      detachSidebar();
      detach();
      c.clear();
    }
  );
  it('can recover a later Inbox denial after the original project becomes accessible again', async () => {
    const c = client(true);
    const projects = [...scope, 'projects'];
    const options = [...scope, 'issueOptions', 'p'];
    let reads = 0;
    const directory = new QueryObserver(c, {
      queryKey: projects,
      queryFn: async () => {
        reads++;
        return [{ id: 'p' }];
      }
    });
    const detach = directory.subscribe(() => {});
    await directory.getCurrentQuery().promise;
    for (const count of [2, 3]) {
      await expect(
        c.fetchQuery({
          queryKey: options,
          queryFn: async () => {
            throw denied;
          }
        })
      ).rejects.toBe(denied);
      await directory.getCurrentQuery().promise;
      expect(reads).toBe(count);
      await c.fetchQuery({ queryKey: options, queryFn: async () => 'accessible again' });
    }
    detach();
    c.clear();
  });

  it('only rearms Inbox recovery when the denied request itself succeeds', async () => {
    const c = client(true);
    let reads = 0;
    const directory = new QueryObserver(c, {
      queryKey: [...scope, 'projects'],
      queryFn: async () => {
        reads++;
        return [{ id: 'p' }];
      }
    });
    const detach = directory.subscribe(() => {});
    await directory.getCurrentQuery().promise;
    const links = [...scope, 'docTree', 'p', 'links', 'page=1'];
    const deny = (queryKey = links) =>
      expect(
        c.fetchQuery({
          queryKey,
          queryFn: async () => {
            throw denied;
          }
        })
      ).rejects.toBe(denied);
    await deny();
    await directory.getCurrentQuery().promise;
    expect(reads).toBe(2);
    await deny([...scope, 'docTree', 'p', 'directory', '']);
    expect(reads).toBe(2);
    expect(directory.getCurrentResult()).toMatchObject({ status: 'error', error: denied });
    for (const queryKey of [
      [...scope, 'issueOptions', 'p'],
      [...scope, 'docTree', 'p', 'links', 'page=2']
    ]) {
      await c.fetchQuery({ queryKey, queryFn: async () => 'unrelated success' });
    }
    await deny();
    expect(reads).toBe(2);
    expect(directory.getCurrentResult()).toMatchObject({ status: 'error', error: denied });
    await directory.refetch();
    await c.fetchQuery({ queryKey: links, queryFn: async () => 'visible again' });
    await deny();
    await directory.getCurrentQuery().promise;
    expect(reads).toBe(4);
    detach();
    c.clear();
  });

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
  it.each([true, false])(
    'shares revoked grants across the two directories (admin last: %s)',
    async (adminLast) => {
      const c = client();
      const normal = [...scope, 'projects'];
      const admin = [...scope, 'admin', 'projects'];
      const populate = async (asAdmin: boolean, ids: string[]) => {
        const projects = ids.map((id) => ({ id }));
        return c.fetchQuery({
          queryKey: asAdmin ? admin : normal,
          queryFn: async () =>
            asAdmin ? { items: projects.map((project) => ({ project })) } : projects
        });
      };
      await populate(!adminLast, ['p', 'other']);
      c.setQueryData(chart, 'private');
      c.setQueryData([...scope, 'board', 'other'], 'available');
      await populate(adminLast, ['other']);
      expect(c.getQueryData(chart)).toBeUndefined();
      expect(c.getQueryData(adminLast ? normal : admin)).toBeUndefined();
      expect(c.getQueryData([...scope, 'board', 'other'])).toBe('available');
      c.clear();
    }
  );
  it.each(['denial', 'directory'])(
    'retires cross-project results after a project %s',
    async (source) => {
      const c = client();
      const directory = [...scope, 'projects'];
      await c.fetchQuery({
        queryKey: directory,
        queryFn: async () => [{ id: 'p' }, { id: 'visible' }]
      });
      const mixed = [
        [...scope, 'admin', 'audit', 'all', 'cursor'],
        [...scope, 'inbox', null, 'count'],
        [...scope, 'inbox', null, 'page', true],
        [...scope, 'search', null, 'plan']
      ];
      const other = [
        [...scope, 'admin', 'people'],
        [...scope, 'search', 'visible', 'links', 'plan']
      ];
      for (const key of mixed) c.setQueryData(key, 'old project data');
      for (const key of other) c.setQueryData(key, 'visible');
      const delayed = Promise.withResolvers<string>();
      const current = Promise.withResolvers<string>();
      const active = mixed.map((queryKey) => {
        let reads = 0;
        const observer = new QueryObserver(c, {
          queryKey,
          queryFn: () => (++reads === 1 ? delayed.promise : current.promise)
        });
        const detach = observer.subscribe(() => {});
        expect(c.getQueryState(queryKey)?.fetchStatus).toBe('fetching');
        return { detach, observer };
      });
      if (source === 'denial') {
        await expect(
          c.fetchQuery({ queryKey: timeline, queryFn: () => Promise.reject(denied) })
        ).rejects.toBe(denied);
      } else {
        await c.fetchQuery({ queryKey: directory, queryFn: async () => [{ id: 'visible' }] });
      }
      delayed.resolve('before the change');
      await delayed.promise;
      await Promise.resolve();
      for (const key of mixed) expect(c.getQueryData(key)).toBeUndefined();
      for (const key of other) expect(c.getQueryData(key)).toBe('visible');
      current.resolve('remaining authorized results');
      await current.promise;
      await Promise.resolve();
      for (const { observer, detach } of active) {
        expect(observer.getCurrentResult()).toMatchObject({
          status: 'success',
          data: 'remaining authorized results'
        });
        detach();
      }
      c.clear();
    }
  );

  it('preserves transiently stale reads and does not close a board for one missing issue', async () => {
    const c = client();
    const board = [...scope, 'board', 'p', 'b'];
    c.setQueryData(board, 'current board');
    c.setQueryData([...scope, 'projects'], [{ id: 'p' }]);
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
    expect(c.getQueryData([...scope, 'projects'])).toEqual([{ id: 'p' }]);
    expect(c.getQueryData(chart)).toBeUndefined();
    detach();
    c.clear();
  });
});
