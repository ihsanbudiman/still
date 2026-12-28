import type { components } from '$lib/api/schema';

type Schemas = components['schemas'];

export type IssueDevelopment = Schemas['IssueDevelopment'];
export type IssueBranch = Schemas['IssueBranch'];
export type IssuePull = Schemas['IssuePull'];
export type ProjectGithubRepository = Schemas['ProjectGithubRepository'];
export type GithubPullState = Schemas['GithubPullState'];
export type GithubChecks = Schemas['GithubChecks'];

export const PULL_STATES: Record<GithubPullState, { label: string; tone: string }> = {
  open: { label: 'Open', tone: 'green' },
  draft: { label: 'Draft', tone: 'gray' },
  merged: { label: 'Merged', tone: 'violet' },
  closed: { label: 'Closed', tone: 'destructive' }
};

export const CHECK_STATES: Record<
  Exclude<GithubChecks, 'none'>,
  { label: string; tone: string }
> = {
  passed: { label: 'Checks passed', tone: 'green' },
  running: { label: 'Checks running', tone: 'amber' },
  failed: { label: 'Checks failed', tone: 'destructive' }
};

const LOCAL_HOSTS = new Set(['localhost', '127.0.0.1', '[::1]', '::1']);

/** Only https links, or http links to local hosts used by tests, may become anchors. */
export function safeExternalUrl(value: string): string | undefined {
  const raw = value.trim();
  if (!/^https?:\/\//i.test(raw)) return undefined;
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return undefined;
  }
  if (url.protocol === 'https:') return raw;
  if (url.protocol === 'http:' && LOCAL_HOSTS.has(url.hostname.toLowerCase())) return raw;
  return undefined;
}

export function isGithubSource(source: string) {
  return source === 'github' || source.startsWith('github.');
}

export function developmentPollInterval(visible: boolean, connected: boolean) {
  if (!visible) return false;
  // Keep checking slowly so an open issue notices when GitHub is connected.
  return connected ? 30_000 : 60_000;
}
