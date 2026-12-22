import { createHash } from 'node:crypto';
import { describe, expect, it } from 'vitest';
import type { DirectoryEntry } from '$lib/api/client';
import { prepareHandoff, recipient } from './handoff';

const address = 'person@example.test';
const entry: DirectoryEntry = {
  kind: 'member',
  id: 'person',
  name: 'Person',
  email: address,
  userId: 'person',
  role: 'admin',
  active: true,
  twoStep: true,
  version: 7
};
const origin = 'https://still.example.test';

describe('manual links', () => {
  it('hashes an unpadded, random base64url token as text and sends only the digest', async () => {
    const target = recipient(undefined, ' Person@Example.Test ', 'viewer');
    const { input, link } = await prepareHandoff(target, origin);
    const url = new URL(link);
    expect(url.pathname).toBe('/invite');
    expect(url.search).toBe('');
    const token = url.hash.slice(1);
    expect(token).toMatch(/^[A-Za-z0-9_-]{43}$/);
    expect(Buffer.from(token, 'base64url')).toHaveLength(32);
    expect(input).toEqual({
      kind: 'invite',
      email: 'Person@Example.Test',
      role: 'viewer',
      tokenDigest: createHash('sha256').update(token, 'utf8').digest('hex')
    });
    expect((await prepareHandoff(target, origin)).link).not.toBe(link);
  });

  it('leaves Unicode case mapping to the same server that verifies sign-in', () => {
    const typed = 'İΟΣ@example.test';
    expect(recipient(undefined, ' ' + typed + ' ', 'viewer').email).toBe(typed);
  });

  it('does not allow request approval to elevate a Viewer or retarget the address', () => {
    expect(
      recipient({ ...entry, kind: 'joinRequest', id: 'request' }, 'other@example.test', 'admin')
    ).toEqual({ kind: 'invite', email: address, role: 'viewer', requestId: 'request' });
  });

  it('rotates the reviewed invitation without changing the role or address', () => {
    expect(
      recipient(
        { ...entry, kind: 'invite', id: 'old', role: 'member' },
        'other@example.test',
        'admin'
      )
    ).toEqual({ kind: 'invite', email: address, role: 'member', replacesId: 'old' });
  });

  it('pins resets to the active user and distinguishes an approval from rotation', async () => {
    const reset = { kind: 'reset', userId: 'person', email: address, role: '' };
    const target = recipient(entry, '', 'viewer');
    expect(target).toEqual(reset);
    expect((await prepareHandoff(target, origin)).link).toMatch(
      /^https:\/\/still\.example\.test\/reset#[\w-]{43}$/
    );
    expect(recipient({ ...entry, kind: 'resetRequest', id: 'request' }, '', 'admin')).toEqual({
      ...reset,
      requestId: 'request'
    });
    expect(recipient({ ...entry, kind: 'reset', id: 'old' }, '', 'admin')).toEqual({
      ...reset,
      replacesId: 'old'
    });
    expect(() => recipient({ ...entry, active: false }, '', '')).toThrow();
    expect(() =>
      recipient({ ...entry, kind: 'resetRequest', userId: undefined }, '', '')
    ).toThrow();
  });
});
