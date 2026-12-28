import { test, expect } from './fixtures';
import { button, heading } from './account-fixtures';
import { choose, combo } from './board-fixtures';
import { newProject } from './issue-fixtures';
import type {
  GithubConnection,
  GithubRepository,
  LinkGithubRepositoryInput,
  ProjectGithub,
  SaveGithubConnectionInput,
  SaveGithubRulesInput
} from '../src/lib/features/admin/github';

test.use({ trace: 'off', screenshot: 'off' });

const webhookUrl = 'https://still.example.test/api/v1/github/webhook';

test('admin connects GitHub, links a repository and disconnects', async ({ page }) => {
  const project = await newProject(page.request);
  const second = await newProject(page.request);
  let connection: GithubConnection = {
    connected: false,
    webhookUrl,
    webhookSecretConfigured: false,
    repositories: [],
    version: 1
  };
  const requests: { method: string; path: string; body: unknown }[] = [];

  await page.route('**/api/v1/admin/github**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const method = req.method();

    if (path === '/api/v1/admin/github' && method === 'GET') {
      return route.fulfill({ status: 200, json: connection });
    }
    if (path === '/api/v1/admin/github' && method === 'PUT') {
      const body = req.postDataJSON() as SaveGithubConnectionInput;
      requests.push({ method, path, body });
      const repositories: GithubRepository[] = [
        {
          id: 'r1',
          fullName: 'example/pos-app',
          url: 'https://github.com/example/pos-app',
          defaultBranch: 'main',
          available: true,
          links: [],
          restrictedProjects: 0,
          syncedAt: '2026-06-15T11:59:00Z',
          version: 1
        },
        {
          id: 'r2',
          fullName: 'example/private-app',
          url: 'https://github.com/example/private-app',
          defaultBranch: 'main',
          available: true,
          links: [],
          restrictedProjects: 1,
          version: 1
        },
        {
          id: 'r3',
          fullName: 'example/old-app',
          url: 'https://github.com/example/old-app',
          defaultBranch: 'main',
          available: false,
          links: [],
          restrictedProjects: 0,
          error: 'GitHub can no longer read this repository.',
          version: 1
        }
      ];
      connection = {
        ...connection,
        connected: true,
        appId: body.appId,
        appName: 'Still Test App',
        appUrl: 'https://github.com/apps/still-test',
        connectedBy: { id: 'u1', name: 'Rani Putri' },
        connectedAt: '2026-06-15T12:00:00Z',
        webhookSecretConfigured: !!body.webhookSecret,
        repositories,
        version: connection.version + 1
      };
      return route.fulfill({ status: 200, json: connection });
    }
    if (path === '/api/v1/admin/github' && method === 'DELETE') {
      const body = req.postDataJSON() as { expectedVersion: number };
      requests.push({ method, path, body });
      connection = {
        connected: false,
        webhookUrl,
        webhookSecretConfigured: false,
        repositories: [],
        version: connection.version + 1
      };
      return route.fulfill({ status: 200, json: connection });
    }
    if (path === '/api/v1/admin/github/sync' && method === 'POST') {
      const body = req.postDataJSON() as { expectedVersion: number };
      requests.push({ method, path, body });
      return route.fulfill({ status: 200, json: connection });
    }
    if (path.startsWith('/api/v1/admin/github/repositories/') && method === 'PUT') {
      const body = req.postDataJSON() as LinkGithubRepositoryInput;
      requests.push({ method, path, body });
      const id = path.split('/').at(-1);
      connection = {
        ...connection,
        version: connection.version + 1,
        repositories: connection.repositories.map((repo) => {
          if (repo.id !== id) return repo;
          return {
            ...repo,
            links: body.links.map((link) => {
              const { id, key, name } = [project, second].find(
                (item) => item.project.id === link.projectId
              )!.project;
              return {
                project: { id, key, name },
                baseBranch: link.baseBranch ?? repo.defaultBranch
              };
            }),
            version: repo.version + 1
          };
        })
      };
      return route.fulfill({ status: 200, json: connection });
    }
    return route.continue();
  });

  await page.goto('/admin/github');
  await expect(heading(page, 'GitHub')).toBeVisible();
  await expect(
    page.getByText('Connect once here. Each project then sets its own rules.')
  ).toBeVisible();
  await expect(
    page.getByRole('listitem').filter({ hasText: 'Contents: Read and write' })
  ).toContainText('Pull requests: Read and write');
  await expect(page.getByText('Pull requests: Read and write', { exact: true })).toBeVisible();
  await expect(page.getByText('Commit statuses: Read-only', { exact: true })).toBeVisible();
  await expect(page.getByText(webhookUrl, { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy webhook URL' })).toBeVisible();
  await expect(page.getByText('Check suite', { exact: true })).toBeVisible();

  await page.getByLabel('App ID', { exact: true }).fill('4242');
  await page
    .getByLabel('Private key', { exact: true })
    .fill('-----BEGIN RSA PRIVATE KEY-----\nsynthetic\n-----END RSA PRIVATE KEY-----');
  await page.getByLabel('Webhook secret', { exact: true }).fill("It's a Secret to Everybody");
  await button(page, 'Connect GitHub').click();

  await expect(page.getByRole('status').filter({ hasText: 'GitHub connected.' })).toBeVisible();
  await expect(page.getByText('Still Test App', { exact: true })).toBeVisible();
  await expect(page.getByText(/Connected by Rani Putri/)).toBeVisible();
  await expect(page.getByText('Checking every minute')).toBeVisible();
  expect(requests.find((r) => r.method === 'PUT')?.body).toEqual({
    appId: 4242,
    expectedVersion: 1,
    privateKey: '-----BEGIN RSA PRIVATE KEY-----\nsynthetic\n-----END RSA PRIVATE KEY-----',
    webhookSecret: "It's a Secret to Everybody"
  });

  const table = page.getByRole('region', { name: 'GitHub repositories' });
  await expect(table).toBeVisible();
  await expect(table.getByRole('row', { name: /example\/pos-app/ })).toBeVisible();
  await expect(table.getByText('+1 restricted project', { exact: true })).toBeVisible();
  await expect(table.getByText('Unavailable', { exact: true })).toBeVisible();
  await expect(table.getByText('GitHub can no longer read this repository.')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'What Still can access' })).toBeVisible();
  await expect(
    page.getByText(
      /GitHub grants the app write access to code and pull requests\. Still uses it only/
    )
  ).toBeVisible();
  await expect(page.getByText(/Still cannot use workflow permissions/)).toBeVisible();
  await expect(page.getByText('Secrets and repository settings')).toBeVisible();
  await expect(page.getByText('No access', { exact: true })).toBeVisible();

  await button(page, 'Edit credentials').click();
  await expect(page.getByLabel('Private key', { exact: true })).toHaveValue('');
  await expect(page.getByLabel('Private key', { exact: true })).toHaveAttribute(
    'placeholder',
    'Saved — paste a new key to replace it'
  );
  await page.getByLabel('Webhook secret', { exact: true }).fill('rotated-secret');
  await button(page, 'Save credentials').click();
  await expect(
    page.getByRole('status').filter({ hasText: 'GitHub credentials saved.' })
  ).toBeVisible();
  const savedCredentials = requests.filter(
    (r) => r.method === 'PUT' && r.path === '/api/v1/admin/github'
  );
  expect(savedCredentials.at(-1)?.body).toEqual({
    appId: 4242,
    expectedVersion: 2,
    webhookSecret: 'rotated-secret'
  });

  const links = () => requests.filter((r) => r.path.endsWith('/repositories/r1'));
  const [one, two] = [project.project, second.project];
  const add = combo(page, 'Add project to example/pos-app');
  await choose(add, { label: one.name });
  await expect.poll(() => links().length).toBe(1);
  expect(links()[0].body).toEqual({
    links: [{ projectId: one.id, baseBranch: 'main' }],
    expectedVersion: 1
  });
  await expect(button(page, `Unlink ${one.name} from example/pos-app`)).toBeEnabled();
  await choose(add, { label: two.name });
  await expect.poll(() => links().length).toBe(2);
  expect(links()[1].body).toEqual({
    links: [
      { projectId: one.id, baseBranch: 'main' },
      { projectId: two.id, baseBranch: 'main' }
    ],
    expectedVersion: 2
  });

  // Each project keeps its own base branch.
  const branch = (name: string) =>
    page.getByLabel(`Base branch for example/pos-app in ${name}`, { exact: true });
  await expect(branch(one.name)).toHaveValue('main');
  await branch(two.name).fill('release');
  await branch(two.name).press('Enter');
  await expect.poll(() => links().length).toBe(3);
  expect(links()[2].body).toEqual({
    links: [
      { projectId: one.id, baseBranch: 'main' },
      { projectId: two.id, baseBranch: 'release' }
    ],
    expectedVersion: 3
  });

  await button(page, `Unlink ${one.name} from example/pos-app`).click();
  await expect.poll(() => links().length).toBe(4);
  expect(links()[3].body).toEqual({
    links: [{ projectId: two.id, baseBranch: 'release' }],
    expectedVersion: 4
  });
  await expect(branch(one.name)).toHaveCount(0);
  await expect(branch(two.name)).toHaveValue('release');

  // A hidden private project does not stop an admin from linking another one.
  await choose(combo(page, 'Add project to example/private-app'), { label: one.name });
  await expect(button(page, `Unlink ${one.name} from example/private-app`)).toBeVisible();

  await button(page, 'Refresh repositories').click();
  await expect(page.getByRole('status').filter({ hasText: 'Refresh requested.' })).toBeVisible();
  expect(requests.find((r) => r.path === '/api/v1/admin/github/sync')?.body).toMatchObject({
    expectedVersion: 8
  });

  await button(page, 'Disconnect').click();
  const dialog = page.getByRole('dialog', { name: 'Disconnect GitHub?' });
  await expect(dialog).toContainText(
    'Issues will stop showing branches and pull requests. Nothing on GitHub changes.'
  );
  await dialog.getByRole('button', { name: 'Disconnect', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: 'GitHub disconnected.' })).toBeVisible();
  await expect(button(page, 'Connect GitHub')).toBeVisible();
  expect(requests.find((r) => r.method === 'DELETE')?.body).toEqual({ expectedVersion: 8 });
});

test('project GitHub settings save rules and show read-only repositories', async ({ page }) => {
  const project = await newProject(page.request);
  const columns = project.options.columns;
  let data: ProjectGithub = {
    connected: false,
    repositories: [],
    rules: [
      { event: 'branch_created', columnId: null, enabled: false },
      { event: 'pull_opened', columnId: null, enabled: false },
      { event: 'pull_merged', columnId: null, enabled: false },
      { event: 'pull_closed', columnId: null, enabled: false }
    ],
    columns,
    version: 1
  };
  const ruleRequests: SaveGithubRulesInput[] = [];

  await page.route('**/api/v1/projects/*/github**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    if (path === `/api/v1/projects/${project.key}/github` && req.method() === 'GET') {
      return route.fulfill({ status: 200, json: data });
    }
    if (path === `/api/v1/projects/${project.key}/github/rules` && req.method() === 'PUT') {
      const body = req.postDataJSON() as SaveGithubRulesInput;
      ruleRequests.push(body);
      data = { ...data, rules: body.rules, version: data.version + 1 };
      return route.fulfill({ status: 200, json: data });
    }
    return route.continue();
  });

  await page.goto(`/p/${project.key}/settings/github`);
  await expect(heading(page, 'GitHub')).toBeVisible();
  await expect(page.getByText('Let code activity move issues for you.')).toBeVisible();
  await expect(page.getByText('GitHub is not connected')).toBeVisible();
  const openAdmin = page.getByRole('link', { name: 'Open Admin', exact: true });
  await expect(openAdmin).toHaveAttribute('href', '/admin/github');

  data = {
    connected: true,
    repositories: [
      {
        id: 'r1',
        fullName: 'example/pos-app',
        url: 'https://github.com/example/pos-app',
        baseBranch: 'main',
        available: true,
        syncedAt: '2026-06-15T11:59:00Z'
      }
    ],
    rules: data.rules,
    columns,
    version: 2
  };
  await page.reload();

  await expect(page.getByRole('heading', { name: 'Move issues automatically' })).toBeVisible();
  await expect(
    page.getByText('When this happens on GitHub, change the issue status.')
  ).toBeVisible();
  await expect(
    page.getByText('Rules never move an issue backwards, except the closed-without-merging rule.')
  ).toBeVisible();
  await expect(page.getByText('Forks never move issues.')).toBeVisible();
  await expect(
    page.getByText('Moves are recorded under the name of the person who last saved the rules.')
  ).toBeVisible();

  const branchSwitch = page.getByRole('switch', { name: 'A branch is created', exact: true });
  await expect(branchSwitch).toBeDisabled();
  await choose(combo(page, 'Status for A branch is created'), { label: columns[0].name });
  await expect.poll(() => ruleRequests.length).toBe(1);
  expect(ruleRequests[0]).toEqual({
    expectedVersion: 2,
    rules: [
      { event: 'branch_created', columnId: columns[0].id, enabled: false },
      { event: 'pull_opened', columnId: null, enabled: false },
      { event: 'pull_merged', columnId: null, enabled: false },
      { event: 'pull_closed', columnId: null, enabled: false }
    ]
  });
  await expect(branchSwitch).toBeEnabled();
  await branchSwitch.check();
  await expect.poll(() => ruleRequests.length).toBe(2);
  expect(ruleRequests[1].rules[0]).toEqual({
    event: 'branch_created',
    columnId: columns[0].id,
    enabled: true
  });

  await expect(
    page.getByText(`Code from these repositories links to ${project.project.name}.`)
  ).toBeVisible();
  await expect(page.getByText('example/pos-app', { exact: true })).toBeVisible();
  await expect(page.getByText('Base branch')).toBeVisible();
  const manage = page.getByRole('link', { name: 'Manage repositories', exact: true });
  await expect(manage).toHaveAttribute('href', '/admin/github');

  await expect(page.getByRole('heading', { name: 'Linking code to an issue' })).toBeVisible();
  await expect(
    page.getByText(
      'Put the issue key in a branch name or pull request title. Commit messages are not used.'
    )
  ).toBeVisible();
  await expect(page.locator('pre')).toContainText(`git switch -c ${project.key}-8-load-test-sync`);
});
