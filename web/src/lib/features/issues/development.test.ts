import { describe, expect, it } from 'vitest';
import {
  CHECK_STATES,
  PULL_STATES,
  developmentPollInterval,
  isGithubSource,
  safeExternalUrl
} from './development';

describe('issue development links', () => {
  it('allows https and local http links only', () => {
    expect(safeExternalUrl('https://github.com/acme/app/pull/12')).toBe(
      'https://github.com/acme/app/pull/12'
    );
    expect(safeExternalUrl('http://localhost:3000/acme/app')).toBe(
      'http://localhost:3000/acme/app'
    );
    expect(safeExternalUrl('http://127.0.0.1:8080/x')).toBe('http://127.0.0.1:8080/x');
    expect(safeExternalUrl('http://[::1]:8080/x')).toBe('http://[::1]:8080/x');
    for (const unsafe of [
      'http://github.com/acme/app',
      'http://localhost.example.com/acme',
      'javascript:alert(1)',
      'data:text/html,hi',
      '//github.com/acme/app',
      '/pull/12',
      'ftp://github.com/acme/app',
      '',
      'https://'
    ])
      expect(safeExternalUrl(unsafe), unsafe).toBeUndefined();
  });
});

describe('issue development sources', () => {
  it('recognizes github automation and leaves other sources alone', () => {
    expect(isGithubSource('github')).toBe(true);
    expect(isGithubSource('github.rule')).toBe(true);
    expect(isGithubSource('github.webhook')).toBe(true);
    expect(isGithubSource('mcp')).toBe(false);
    expect(isGithubSource('assistant')).toBe(false);
    expect(isGithubSource('githubish')).toBe(false);
    expect(isGithubSource('')).toBe(false);
  });
});

describe('issue development polling', () => {
  it('polls only while visible, and slower until connected', () => {
    expect(developmentPollInterval(true, true)).toBe(30_000);
    expect(developmentPollInterval(false, true)).toBe(false);
    expect(developmentPollInterval(true, false)).toBe(60_000);
    expect(developmentPollInterval(false, false)).toBe(false);
  });
  it('labels every pull and check state', () => {
    expect(PULL_STATES).toMatchObject({
      open: { label: 'Open' },
      draft: { label: 'Draft' },
      merged: { label: 'Merged' },
      closed: { label: 'Closed' }
    });
    expect(CHECK_STATES).toMatchObject({
      passed: { label: 'Checks passed' },
      running: { label: 'Checks running' },
      failed: { label: 'Checks failed' }
    });
  });
});
