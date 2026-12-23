import { afterEach, expect, it, vi } from 'vitest';
import { PendingAccountChange } from './session-changes';
import {
  ApiError,
  PreviousSessionError,
  retirePendingSession,
  verifySession,
  onSessionDenied,
  changePassword,
  getVersion,
  type Version,
  createIssue,
  getIssue,
  getMe,
  listProjects,
  getAdminProjects,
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

it('distinguishes empty project directories from unreadable responses before caching access', async () => {
  const fetcher = vi.fn<typeof fetch>();
  vi.stubGlobal('fetch', fetcher);
  fetcher
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json({ items: [] }));
  await expect(listProjects()).resolves.toEqual([]);
  await expect(getAdminProjects()).resolves.toEqual({ items: [] });

  for (const body of [null, {}, [null], [{ id: '' }]]) {
    fetcher.mockResolvedValueOnce(Response.json(body));
    await expect(listProjects()).rejects.toThrow('Invalid project directory');
  }
  for (const body of [null, { items: null }, { items: [null] }, { items: [{ project: {} }] }]) {
    fetcher.mockResolvedValueOnce(Response.json(body));
    await expect(getAdminProjects()).rejects.toThrow('Invalid project directory');
  }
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

it.each(['renewed', 'unchanged', 'expired', 'unavailable'])(
  'waits for identity verification before handling a previous request’s 401 (%s)',
  async (outcome) => {
    const response = Promise.withResolvers<Response>();
    const pending = getVersion(() => response.promise);
    const probe = Promise.withResolvers<Response>();
    vi.stubGlobal('fetch', () => probe.promise);
    const verified = verifySession('original', new AbortController().signal);
    const denied = () =>
      Response.json({ code: 'unauthorized', message: 'Sign in.' }, { status: 401 });
    response.resolve(denied());
    let settled = false;
    const result = pending.catch((error: unknown) => {
      settled = true;
      return error;
    });
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
    expect(settled).toBe(false);
    if (outcome === 'expired' || outcome === 'unavailable') {
      const status = outcome === 'expired' ? 401 : 503;
      probe.resolve(new Response(null, { status }));
      await expect(verified).rejects.toMatchObject({ status });
    } else {
      const sessionTag = outcome === 'renewed' ? 'new' : 'original';
      probe.resolve(Response.json({ sessionTag }));
      await expect(verified).resolves.toEqual({ sessionTag });
    }
    if (outcome === 'renewed') expect(await result).toBeInstanceOf(PreviousSessionError);
    else expect(await result).toMatchObject({ status: 401 });
    await expect(getVersion(async () => denied())).rejects.toMatchObject({ status: 401 });
  }
);

it('keeps pending results behind the latest of two overlapping identity reads', async () => {
  const canceled = new AbortController();
  const first = Promise.withResolvers<Response>();
  const second = Promise.withResolvers<Response>();
  vi.stubGlobal(
    'fetch',
    vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
  );
  const response = Promise.withResolvers<Response>();
  const result = getVersion(() => response.promise).catch((error: unknown) => error);
  const earlier = verifySession('first', canceled.signal);
  response.resolve(new Response(null, { status: 401 }));
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
  canceled.abort();
  const current = verifySession('first', new AbortController().signal);
  first.resolve(Response.json({ sessionTag: 'first' }));
  await earlier;
  second.resolve(Response.json({ sessionTag: 'second' }));
  await current;
  expect(await result).toBeInstanceOf(PreviousSessionError);
});

it('shares a single identity read when several earlier requests fail before focus', async () => {
  const probe = Promise.withResolvers<Response>();
  const fetcher = vi.fn<typeof fetch>(() => probe.promise);
  vi.stubGlobal('fetch', fetcher);
  const check = vi.fn(() => verifySession('first', new AbortController().signal, true));
  const stop = onSessionDenied(check);
  try {
    const pending = Promise.all(
      [1, 2].map(() =>
        getVersion(async () => new Response(null, { status: 401 })).catch((e: unknown) => e)
      )
    );
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
    expect(check).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledTimes(1);
    probe.resolve(Response.json({ sessionTag: 'new' }));
    for (const error of await pending) expect(error).toBeInstanceOf(PreviousSessionError);
  } finally {
    stop();
  }
});

it.each([204, 401])(
  'waits for a cookie change without blocking its own response (%i)',
  async (status) => {
    const change = Promise.withResolvers<Response>();
    const fetcher = vi
      .fn<typeof fetch>()
      .mockReturnValueOnce(change.promise)
      .mockResolvedValueOnce(Response.json({ sessionTag: status === 204 ? 'new' : 'old' }));
    vi.stubGlobal('fetch', fetcher);
    const saving = changePassword({
      currentPassword: 'synthetic-old',
      password: 'synthetic-new'
    }).catch((e: unknown) => e);
    const checking = verifySession('old', new AbortController().signal);
    const result = getVersion(async () => new Response(null, { status: 401 })).catch(
      (e: unknown) => e
    );
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
    expect(fetcher).toHaveBeenCalledTimes(1);
    change.resolve(new Response(null, { status }));
    await checking;
    expect(fetcher).toHaveBeenCalledTimes(2);
    if (status === 204) {
      expect(await saving).toBeUndefined();
      expect(await result).toBeInstanceOf(PreviousSessionError);
    } else {
      expect(await saving).toMatchObject({ status: 401 });
      expect(await result).toMatchObject({ status: 401 });
    }
  }
);

it('bounds a pending account change wait without cancelling the original submission', async () => {
  const change = Promise.withResolvers<Response>();
  const fetcher = vi
    .fn<typeof fetch>()
    .mockReturnValueOnce(change.promise)
    .mockResolvedValueOnce(Response.json({ sessionTag: 'new' }));
  vi.stubGlobal('fetch', fetcher);
  const saving = changePassword({ currentPassword: 'synthetic-old', password: 'synthetic-new' });
  const deadline = new AbortController();
  const checking = verifySession('old', deadline.signal, true);
  const denial = getVersion(async () => new Response(null, { status: 401 })).catch(
    (e: unknown) => e
  );
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
  deadline.abort(new DOMException('Check timed out', 'TimeoutError'));
  try {
    await expect(checking).rejects.toBeInstanceOf(PendingAccountChange);
    expect(await denial).toBeInstanceOf(PendingAccountChange);
    expect(fetcher).toHaveBeenCalledTimes(1);
  } finally {
    change.resolve(new Response(null, { status: 204 }));
  }
  await expect(saving).resolves.toBeUndefined();
  await expect(verifySession('old', new AbortController().signal)).resolves.toEqual({
    sessionTag: 'new'
  });
});

it('cancels a superseded wait before the outstanding change finishes', async () => {
  const change = Promise.withResolvers<Response>();
  const fetcher = vi.fn<typeof fetch>().mockReturnValueOnce(change.promise);
  vi.stubGlobal('fetch', fetcher);
  const saving = changePassword({ currentPassword: 'synthetic-old', password: 'synthetic-new' });
  const superseded = new AbortController();
  const checking = verifySession('old', superseded.signal);
  superseded.abort();
  try {
    await expect(checking).rejects.toMatchObject({ name: 'AbortError' });
    expect(fetcher).toHaveBeenCalledTimes(1);
  } finally {
    change.resolve(new Response(null, { status: 204 }));
  }
  await saving;
});

it.each(['replacement', 'unchanged', 'expired', 'unavailable'])(
  'reconciles a rejected identity read exactly once (%s)',
  async (outcome) => {
    const rejection = Response.json(
      { code: 'unauthorized', message: 'Original session ended.' },
      { status: 401 }
    );
    const next =
      outcome === 'unavailable'
        ? new Response(null, { status: 503 })
        : outcome === 'expired'
          ? new Response(null, { status: 401 })
          : Response.json({ sessionTag: outcome === 'replacement' ? 'new' : 'old' });
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(rejection)
      .mockResolvedValueOnce(next);
    vi.stubGlobal('fetch', fetcher);
    const check = verifySession('old', new AbortController().signal);
    if (outcome === 'replacement') {
      await expect(check).resolves.toEqual({ sessionTag: 'new' });
    } else {
      await expect(check).rejects.toMatchObject({
        status: 401,
        body: { message: 'Original session ended.' }
      });
    }
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual(['/api/v1/me', '/api/v1/me']);
    expect(fetcher.mock.calls[0][1]?.signal).toBe(fetcher.mock.calls[1][1]?.signal);
  }
);

it('does not repeat a rejected identity read on an anonymous first visit', async () => {
  const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(new Response(null, { status: 401 }));
  vi.stubGlobal('fetch', fetcher);
  await expect(verifySession(undefined, new AbortController().signal)).rejects.toMatchObject({
    status: 401
  });
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it.each([undefined, ''])(
  'does not replace a denied session with an unmarked identity (%s)',
  async (sessionTag) => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 401 }))
      .mockResolvedValueOnce(Response.json({ sessionTag }));
    vi.stubGlobal('fetch', fetcher);
    await expect(verifySession('old', new AbortController().signal)).rejects.toMatchObject({
      status: 401
    });
    expect(fetcher).toHaveBeenCalledTimes(2);
  }
);
