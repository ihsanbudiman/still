import { describe, expect, it } from 'vitest';
import { retryKeys } from './requests';
import { boardPath, parseIssueKey, returnPath, settingsPath } from './navigation';

describe('idempotency', () => {
  it('reuses keys only within the same operation for the same target and payload', () => {
    const retry = retryKeys();
    const key = retry('AB', { title: 'one' });
    expect(retry('AB', { title: 'one' })).toBe(key);
    const edited = retry('AB', { title: 'two' });
    expect(edited).not.toBe(key);
    expect(retry('CD', { title: 'two' })).not.toBe(edited);
    expect(retryKeys()('AB', { title: 'one' })).not.toBe(key);
  });
});

describe('login return paths', () => {
  it('allows issue and project URLs with filters', () => {
    const filtered = '/p/AB/board?assignee=me&status=open&sprint=all&issue=AB-1';
    expect(returnPath(filtered)).toBe(filtered);
    expect(returnPath('/issue/AB-10')).toBe('/issue/AB-10');
    expect(parseIssueKey('ab-10')).toEqual({ project: 'AB', number: 10, key: 'AB-10' });
    expect(parseIssueKey('AB-0')).toBeUndefined();
    expect(parseIssueKey('AB-11111111111111111111')).toBeUndefined();
  });
  it('returns to the inbox, page directory or exact discussion after sign in', () => {
    const id = 'ab9236a2-1a2b-4b1f-8a19-5e44b6f8d9a9';
    for (const path of ['/inbox', '/p/AB/docs', '/docs/' + id + '?comment=' + id + '&root=' + id]) {
      expect(returnPath(path)).toBe(path);
    }
  });
  it.each([
    '/admin/security',
    '/admin/people',
    '/admin/ai',
    '/admin/agents',
    '/admin/tokens',
    '/account',
    '/p/AB/settings/access',
    '/p/AB/settings/board',
    '/p/AB/settings/agents',
    '/admin/fields'
  ])('restores an authenticated settings destination %s', (path) =>
    expect(returnPath(path)).toBe(path)
  );
  it('opens the first settings page a person may use', () => {
    expect(settingsPath('AB', ['project.read', 'project.manage'])).toBe('/p/AB/settings/general');
    expect(settingsPath('AB', ['project.read', 'issue.write'])).toBe('/p/AB/settings/agents');
    expect(settingsPath('AB', ['project.read'])).toBe('/p/AB/settings/agents');
  });
  it('keeps a named board and its group when returning from sign in', () => {
    const id = 'ab9236a2-1a2b-4b1f-8a19-5e44b6f8d9a9';
    const named = boardPath('AB', 'default', id) + '?group=epic&issue=AB-10';
    expect(named).toBe('/p/AB/board/' + id + '?group=epic&issue=AB-10');
    expect(returnPath(named)).toBe(named);
    expect(boardPath('AB', id, id)).toBe('/p/AB/board');
  });
  it.each([
    '/invite',
    '/reset',
    '/join',
    '/admin/unknown',
    '/account?email=me#sensitive',
    '/p/AA/settings/unknown',
    '/docs/abc',
    '/docs/ab9236a2-1a2b-4b1f-8a19-5e44b6f8d9a9/extra',
    '/inbox//other.invalid',
    '/p/AB/board/no',
    '/p/AB/board/ab9236a2-1a2b-4b1f-8a19-5e44b6f8d9a9/extra',
    '//other.invalid',
    '/\\other.invalid',
    'https://other.invalid',
    '/api/v1/me',
    '/login',
    '/p/AB/../..',
    '/%2fother.invalid'
  ])('rejects %s', (url) => {
    expect(returnPath(url)).toBe('/');
  });
});
