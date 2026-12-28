import type { Page } from '@playwright/test';
import { test, expect, sharedProject } from './collaboration-fixtures';
import { newProject } from './issue-fixtures';
import { button, choose, combo, expectValue } from './board-fixtures';
import { link } from './account-fixtures';
import type { IssueDevelopment } from '../src/lib/features/issues/development';

const repo = {
  id: 'repo-app',
  fullName: 'acme/app',
  url: 'https://github.com/acme/app',
  baseBranch: 'main',
  available: true
};
const apiRepo = {
  id: 'repo-api',
  fullName: 'acme/api',
  url: 'https://github.com/acme/api',
  baseBranch: 'develop',
  available: true
};
const at = '2026-12-20T08:00:00Z';

function development(overrides: Partial<IssueDevelopment> = {}): IssueDevelopment {
  return {
    connected: true,
    suggestedBranch: 'QA-1-add-checkout',
    repositories: [apiRepo, repo],
    branches: [],
    pulls: [],
    ...overrides
  };
}

function mockClipboard(page: Page) {
  return page.addInitScript(() => {
    Object.assign(window, { __copied: '' });
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (text: string) => {
          (window as unknown as { __copied: string }).__copied = text;
        }
      }
    });
  });
}

test('Development shows pull requests, checks and branches with safe links and live updates', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Add checkout');
  let current = development({
    suggestedBranch: issue.key + '-add-checkout',
    branches: [
      {
        name: issue.key + '-add-checkout',
        url: 'https://github.com/acme/app/tree/' + issue.key + '-add-checkout',
        repository: 'acme/app'
      }
    ],
    pulls: [
      {
        number: 12,
        title: issue.key + ': add checkout',
        url: 'https://github.com/acme/app/pull/12',
        repository: 'acme/app',
        branch: issue.key + '-add-checkout',
        state: 'open',
        checks: 'passed',
        updatedAt: at
      },
      {
        number: 13,
        title: 'Unsafe link draft',
        url: 'javascript:alert(1)',
        repository: 'acme/api',
        branch: 'draft',
        state: 'draft',
        checks: 'none',
        updatedAt: at
      },
      {
        number: 14,
        title: 'Closed work',
        url: 'https://github.com/acme/api/pull/14',
        repository: 'acme/api',
        branch: 'closed',
        state: 'closed',
        checks: 'failed',
        updatedAt: at
      }
    ]
  });
  let reads = 0;
  await page.route('**/api/v1/issues/' + issue.id + '/development', (route) => {
    reads++;
    return route.fulfill({ json: current });
  });
  await mockClipboard(page);
  await page.goto('/issue/' + issue.key);
  const section = page.getByRole('region', { name: 'Development' });
  await expect(section).toBeVisible();
  await expect(section.getByText('No branch or pull request yet.')).toHaveCount(0);
  const headings = (await page.locator('.discussion h3').allTextContents()).map((text) =>
    text.trim()
  );
  expect(headings.indexOf('Attachments')).toBeLessThan(headings.indexOf('Development'));
  expect(headings.indexOf('Development')).toBeLessThan(headings.indexOf('Sub-tasks'));

  const pull = section.getByRole('link', { name: new RegExp(issue.key + ': add checkout') });
  await expect(pull).toHaveAttribute('href', 'https://github.com/acme/app/pull/12');
  await expect(pull).toHaveAttribute('target', '_blank');
  await expect(pull).toHaveAttribute('rel', 'noopener noreferrer');
  await expect(section.getByText('Open', { exact: true })).toBeVisible();
  await expect(section.getByText('Draft', { exact: true })).toBeVisible();
  await expect(section.getByText('Closed', { exact: true })).toBeVisible();
  await expect(section.getByText('acme/app').first()).toBeVisible();
  await expect(section.getByText('Checks passed')).toBeVisible();
  await expect(section.getByText('Checks failed')).toBeVisible();
  await expect(section.getByText('Checks running')).toHaveCount(0);
  await expect(section.getByRole('link', { name: /Unsafe link draft/ })).toHaveCount(0);
  await expect(section.getByText('Unsafe link draft')).toBeVisible();
  await expect(section.getByRole('link', { name: /Closed work/ })).toHaveAttribute(
    'rel',
    'noopener noreferrer'
  );
  const branch = section.getByRole('link', { name: issue.key + '-add-checkout' });
  await expect(branch).toHaveAttribute(
    'href',
    'https://github.com/acme/app/tree/' + issue.key + '-add-checkout'
  );
  await expect(branch).toHaveAttribute('target', '_blank');
  await button(section, 'Copy branch name').click();
  await expect(section.getByRole('status')).toContainText('Branch name copied.');
  expect(await page.evaluate(() => (window as unknown as { __copied: string }).__copied)).toBe(
    issue.key + '-add-checkout'
  );

  current = development({
    ...current,
    branches: [
      ...current.branches,
      {
        name: issue.key + '-new-work',
        url: 'https://github.com/acme/app/tree/' + issue.key + '-new-work',
        repository: 'acme/app'
      }
    ]
  });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(section.getByText(issue.key + '-new-work')).toBeVisible();
  expect(reads).toBeGreaterThanOrEqual(2);
});

test('Create branch keeps its Idempotency-Key on retry and refreshes the issue and board', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Fix login');
  const suggested = issue.key + '-fix-login';
  let current = development({ suggestedBranch: suggested });
  const keys: string[] = [];
  const bodies: unknown[] = [];
  await page.route('**/api/v1/issues/' + issue.id + '/development', (route) =>
    route.fulfill({ json: current })
  );
  await page.route('**/api/v1/issues/' + issue.id + '/branches', (route) => {
    keys.push(route.request().headers()['idempotency-key'] ?? '');
    bodies.push(route.request().postDataJSON());
    if (keys.length === 1)
      return route.fulfill({
        status: 502,
        json: { code: 'github_error', message: 'GitHub is unavailable. Try again later.' }
      });
    current = development({
      ...current,
      branches: [
        {
          name: suggested,
          url: 'https://github.com/acme/api/tree/' + suggested,
          repository: 'acme/api'
        }
      ]
    });
    return route.fulfill({ status: 201, json: current });
  });
  await mockClipboard(page);
  await page.goto('/issue/' + issue.key);
  const section = page.getByRole('region', { name: 'Development' });
  await expect(section.getByText('No branch or pull request yet.')).toBeVisible();
  await expect(section.getByText('Suggested branch')).toBeVisible();
  await button(section, 'Copy branch name').click();
  expect(await page.evaluate(() => (window as unknown as { __copied: string }).__copied)).toBe(
    suggested
  );

  const trigger = button(section, 'Create branch');
  await trigger.click();
  const popover = page.locator('.ds-popover');
  await expect(popover).toBeVisible();
  const name = popover.getByLabel('Branch name', { exact: true });
  await expect(name).toHaveValue(suggested);
  await expect(popover.getByText('Base branch')).toBeVisible();
  await expect(popover.getByText('develop', { exact: true })).toBeVisible();
  const repository = combo(popover, 'Repository');
  await choose(repository, 'repo-app');
  await expect(popover.getByText('main', { exact: true })).toBeVisible();
  await choose(repository, 'repo-api');
  await expectValue(repository, 'repo-api');
  await expect(popover.getByText('develop', { exact: true })).toBeVisible();
  await name.fill(suggested);
  await button(popover, 'Create branch').click();
  await expect(popover.getByRole('alert')).toContainText('GitHub is unavailable');
  await expect(popover).toBeVisible();
  await expect(name).toHaveValue(suggested);
  expect(keys).toHaveLength(1);
  expect(keys[0]).toBeTruthy();

  const issueRefresh = page.waitForResponse(
    (response) =>
      response.request().method() === 'GET' &&
      new URL(response.url()).pathname === '/api/v1/projects/' + p.key + '/issues/' + issue.number
  );
  const boardRefresh = page.waitForResponse(
    (response) =>
      response.request().method() === 'GET' &&
      new URL(response.url()).pathname === '/api/v1/boards/' + p.project.defaultBoardId + '/cards'
  );
  await button(popover, 'Create branch').click();
  await Promise.all([issueRefresh, boardRefresh]);
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBe(keys[0]);
  expect(bodies).toEqual([
    { repositoryId: 'repo-api', name: suggested },
    { repositoryId: 'repo-api', name: suggested }
  ]);
  await expect(popover).toBeHidden();
  await expect(trigger).toBeFocused();
  await expect(section.getByRole('status').filter({ hasText: 'Branch created.' })).toBeVisible();
  await expect(section.getByRole('link', { name: suggested })).toBeVisible();
});

test('Disconnected projects offer admins the connect link, hide the section from members, and skip epics', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const issue = await p.create('Needs repository');
  const disconnected = development({ connected: false, repositories: [] });
  await page.route('**/api/v1/issues/' + issue.id + '/development', (route) =>
    route.fulfill({ json: disconnected })
  );
  let memberRead = false;
  await viewer.route('**/api/v1/issues/' + issue.id + '/development', (route) => {
    memberRead = true;
    return route.fulfill({ json: disconnected });
  });
  await page.goto('/issue/' + issue.key);
  const connect = link(page, 'Connect GitHub or link a repository to see code activity');
  await expect(connect).toHaveAttribute('href', '/admin/github');
  await expect(page.getByRole('heading', { name: 'Development' })).toBeVisible();
  await expect(button(page, 'Create branch')).toHaveCount(0);

  await viewer.goto('/issue/' + issue.key);
  await expect(viewer.getByRole('button', { name: 'Copy link to ' + issue.key })).toBeVisible();
  await expect.poll(() => memberRead).toBe(true);
  await expect(viewer.getByRole('heading', { name: 'Development' })).toHaveCount(0);

  const epic = await p.create('Epic work', { type: 'epic' });
  let epicRead = false;
  await page.route('**/api/v1/issues/' + epic.id + '/development', (route) => {
    epicRead = true;
    return route.fulfill({ json: development({ suggestedBranch: epic.key }) });
  });
  await page.goto('/issue/' + epic.key);
  await expect(page.getByRole('button', { name: 'Copy link to ' + epic.key })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Development' })).toHaveCount(0);
  expect(epicRead).toBe(false);
});

test('History marks GitHub automation and leaves other sources alone', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Automated move');
  const disconnected = development({ connected: false, repositories: [] });
  await page.route('**/api/v1/issues/' + issue.id + '/development', (route) =>
    route.fulfill({ json: disconnected })
  );
  await page.route(
    (url) => url.pathname === '/api/v1/issues/' + issue.id + '/history',
    (route) =>
      route.fulfill({
        json: {
          items: [
            {
              id: 'h1',
              actor: p.me.user,
              action: 'move',
              source: 'github',
              createdAt: at,
              changes: [{ field: 'status', before: 'To do', after: 'In progress' }]
            },
            {
              id: 'h2',
              actor: p.me.user,
              action: 'move',
              source: 'mcp',
              createdAt: at,
              changes: []
            },
            {
              id: 'h3',
              actor: p.me.user,
              action: 'edit',
              source: 'github.rule',
              createdAt: at,
              changes: []
            }
          ],
          total: 3,
          page: 1,
          pageCount: 1
        }
      })
  );
  await page.goto('/issue/' + issue.key);
  await page.getByRole('tab', { name: 'History', exact: true }).click();
  const history = page.locator('.discussion');
  await expect(history.getByText('moved this issue through GitHub')).toBeVisible();
  await expect(history.getByText('updated this issue through GitHub')).toBeVisible();
  await expect(history.getByText('moved this issue', { exact: true })).toBeVisible();
  await expect(history.locator('span.grow').filter({ hasText: 'through GitHub' })).toHaveCount(2);
});
