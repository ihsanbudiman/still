import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Me, Project } from '$lib/api/client';
import { lastProject, remember, sameAuthority } from './session';

const first: Project = {
  id: 'a',
  key: 'AA',
  name: 'First',
  color: '#cccccc',
  lead: { name: 'Owner', id: 'one' },
  visibility: 'workspace',
  revision: 1,
  defaultBoardId: 'board'
};
const second: Project = { ...first, id: 'b', key: 'BB', name: 'Second', visibility: 'private' };

describe('session refresh', () => {
  it('keeps presentations separate from the current authorization boundary', () => {
    const me: Me = {
      workspace: { id: 'w', name: 'Teal' },
      user: { id: 'one', name: 'Alex' },
      role: 'member',
      permissions: ['project.read', 'issue.write']
    };
    expect(
      sameAuthority(me, {
        ...me,
        workspace: { ...me.workspace, name: 'New name' },
        timezone: 'UTC'
      })
    ).toBe(true);
    expect(sameAuthority(me, { ...me, user: { ...me.user, id: 'two' } })).toBe(false);
    expect(sameAuthority(me, { ...me, workspace: { ...me.workspace, id: 'x' } })).toBe(false);
    expect(sameAuthority(me, { ...me, role: 'viewer' })).toBe(false);
    expect(sameAuthority(me, { ...me, permissions: ['project.read'] })).toBe(false);
  });
});

describe('project preferences', () => {
  afterEach(() => vi.unstubAllGlobals());
  it('only restores an accessible project for this workspace and user', () => {
    const storage = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      setItem: storage.set.bind(storage),
      getItem: storage.get.bind(storage)
    });
    remember(['workspace', 'one'], second);
    expect(lastProject(['workspace', 'one'], [first, second])).toBe(second);
    expect(lastProject(['other', 'one'], [first, second])).toBe(first);
    expect(lastProject(['workspace', 'two'], [first, second])).toBe(first);
    expect(lastProject(['workspace', 'one'], [first])).toBe(first);
    expect(lastProject(['workspace', 'one'], [])).toBeUndefined();
  });
  it('still opens the first accessible project if storage is disabled', () => {
    vi.stubGlobal('localStorage', undefined);
    remember(['workspace', 'one'], second);
    expect(lastProject(['workspace', 'one'], [first, second])).toBe(first);
  });
});
