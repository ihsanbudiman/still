import { describe, expect, it } from 'vitest';
import { retryKeys } from './requests';
import { parseIssueKey, returnPath } from './navigation';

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
  it.each([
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
