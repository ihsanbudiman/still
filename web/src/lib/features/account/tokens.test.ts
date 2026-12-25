import { describe, expect, it } from 'vitest';
import type { CreatedToken, Token } from './tokens';
import {
  accessLevelsFor,
  clearTokenSecret,
  createTokenInput,
  expiryDays,
  filterTokens,
  genericConfig,
  scopeLabel,
  secretFromCreated,
  setupCommand,
  tokenScopes,
  tokenState,
  tokenSummary,
  tokenStateLabel
} from './tokens';

const now = Date.parse('2026-06-15T12:00:00Z');
const base: Token = {
  id: 'token-1',
  name: 'Claude Code',
  prefix: 'still_pat_abc',
  scopes: ['read'],
  createdAt: '2026-06-01T00:00:00Z',
  expiresAt: '2026-07-01T00:00:00Z'
};

describe('token state and filters', () => {
  it('classifies active, expired and revoked tokens, with revocation taking precedence', () => {
    expect(tokenState(base, now)).toBe('active');
    expect(tokenState({ ...base, expiresAt: '2026-06-15T12:00:00Z' }, now)).toBe('expired');
    expect(tokenState({ ...base, revokedAt: '2026-06-10T00:00:00Z' }, now)).toBe('revoked');
    expect(
      tokenState(
        { ...base, expiresAt: '2026-01-01T00:00:00Z', revokedAt: '2026-06-10T00:00:00Z' },
        now
      )
    ).toBe('revoked');
    expect(tokenStateLabel('active')).toBe('Active');
    expect(tokenStateLabel('expired')).toBe('Expired');
    expect(tokenStateLabel('revoked')).toBe('Revoked');
  });

  it('filters to active tokens or a specific state', () => {
    const tokens: Token[] = [
      base,
      { ...base, id: 'token-2', expiresAt: '2026-06-01T00:00:00Z' },
      { ...base, id: 'token-3', revokedAt: '2026-06-10T00:00:00Z' }
    ];
    expect(filterTokens(tokens, 'all', now).map((token) => token.id)).toEqual([
      'token-1',
      'token-2',
      'token-3'
    ]);
    expect(filterTokens(tokens, 'active', now).map((token) => token.id)).toEqual(['token-1']);
    expect(filterTokens(tokens, 'expired', now).map((token) => token.id)).toEqual(['token-2']);
    expect(filterTokens(tokens, 'revoked', now).map((token) => token.id)).toEqual(['token-3']);
  });
});

describe('token scopes and access levels', () => {
  it('offers viewers read-only tokens and members read and change', () => {
    expect(accessLevelsFor('viewer').map((level) => level.value)).toEqual(['read']);
    expect(accessLevelsFor('member').map((level) => level.label)).toEqual([
      'Read only (recommended)',
      'Read and change'
    ]);
    expect(accessLevelsFor('member')[1].detail).toContain('may change things without asking');
    expect(accessLevelsFor('admin').map((level) => level.value)).toEqual(['read', 'write']);
  });

  it('maps access levels and the separate admin scope to API scopes', () => {
    expect(tokenScopes('read', false)).toEqual(['read']);
    expect(tokenScopes('write', false)).toEqual(['read', 'write']);
    expect(tokenScopes('read', true)).toEqual(['read', 'admin']);
    expect(tokenScopes('write', true)).toEqual(['read', 'write', 'admin']);
    expect(scopeLabel('read')).toBe('Read');
    expect(scopeLabel('write')).toBe('Write');
    expect(scopeLabel('admin')).toBe('Admin');
  });
});

describe('token creation form', () => {
  it('accepts preset expiries and validates custom days without guessing the server maximum', () => {
    expect(expiryDays('7', '')).toEqual({ days: 7 });
    expect(expiryDays('30', '')).toEqual({ days: 30 });
    expect(expiryDays('90', '')).toEqual({ days: 90 });
    expect(expiryDays('custom', '45')).toEqual({ days: 45 });
    expect(expiryDays('custom', '400')).toEqual({ days: 400 });
    expect(expiryDays('custom', '0').problem).toBeTruthy();
    expect(expiryDays('custom', '1.5').problem).toBeTruthy();
    expect(expiryDays('custom', '').problem).toBeTruthy();
  });

  it('maps the dialog form to the create token request', () => {
    expect(
      createTokenInput({
        name: '  Claude Code  ',
        level: 'write',
        admin: true,
        expiry: 'custom',
        customDays: '45'
      })
    ).toEqual({
      input: {
        name: 'Claude Code',
        scopes: ['read', 'write', 'admin'],
        expiresInDays: 45
      }
    });
    expect(
      createTokenInput({
        name: '   ',
        level: 'read',
        admin: false,
        expiry: '30',
        customDays: ''
      }).problem
    ).toBeTruthy();
  });
});

describe('token secret handling and setup', () => {
  const created: CreatedToken = {
    id: 'token-9',
    name: 'Laptop',
    prefix: 'still_pat_xyz',
    scopes: ['read'],
    createdAt: '2026-06-15T12:00:00Z',
    expiresAt: '2026-07-15T12:00:00Z',
    secret: 'still_pat_synthetic_secret'
  };

  it('keeps only the public token view and extracts the secret separately', () => {
    const summary = tokenSummary(created);
    expect('secret' in summary).toBe(false);
    expect(summary).toMatchObject({ id: 'token-9', name: 'Laptop', prefix: 'still_pat_xyz' });
    expect(secretFromCreated(created)).toBe('still_pat_synthetic_secret');
    expect(secretFromCreated({})).toBe('');
  });

  it('clears the secret and copy state on close, navigation, session change and pagehide', () => {
    const memory = { secret: 'still_pat_synthetic_secret', copyMessage: 'Copied.' };
    clearTokenSecret(memory);
    expect(memory).toEqual({ secret: '', copyMessage: '' });
  });

  it('builds the Claude Code command and generic MCP JSON from the current origin', () => {
    const origin = 'https://still.example.test/';
    expect(setupCommand(origin, 'still_pat_synthetic_secret')).toBe(
      'claude mcp add --transport http still https://still.example.test/mcp --header "Authorization: Bearer still_pat_synthetic_secret"'
    );
    expect(JSON.parse(genericConfig(origin, 'still_pat_synthetic_secret'))).toEqual({
      mcpServers: {
        still: {
          type: 'http',
          url: 'https://still.example.test/mcp',
          headers: { Authorization: 'Bearer still_pat_synthetic_secret' }
        }
      }
    });
  });
});
