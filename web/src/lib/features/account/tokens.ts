import type { components } from '$lib/api/schema';

export type Token = components['schemas']['Token'];
export type CreatedToken = components['schemas']['CreatedToken'];
export type TokenScope = components['schemas']['TokenScope'];
export type CreateTokenInput = components['schemas']['CreateTokenInput'];
export type Role = components['schemas']['Me']['role'];

export type TokenState = 'active' | 'expired' | 'revoked';
export type TokenFilter = 'all' | TokenState;
export type TokenAccessLevel = 'read' | 'write';
export type TokenExpiryChoice = '7' | '30' | '90' | 'custom';

export type AccessLevelOption = {
  value: TokenAccessLevel;
  label: string;
  detail: string;
};

export type CreateTokenDraft = {
  name: string;
  level: TokenAccessLevel;
  admin: boolean;
  expiry: TokenExpiryChoice;
  customDays: string;
};

export type TokenSecretMemory = {
  secret: string;
  copyMessage: string;
};

const readLevel: AccessLevelOption = {
  value: 'read',
  label: 'Read only (recommended)',
  detail: 'Can read projects, issues and docs you can access.'
};

const writeLevel: AccessLevelOption = {
  value: 'write',
  label: 'Read and change',
  detail: 'Can also make changes. External clients may change things without asking.'
};

export function tokenState(
  token: Pick<Token, 'expiresAt' | 'revokedAt'>,
  now = Date.now()
): TokenState {
  if (token.revokedAt) return 'revoked';
  const expires = Date.parse(token.expiresAt);
  return Number.isFinite(expires) && expires <= now ? 'expired' : 'active';
}

export function tokenStateLabel(state: TokenState) {
  return state === 'active' ? 'Active' : state === 'expired' ? 'Expired' : 'Revoked';
}

export function filterTokens(tokens: Token[], filter: TokenFilter, now = Date.now()) {
  if (filter === 'all') return tokens;
  return tokens.filter((token) => tokenState(token, now) === filter);
}

export function scopeLabel(scope: TokenScope) {
  return scope === 'read' ? 'Read' : scope === 'write' ? 'Write' : 'Admin';
}

// Viewers cannot change anything, so only offer a read-only token. Admin tools
// are a separate scope because they expose workspace-wide operations.
export function accessLevelsFor(role: Role): AccessLevelOption[] {
  if (role === 'viewer')
    return [{ ...readLevel, detail: 'Viewers can only create read-only tokens.' }];
  return [readLevel, writeLevel];
}

export function tokenScopes(level: TokenAccessLevel, admin: boolean): TokenScope[] {
  const scopes: TokenScope[] = ['read'];
  if (level === 'write') scopes.push('write');
  if (admin) scopes.push('admin');
  return scopes;
}

export function expiryDays(
  choice: TokenExpiryChoice,
  custom: string
): { days?: number; problem?: string } {
  if (choice !== 'custom') return { days: Number(choice) };
  const text = custom.trim();
  if (!/^\d+$/.test(text)) return { problem: 'Enter a whole number of days.' };
  const days = Number(text);
  if (!Number.isSafeInteger(days) || days < 1) return { problem: 'Enter at least 1 day.' };
  return { days };
}

export function createTokenInput(draft: CreateTokenDraft): {
  input?: CreateTokenInput;
  problem?: string;
} {
  const name = draft.name.trim();
  if (!name) return { problem: 'Enter a token name.' };
  if (Array.from(name).length > 80)
    return { problem: 'Use a shorter token name (at most 80 characters).' };
  const expiry = expiryDays(draft.expiry, draft.customDays);
  if (!expiry.days) return { problem: expiry.problem };
  return {
    input: {
      name,
      scopes: tokenScopes(draft.level, draft.admin),
      expiresInDays: expiry.days
    }
  };
}

// Keep only the public token view in component state or a query cache. The
// secret is returned once and belongs only in the open dialog's memory.
export function tokenSummary(created: CreatedToken): Token {
  return {
    id: created.id,
    name: created.name,
    prefix: created.prefix,
    scopes: [...created.scopes],
    createdAt: created.createdAt,
    expiresAt: created.expiresAt,
    ...(created.lastUsedAt !== undefined ? { lastUsedAt: created.lastUsedAt } : {}),
    ...(created.revokedAt !== undefined ? { revokedAt: created.revokedAt } : {})
  };
}

export function secretFromCreated(created: Pick<CreatedToken, 'secret'>) {
  return created.secret ?? '';
}

export function clearTokenSecret(memory: TokenSecretMemory) {
  memory.secret = '';
  memory.copyMessage = '';
}

export function setupCommand(origin: string, secret: string) {
  const base = origin.replace(/\/+$/, '');
  return `claude mcp add --transport http still ${base}/mcp --header "Authorization: Bearer ${secret}"`;
}

export function genericConfig(origin: string, secret: string) {
  const base = origin.replace(/\/+$/, '');
  return JSON.stringify(
    {
      mcpServers: {
        still: {
          type: 'http',
          url: `${base}/mcp`,
          headers: { Authorization: `Bearer ${secret}` }
        }
      }
    },
    null,
    2
  );
}
