import { afterEach, expect, it, vi } from 'vitest';
import {
  ApiError,
  PreviousSessionError,
  retirePendingSession,
  getVersion,
  type Version,
  createIssue,
  getIssue,
  getMe,
  logout,
  moveIssue
} from './client';

it('requests the same-origin version using the supplied fetch and signal', async () => {
  const version: Version = { name: 'Still', version: 'dev', apiVersion: 'v1' };
  const { signal } = new AbortController();
  const result = await getVersion(async (path, options) => {
    expect(path).toBe('/api/v1/version');
    expect(options?.signal).toBe(signal);
    expect(new Headers(options?.headers).get('Accept')).toBe('application/json');
    return Response.json(version);
  }, signal);
  expect(result).toEqual(version);
});

it('preserves structured API errors without displaying non-JSON gateway errors', async () => {
  const body = { code: 'not_found', message: 'Not found.' };
  await expect(getVersion(async () => Response.json(body, { status: 404 }))).rejects.toMatchObject({
    status: 404,
    body
  });
  await expect(
    getVersion(async () => new Response('gateway details', { status: 502 }))
  ).rejects.toThrow(
    new ApiError(502, { code: 'request_failed', message: 'Request failed (HTTP 502).' })
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

it('sends explicit retry keys without redirecting or caching authenticated operations', async () => {
  const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => Response.json({}));
  vi.stubGlobal('fetch', fetcher);
  const move = {
    columnId: 'working',
    expectedPositionVersion: 2,
    beforeId: 'anchor',
    beforePositionVersion: 3
  };
  const create = { columnId: 'todo', title: 'Synthetic issue', assigneeId: null };
  await createIssue('WR', create, 'create-key');
  await moveIssue('issue', move, 'move-key');
  await moveIssue('issue', move, 'move-key');
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual([
    '/api/v1/projects/WR/issues',
    '/api/v1/issues/issue/move',
    '/api/v1/issues/issue/move'
  ]);
  for (const [index, [, options]] of fetcher.mock.calls.entries()) {
    expect(options).toMatchObject({
      method: 'POST',
      credentials: 'same-origin',
      redirect: 'error',
      cache: 'no-store'
    });
    const headers = new Headers(options?.headers);
    expect(headers.get('Idempotency-Key')).toBe(index === 0 ? 'create-key' : 'move-key');
    expect(headers.get('Content-Type')).toBe('application/json');
    expect(JSON.parse(String(options?.body))).toEqual(index === 0 ? create : move);
  }
});

it('propagates 409 position conflicts and 401 expiry without automatic retries', async () => {
  const conflict = {
    code: 'stale_position',
    message: 'Card moved',
    current: { positionVersion: 2 }
  };
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json(conflict, { status: 409 }))
    .mockResolvedValueOnce(
      Response.json({ code: 'unauthorized', message: 'Sign in' }, { status: 401 })
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetcher);
  await expect(
    moveIssue('one', { columnId: 'two', expectedPositionVersion: 1 }, 'one-key')
  ).rejects.toMatchObject({ status: 409, body: conflict });
  await expect(getMe()).rejects.toMatchObject({ status: 401, body: { code: 'unauthorized' } });
  await expect(logout()).resolves.toBeUndefined();
  expect(fetcher).toHaveBeenCalledTimes(3);
});

it('keeps user-supplied path segments inside the resource route', async () => {
  const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => Response.json({}));
  vi.stubGlobal('fetch', fetcher);
  await getIssue('WR/space?#', 19);
  expect(fetcher.mock.calls[0][0]).toBe('/api/v1/projects/WR%2Fspace%3F%23/issues/19');
  await expect(getIssue('..', 1)).rejects.toThrow('Invalid route parameter');
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it('keeps a late 401 separate from expiry of the currently verified session', async () => {
  const response = Promise.withResolvers<Response>();
  const old = getVersion(() => response.promise);
  retirePendingSession();
  const deny = () =>
    Response.json({ code: 'unauthorized', message: 'Sign in again.' }, { status: 401 });
  response.resolve(deny());
  await expect(old).rejects.toBeInstanceOf(PreviousSessionError);
  await expect(getVersion(async () => deny())).rejects.toMatchObject({ status: 401 });
  const missing = Promise.withResolvers<Response>();
  const scoped = getVersion(() => missing.promise);
  retirePendingSession();
  missing.resolve(Response.json({ code: 'not_found', message: 'Not found.' }, { status: 404 }));
  await expect(scoped).rejects.toMatchObject({ status: 404 });
});
