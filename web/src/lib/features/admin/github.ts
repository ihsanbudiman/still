import type { components } from '$lib/api/schema';

export type GithubConnection = components['schemas']['GithubConnection'];
export type GithubRepository = components['schemas']['GithubRepository'];
export type GithubRepositoryLink = components['schemas']['GithubRepositoryLink'];
export type GithubRepositoryLinkInput = components['schemas']['GithubRepositoryLinkInput'];
export type GithubProjectRef = components['schemas']['GithubProjectRef'];
export type SaveGithubConnectionInput = components['schemas']['SaveGithubConnectionInput'];
export type GithubVersionInput = components['schemas']['GithubVersionInput'];
export type LinkGithubRepositoryInput = components['schemas']['LinkGithubRepositoryInput'];
export type GithubRuleEvent = components['schemas']['GithubRuleEvent'];
export type GithubRule = components['schemas']['GithubRule'];
export type ProjectGithubRepository = components['schemas']['ProjectGithubRepository'];
export type ProjectGithub = components['schemas']['ProjectGithub'];
export type SaveGithubRulesInput = components['schemas']['SaveGithubRulesInput'];

export const GITHUB_RULE_EVENTS: GithubRuleEvent[] = [
  'branch_created',
  'pull_opened',
  'pull_merged',
  'pull_closed'
];

export const GITHUB_RULE_LABELS: Record<GithubRuleEvent, string> = {
  branch_created: 'A branch is created',
  pull_opened: 'A pull request is opened',
  pull_merged: 'A pull request is merged',
  pull_closed: 'A pull request is closed without merging'
};

export type GithubCredentialValues = {
  appId: string;
  privateKey: string;
  webhookSecret: string;
  clearWebhookSecret: boolean;
};

export function githubAppId(value: string): number | null {
  const text = value.trim();
  if (!/^\d+$/.test(text)) return null;
  const number = Number(text);
  return Number.isSafeInteger(number) && number >= 1 ? number : null;
}

export function githubCredentialValues(connection: GithubConnection): GithubCredentialValues {
  return {
    appId: connection.connected && connection.appId ? String(connection.appId) : '',
    privateKey: '',
    webhookSecret: '',
    clearWebhookSecret: false
  };
}

export function githubCredentialValuesEqual(a: GithubCredentialValues, b: GithubCredentialValues) {
  const appA = githubAppId(a.appId);
  const appB = githubAppId(b.appId);
  return (
    appA === appB &&
    a.privateKey.trim() === b.privateKey.trim() &&
    a.webhookSecret === b.webhookSecret &&
    a.clearWebhookSecret === b.clearWebhookSecret
  );
}

export function githubCredentialProblem(
  values: GithubCredentialValues,
  connection: GithubConnection
) {
  const appId = githubAppId(values.appId);
  if (appId === null) return 'Enter the numeric App ID from GitHub.';
  const key = values.privateKey.trim();
  const changingApp = !connection.connected || appId !== connection.appId;
  if (changingApp && !key) {
    return connection.connected
      ? 'Enter a new private key for the new App ID.'
      : 'Paste the private key from GitHub or choose a .pem file.';
  }
  if (key) {
    if (key.length > 10000) {
      return 'The private key is too long. Paste the PEM file from GitHub.';
    }
    if (!key.includes('-----BEGIN') || !key.includes('PRIVATE KEY-----')) {
      return 'Paste the PEM private key from GitHub, including the BEGIN and END lines.';
    }
  }
  const secret = values.webhookSecret;
  if (secret && !secret.trim()) return 'The webhook secret cannot be only spaces.';
  if (secret && values.clearWebhookSecret) {
    return 'Cannot set and remove the webhook secret at the same time.';
  }
  if (secret.length > 500) return 'The webhook secret is too long.';
  return '';
}

export function githubCredentialInput(
  values: GithubCredentialValues,
  connection: GithubConnection,
  expectedVersion: number
): SaveGithubConnectionInput | null {
  const appId = githubAppId(values.appId);
  if (appId === null) return null;
  const input: SaveGithubConnectionInput = { appId, expectedVersion };
  const key = values.privateKey.trim();
  if (key) input.privateKey = key;
  // Spaces are part of the secret, so send exactly what the admin entered.
  const secret = values.webhookSecret;
  if (secret) input.webhookSecret = secret;
  else if (values.clearWebhookSecret) input.clearWebhookSecret = true;
  // Omit the key when the app is unchanged so Still keeps the saved one.
  if (!key && (!connection.connected || appId !== connection.appId)) return null;
  return input;
}

export function githubRules(rules: GithubRule[]): GithubRule[] {
  return GITHUB_RULE_EVENTS.map((event) => {
    const found = rules.find((rule) => rule.event === event);
    return {
      event,
      columnId: found?.columnId ?? null,
      enabled: found?.enabled ?? false
    };
  });
}

export function githubRuleFor(rules: GithubRule[], event: GithubRuleEvent): GithubRule {
  return githubRules(rules).find((rule) => rule.event === event)!;
}

export function githubRulesEqual(a: GithubRule[], b: GithubRule[]) {
  const left = githubRules(a);
  const right = githubRules(b);
  return left.every(
    (rule, index) =>
      rule.columnId === right[index].columnId && rule.enabled === right[index].enabled
  );
}

export function setGithubRuleColumn(
  rules: GithubRule[],
  event: GithubRuleEvent,
  columnId: string
): GithubRule[] {
  return githubRules(rules).map((rule) =>
    rule.event === event ? { ...rule, columnId: columnId || null } : rule
  );
}

export function setGithubRuleEnabled(
  rules: GithubRule[],
  event: GithubRuleEvent,
  enabled: boolean
): GithubRule[] {
  return githubRules(rules).map((rule) => {
    if (rule.event !== event) return rule;
    // A rule without a status cannot run, so leave the switch off.
    if (enabled && !rule.columnId) return rule;
    return { ...rule, enabled };
  });
}

export function githubRulesProblem(rules: GithubRule[], columns: { id: string }[]) {
  const ids = new Set(columns.map((column) => column.id));
  for (const rule of githubRules(rules)) {
    if (!rule.enabled) continue;
    const label = GITHUB_RULE_LABELS[rule.event];
    if (!rule.columnId) return `Choose a status for “${label}” before turning it on.`;
    if (!ids.has(rule.columnId)) {
      return `The status for “${label}” no longer exists. Choose another status.`;
    }
  }
  return '';
}

export function githubRulesInput(
  rules: GithubRule[],
  columns: { id: string }[],
  expectedVersion: number
): SaveGithubRulesInput {
  const ids = new Set(columns.map((column) => column.id));
  return {
    expectedVersion,
    rules: githubRules(rules).map((rule) => ({
      event: rule.event,
      enabled: rule.enabled,
      // Drop a status that was removed; enabled rules were already rejected.
      columnId: rule.columnId && ids.has(rule.columnId) ? rule.columnId : null
    }))
  };
}

/** Same rules as the server's branch name check. */
function validGitRef(name: string) {
  if (name === '@' || /^[-/]|[/.]$|\/\/|\.\.|@\{|[ ~^:?*[\\]/.test(name)) return false;
  if ([...name].some((char) => char < ' ' || char === '\x7f')) return false;
  return name.split('/').every((part) => !part.startsWith('.') && !part.endsWith('.lock'));
}

export function githubBaseBranchProblem(value: string) {
  const text = value.trim();
  if (!text) return 'Enter a base branch.';
  if (text.length > 255) return 'Use a shorter branch name (at most 255 characters).';
  if (!validGitRef(text)) return 'Enter a valid Git branch name.';
  return '';
}

// A save always sends every visible link. The server keeps links to projects
// this administrator cannot open.
function githubLinks(
  repo: GithubRepository,
  links: GithubRepositoryLinkInput[]
): LinkGithubRepositoryInput {
  return { links, expectedVersion: repo.version };
}

function currentLinks(repo: GithubRepository): GithubRepositoryLinkInput[] {
  return repo.links.map((link) => ({ projectId: link.project.id, baseBranch: link.baseBranch }));
}

export function githubAddProjectLinkInput(
  repo: GithubRepository,
  projectId: string,
  baseBranch = repo.defaultBranch
) {
  return githubLinks(repo, [...currentLinks(repo), { projectId, baseBranch }]);
}

export function githubRemoveProjectLinkInput(repo: GithubRepository, projectId: string) {
  return githubLinks(
    repo,
    currentLinks(repo).filter((link) => link.projectId !== projectId)
  );
}

export function githubUpdateBaseBranchInput(
  repo: GithubRepository,
  projectId: string,
  baseBranch: string
) {
  return githubLinks(
    repo,
    currentLinks(repo).map((link) =>
      link.projectId === projectId ? { ...link, baseBranch: baseBranch.trim() } : link
    )
  );
}
