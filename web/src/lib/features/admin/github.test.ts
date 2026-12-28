import { describe, expect, it } from 'vitest';
import type { GithubConnection, GithubRepository, GithubRule } from './github';
import {
  GITHUB_RULE_LABELS,
  githubAddProjectLinkInput,
  githubAppId,
  githubBaseBranchProblem,
  githubCredentialInput,
  githubCredentialProblem,
  githubCredentialValues,
  githubCredentialValuesEqual,
  githubRemoveProjectLinkInput,
  githubRuleFor,
  githubRules,
  githubRulesEqual,
  githubRulesInput,
  githubRulesProblem,
  githubUpdateBaseBranchInput,
  setGithubRuleColumn,
  setGithubRuleEnabled
} from './github';

const connection: GithubConnection = {
  connected: true,
  appId: 4242,
  appName: 'Still Test App',
  appUrl: 'https://github.com/apps/still-test',
  connectedBy: { id: 'u1', name: 'Rani Putri' },
  connectedAt: '2026-06-15T12:00:00Z',
  webhookUrl: 'https://still.example.test/api/v1/github/webhook',
  webhookSecretConfigured: true,
  repositories: [],
  version: 3
};

const disconnected: GithubConnection = {
  connected: false,
  webhookUrl: 'https://still.example.test/api/v1/github/webhook',
  webhookSecretConfigured: false,
  repositories: [],
  version: 1
};

const repo: GithubRepository = {
  id: 'r1',
  fullName: 'example/pos-app',
  url: 'https://github.com/example/pos-app',
  defaultBranch: 'main',
  available: true,
  links: [
    { project: { id: 'p1', key: 'WR', name: 'Warung POS' }, baseBranch: 'main' },
    { project: { id: 'p2', key: 'BE', name: 'Backend' }, baseBranch: 'develop' }
  ],
  restrictedProjects: 1,
  version: 5
};

const rules: GithubRule[] = [
  { event: 'branch_created', columnId: 'c2', enabled: true },
  { event: 'pull_opened', columnId: 'c3', enabled: true },
  { event: 'pull_merged', columnId: 'c4', enabled: true },
  { event: 'pull_closed', columnId: null, enabled: false }
];

describe('GitHub credential form', () => {
  it('parses App IDs and maps saved credentials without exposing the key', () => {
    expect(githubAppId(' 4242 ')).toBe(4242);
    expect(githubAppId('0')).toBeNull();
    expect(githubAppId('abc')).toBeNull();
    expect(githubAppId('999999999999999999999')).toBeNull();
    expect(githubCredentialValues(connection)).toEqual({
      appId: '4242',
      privateKey: '',
      webhookSecret: '',
      clearWebhookSecret: false
    });
    expect(githubCredentialValues(disconnected).appId).toBe('');
  });

  it('requires a key on connect, keeps it when editing the same app, and requires it for a new app', () => {
    const values = githubCredentialValues(connection);
    expect(githubCredentialProblem(values, connection)).toBe('');
    expect(githubCredentialProblem({ ...values, appId: '' }, connection)).toMatch(/App ID/);
    expect(githubCredentialProblem({ ...values, appId: '99' }, connection)).toMatch(
      /new private key/
    );
    expect(
      githubCredentialProblem({ ...values, appId: '99', privateKey: 'not a key' }, connection)
    ).toMatch(/PEM private key/);
    expect(
      githubCredentialProblem(
        { ...values, privateKey: '-----BEGIN RSA PRIVATE KEY-----\nx' },
        connection
      )
    ).toBe('');
    expect(
      githubCredentialProblem({ ...values, appId: '4242', privateKey: 'x' }, connection)
    ).toMatch(/PEM private key/);
    expect(
      githubCredentialProblem({ ...githubCredentialValues(disconnected), appId: '7' }, disconnected)
    ).toMatch(/private key/);
    expect(
      githubCredentialProblem(
        { ...values, webhookSecret: 'secret', clearWebhookSecret: true },
        connection
      )
    ).toMatch(/same time/);
    expect(
      githubCredentialProblem({ ...values, webhookSecret: 'x'.repeat(501) }, connection)
    ).toMatch(/too long/);
  });

  it('builds save input with keep-saved-key and clear-secret rules', () => {
    expect(githubCredentialInput(githubCredentialValues(connection), connection, 3)).toEqual({
      appId: 4242,
      expectedVersion: 3
    });
    expect(
      githubCredentialInput(
        {
          appId: '4242',
          privateKey: '-----BEGIN PRIVATE KEY-----\nx',
          webhookSecret: ' new secret ',
          clearWebhookSecret: false
        },
        connection,
        3
      )
    ).toEqual({
      appId: 4242,
      expectedVersion: 3,
      privateKey: '-----BEGIN PRIVATE KEY-----\nx',
      webhookSecret: ' new secret '
    });
    expect(
      githubCredentialInput(
        { ...githubCredentialValues(connection), clearWebhookSecret: true },
        connection,
        3
      )
    ).toEqual({ appId: 4242, expectedVersion: 3, clearWebhookSecret: true });
    expect(
      githubCredentialInput(
        {
          ...githubCredentialValues(disconnected),
          appId: '7',
          privateKey: '-----BEGIN PRIVATE KEY-----\nx'
        },
        disconnected,
        1
      )
    ).toMatchObject({ appId: 7, expectedVersion: 1 });
    expect(
      githubCredentialInput(
        { appId: '7', privateKey: '', webhookSecret: '', clearWebhookSecret: false },
        disconnected,
        1
      )
    ).toBeNull();
    expect(
      githubCredentialInput(
        { appId: '99', privateKey: '', webhookSecret: '', clearWebhookSecret: false },
        connection,
        3
      )
    ).toBeNull();
  });

  it('compares credentials after trimming and normalising the App ID', () => {
    const base = githubCredentialValues(connection);
    expect(githubCredentialValuesEqual(base, { ...base, appId: '04242' })).toBe(true);
    expect(githubCredentialValuesEqual(base, { ...base, privateKey: ' new ' })).toBe(false);
    expect(githubCredentialValuesEqual(base, { ...base, clearWebhookSecret: true })).toBe(false);
  });
});

describe('GitHub rules', () => {
  it('keeps all four events in order and fills missing events as off', () => {
    const normalized = githubRules([rules[2]]);
    expect(normalized.map((rule) => rule.event)).toEqual([
      'branch_created',
      'pull_opened',
      'pull_merged',
      'pull_closed'
    ]);
    expect(normalized[0]).toEqual({ event: 'branch_created', columnId: null, enabled: false });
    expect(normalized[2]).toEqual(rules[2]);
    expect(githubRuleFor(rules, 'pull_closed')).toEqual(rules[3]);
  });

  it('compares rules regardless of order', () => {
    expect(githubRulesEqual(rules, [...rules].reverse())).toBe(true);
    expect(githubRulesEqual(rules, [{ ...rules[0], enabled: false }, ...rules.slice(1)])).toBe(
      false
    );
    expect(githubRulesEqual(rules, [{ ...rules[0], columnId: 'c9' }, ...rules.slice(1)])).toBe(
      false
    );
  });

  it('updates a rule status and refuses to enable a rule without a status', () => {
    const withColumn = setGithubRuleColumn(rules, 'pull_closed', 'c4');
    expect(withColumn.find((rule) => rule.event === 'pull_closed')?.columnId).toBe('c4');
    expect(setGithubRuleEnabled(withColumn, 'pull_closed', true).at(-1)?.enabled).toBe(true);
    expect(setGithubRuleEnabled(rules, 'pull_closed', true).at(-1)?.enabled).toBe(false);
    expect(setGithubRuleColumn(rules, 'pull_closed', '').at(-1)?.columnId).toBeNull();
  });

  it('validates enabled rules and sanitises missing columns in the payload', () => {
    const columns = [{ id: 'c1' }, { id: 'c2' }, { id: 'c3' }, { id: 'c4' }];
    expect(githubRulesProblem(rules, columns)).toBe('');
    expect(
      githubRulesProblem([{ event: 'branch_created', columnId: null, enabled: true }], columns)
    ).toMatch(/Choose a status/);
    expect(
      githubRulesProblem([{ event: 'branch_created', columnId: 'gone', enabled: true }], columns)
    ).toMatch(/no longer exists/);

    const input = githubRulesInput(
      [
        { event: 'branch_created', columnId: 'c2', enabled: true },
        { event: 'pull_opened', columnId: 'gone', enabled: false }
      ],
      columns,
      7
    );
    expect(input.expectedVersion).toBe(7);
    expect(input.rules).toEqual([
      { event: 'branch_created', columnId: 'c2', enabled: true },
      { event: 'pull_opened', columnId: null, enabled: false },
      { event: 'pull_merged', columnId: null, enabled: false },
      { event: 'pull_closed', columnId: null, enabled: false }
    ]);
    expect(GITHUB_RULE_LABELS.pull_closed).toBe('A pull request is closed without merging');
  });
});

describe('GitHub repository link inputs', () => {
  const first = { projectId: 'p1', baseBranch: 'main' };
  const second = { projectId: 'p2', baseBranch: 'develop' };

  it('changes one project link and sends the others unchanged', () => {
    expect(githubAddProjectLinkInput(repo, 'p3')).toEqual({
      links: [first, second, { projectId: 'p3', baseBranch: 'main' }],
      expectedVersion: 5
    });
    expect(githubAddProjectLinkInput({ ...repo, links: [] }, 'p3', 'release').links).toEqual([
      { projectId: 'p3', baseBranch: 'release' }
    ]);
    expect(githubRemoveProjectLinkInput(repo, 'p1')).toEqual({
      links: [second],
      expectedVersion: 5
    });
    expect(githubUpdateBaseBranchInput(repo, 'p2', ' release ')).toEqual({
      links: [first, { projectId: 'p2', baseBranch: 'release' }],
      expectedVersion: 5
    });
  });

  it('validates base branch names', () => {
    expect(githubBaseBranchProblem(' main ')).toBe('');
    expect(githubBaseBranchProblem('')).toMatch(/Enter a base branch/);
    expect(githubBaseBranchProblem('x'.repeat(256))).toMatch(/255/);
    expect(githubBaseBranchProblem('release/2.0')).toBe('');
    for (const name of [
      'a b',
      '-main',
      'a..b',
      'a//b',
      '/a',
      'a/',
      'a.',
      '.a',
      'a/.b',
      'a.lock',
      '@',
      'a@{b',
      'a~1',
      'a\\b',
      'a\tb'
    ])
      expect(githubBaseBranchProblem(name), name).toMatch(/valid Git branch/);
  });
});
