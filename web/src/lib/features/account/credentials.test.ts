import { describe, expect, it } from 'vitest';
import { passwordProblem, proofLifetime, sameSession, validHandoff } from './credentials';

describe('private session views', () => {
  const owner = {
    user: { id: 'user', name: 'Example' },
    workspace: { id: 'workspace', name: 'Example' },
    role: 'member' as const,
    permissions: [],
    sessionTag: 'before'
  };

  it('checks the session that issued the codes, not a pre-rotation layout snapshot', () => {
    const current = { ...owner, sessionTag: 'after' };
    expect(sameSession(owner, 'after', current)).toBe(true);
    expect(sameSession(owner, 'before', current)).toBe(false);
    expect(sameSession(owner, 'after', owner)).toBe(false);
  });

  it('never treats missing tags or another identity as a match', () => {
    for (const sessionTag of [undefined, '']) {
      expect(sameSession(owner, sessionTag, { ...owner, sessionTag })).toBe(false);
    }
    for (const field of ['user', 'workspace'] as const) {
      expect(
        sameSession(owner, 'before', { ...owner, [field]: { ...owner[field], id: 'other' } })
      ).toBe(false);
    }
  });
});

describe('new passwords', () => {
  it('counts code points for the minimum and bytes for the maximum', () => {
    const character = '🪴';
    for (const length of [12, 256]) {
      const password = character.repeat(length);
      expect(passwordProblem(password, password)).toBe('');
    }
    for (const length of [11, 257]) {
      const password = character.repeat(length);
      expect(passwordProblem(password, password)).not.toBe('');
    }
  });

  it('rejects blank input and compares confirmations without trimming', () => {
    const password = ' synthetic test ';
    expect(passwordProblem(' '.repeat(12), ' '.repeat(12))).not.toBe('');
    expect(passwordProblem(password, password.trim())).toMatch(/match/);
    expect(passwordProblem(password, password)).toBe('');
  });
});

describe('private links and challenges', () => {
  it('accepts only a canonical base64url encoding of 32 bytes', () => {
    const token = '-_'.repeat(21) + '8';
    expect(validHandoff(token)).toBe(true);
    for (const invalid of [
      '',
      token.slice(1),
      token + '=',
      token.slice(0, -1) + '9',
      '/' + token.slice(1),
      '#' + token,
      'token=' + token
    ]) {
      expect(validHandoff(invalid)).toBe(false);
    }
  });

  it('expires proofs at the server deadline and never displays them for more than five minutes', () => {
    const now = Date.parse('2026-01-01T00:00:00Z');
    expect(proofLifetime('2026-01-01T00:00:42Z', now)).toBe(42_000);
    expect(proofLifetime('2026-01-01T00:06:00Z', now)).toBe(300_000);
    expect(proofLifetime('2025-12-31T23:59:59Z', now)).toBe(0);
    expect(proofLifetime('invalid', now)).toBe(0);
  });
});
