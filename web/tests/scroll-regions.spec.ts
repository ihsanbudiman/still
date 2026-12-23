import type { Locator, Page } from '@playwright/test';
import { test, expect } from './fixtures';
import { newProject, read, write } from './issue-fixtures';
import { createPage } from './collaboration-fixtures';
import type { InboxItem, Me, Project } from '../src/lib/api/client';

test.use({ viewport: { width: 1200, height: 420 } });

// A screen reader or text search can reveal a label that has no visible box.
// Its row should come into view without scrolling the entire shell away.
async function revealLabel(page: Page, row: Locator, label: Locator) {
  await expect(label).toBeAttached();
  await page.evaluate(() => document.fonts.ready);
  await expect(row).not.toBeInViewport();
  await label.evaluate((element) => element.scrollIntoView({ block: 'center' }));
  await expect(row).toBeInViewport();
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
  expect(
    await page.evaluate(() => document.documentElement.scrollHeight - innerHeight)
  ).toBeLessThanOrEqual(1);
}

test('a private label scrolls its project into the sidebar', async ({ page }) => {
  await page.route('**/api/v1/projects', async (route) => {
    const response = await route.fetch();
    const projects: Project[] = await response.json();
    const extra = Array.from({ length: 60 }, (_, index) => ({
      ...projects[0],
      id: 'layout-' + index,
      key: 'SC' + index,
      name: 'Archive ' + index,
      visibility: 'private'
    }));
    await route.fulfill({ response, json: [...projects, ...extra] });
  });
  await page.goto('/p/WR');
  const nav = page.getByRole('navigation', { name: 'Projects' });
  const link = nav.getByRole('link', { name: 'Archive 59 Private' });
  await revealLabel(page, link, link.getByText('Private', { exact: true }));
  await link.focus();
  await expect(link).toBeFocused();
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toBeInViewport();
});

test('an issue field label reveals the matching All issues row', async ({ page }) => {
  await page.goto('/p/WR/issues');
  const row = page.getByRole('table', { name: 'All issues' }).getByRole('row').last();
  await revealLabel(page, row, row.locator('.sr-only').first());
});

test('an unread label scrolls the matching Inbox notification into view', async ({ page }) => {
  const { user } = await read<Me>(page.request, '/me');
  const items: InboxItem[] = Array.from({ length: 20 }, (_, index) => ({
    id: 'notice-' + index,
    projectKey: 'WR',
    issueKey: 'WR-11',
    actor: user,
    kind: 'mention',
    title: 'Handover ' + index,
    createdAt: '2026-01-01T00:00:00Z',
    read: false
  }));
  await page.route('**/api/v1/inbox?**', (route) =>
    route.fulfill({
      json: { items, unread: items.length, through: items.map((item) => item.id) }
    })
  );
  await page.goto('/inbox');
  const row = page.getByRole('list', { name: 'Notifications' }).getByRole('listitem').last();
  await revealLabel(page, row, row.getByText('Unread:', { exact: true }));
});

test('a permission label scrolls its row inside settings', async ({ page }) => {
  await page.goto('/admin/roles');
  const row = page.getByRole('row').filter({ hasText: 'Manage the workspace' });
  await revealLabel(page, row, row.getByText('Not allowed', { exact: true }).first());
});

test('a child issue status stays in the scrolling issue details', async ({ page }) => {
  const project = await newProject(page.request);
  const parent = await project.create('Plan test coverage', { type: 'story' });
  for (let index = 0; index < 8; index++) {
    await project.create('Review case ' + index, { type: 'subtask', parentId: parent.id });
  }
  await page.goto('/issue/' + parent.key);
  const row = page
    .getByRole('region', { name: 'Issue details' })
    .getByRole('button', { name: /Review case/ })
    .last();
  await revealLabel(page, row, row.getByText('To do', { exact: true }));
});

test('linked issue labels scroll inside the narrow Docs outline', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 550 });
  const project = await newProject(page.request);
  const doc = await createPage(page, project, 'Report plan', 'Implementation checklist');
  for (let index = 0; index < 8; index++) {
    const issue = await project.create('Check link ' + index);
    await write(page.request, 'PUT', '/issues/' + issue.id + '/docs', {
      docId: doc.id,
      linked: true
    });
  }
  await page.goto('/docs/' + doc.id);
  await page.getByRole('button', { name: 'Page details', exact: true }).click();
  const row = page.getByRole('link', { name: /Check link/ }).last();
  await revealLabel(page, row, row.getByText('Open', { exact: true }));
});

test('chart instructions reveal the plot in a short Burndown view', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 340 });
  await page.goto('/p/WR/burndown');
  await revealLabel(
    page,
    page.getByRole('slider', { name: 'Inspect burndown' }),
    page.getByText('Use the arrow keys to move between dates.', { exact: false })
  );
});
