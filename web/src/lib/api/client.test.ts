import { expect, it } from 'vitest';
import { ApiError, getVersion, type Version } from './client';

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
