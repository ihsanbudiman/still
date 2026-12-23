import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import type { Issue, Label } from '../src/lib/api/client';
import type { Page, Locator } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const key = (scope: Page | Locator, id: string) => scope.locator('[data-issue-key="' + id + '"]');
const keys = (page: Page) =>
  page
    .locator('[data-issue-key]')
    .evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-issue-key')));

async function seedTree(page: Page) {
  const project = await newProject(page.request);
  const label = await write<Label>(
    page.request,
    'POST',
    project.route + '/labels',
    { name: 'Checkouts', color: '#465BC9' },
    201
  );
  const me = project.me.user.id;
  const epic = await project.create('Improve the checkout experience', { type: 'epic' });
  const story = await project.create('Offer receipts by email', {
    type: 'story',
    parentId: epic.id,
    assigneeId: me,
    labelIds: [label.id],
    points: 5
  });
  const child = await project.create('Write a receipt template', {
    type: 'subtask',
    parentId: story.id,
    assigneeId: me,
    priority: 'low'
  });
  const bug = await project.create('Correct rounding at checkout', {
    type: 'bug',
    parentId: epic.id,
    labelIds: [label.id],
    points: 3,
    priority: 'high',
    flagged: true,
    dueDate: '2026-01-15'
  });
  const done = await project.create('Print a test receipt', {
    type: 'task',
    assigneeId: me,
    columnId: project.options.columns[3].id,
    points: 2
  });
  const path = '/p/' + project.key + '/issues';
  return { project, path, epic, story, child, bug, done };
}

test('All issues loads by root, keeps matching ancestors and scrolls back to the originating row', async ({
  page
}) => {
  const { path, epic, story, child, bug, done } = await seedTree(page);
  const boardReads: string[] = [];
  page.on('request', (req) => {
    if (req.url().endsWith('/cards')) boardReads.push(req.url());
  });
  await page.goto(path + '?limit=1');
  await expect.poll(() => keys(page)).toEqual([epic.key, story.key, child.key, bug.key]);
  expect(boardReads).toEqual([]);
  await expect(page.getByText('Page 1 of 2', { exact: true })).toBeVisible();
  await expect(page.getByText('10 points', { exact: true })).toBeVisible();
  await button(page, 'Toggle children of ' + story.key).click();
  await expect(key(page, child.key)).toHaveCount(0);
  await button(page, 'Toggle children of ' + story.key).click();
  await button(page, 'Next page').click();
  await expect.poll(() => keys(page)).toEqual([done.key]);
  await page.reload();
  await expect(key(page, done.key)).toBeVisible();
  await button(page, 'Previous page').click();
  const search = page.getByLabel('Filter by text or name', { exact: true });
  await search.fill('template');
  await expect.poll(() => keys(page)).toEqual([epic.key, story.key, child.key]);
  for (const width of [1024, 390]) {
    await page.setViewportSize({ width, height: 844 });
    for (const issue of [epic, story, child]) {
      const title = key(page, issue.key).getByText(issue.title, { exact: true });
      await expect(title).toBeVisible();
      expect((await title.boundingBox())!.width).toBeGreaterThan(70);
    }
  }
  await expect(page.getByRole('checkbox', { name: 'Select ' + epic.key, exact: true })).toHaveCount(
    0
  );
  await expect(page.getByText('1 issue', { exact: true })).toBeVisible();
  await expect(page).toHaveURL(
    (url) => url.searchParams.get('q') === 'template' && !url.searchParams.get('page')
  );
  await key(page, child.key).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog')).toContainText(child.title);
  await page.keyboard.press('Escape');
  await expect(key(page, child.key)).toBeFocused();
  await expect(search).toHaveValue('template');
  await button(page, 'Clear').click();
  await expect.poll(() => keys(page)).toEqual([epic.key, story.key, child.key, bug.key]);
});

test('a preset, grouping, display choices and read-only query follow the visible list', async ({
  page
}) => {
  const { path, bug, epic, child, done } = await seedTree(page);
  await page.goto(path);
  await button(page, 'Default view').click();
  await page.getByRole('menuitemcheckbox', { name: 'Open bugs' }).click();
  await expect(page).toHaveURL(
    (url) => url.searchParams.get('type') === 'bug' && url.searchParams.get('status') === 'open'
  );
  await expect.poll(() => keys(page)).toEqual([epic.key, bug.key]);
  await button(page, 'JQL').click();
  const query = page.getByRole('textbox', { name: /Jira query/i });
  await expect(query).toHaveAttribute('readonly', '');
  expect((await query.inputValue()).toLowerCase()).toContain('bug');
  await page.keyboard.press('Escape');
  await button(page, 'Clear').click();
  await button(page, 'Display').click();
  const popup = page.getByRole('dialog', { name: 'Display' });
  await popup
    .getByRole('group', { name: 'Group by' })
    .getByRole('button', { name: 'Status', exact: true })
    .click();
  await expect(page).toHaveURL((url) => url.searchParams.get('group') === 'status');
  if (!(await popup.isVisible())) await button(page, 'Display').click();
  await popup
    .getByRole('group', { name: 'Columns' })
    .getByRole('button', { name: 'Points', exact: true })
    .click();
  await page.keyboard.press('Escape');
  await expect(key(page, epic.key)).toHaveCount(0);
  await expect(key(page, child.key)).toBeVisible();
  await expect(key(page, done.key)).toBeVisible();
  await page.reload();
  await expect(page.getByRole('table', { name: 'All issues' })).toBeVisible();
  await expect(page.getByRole('columnheader', { name: /Points/ })).toHaveCount(0);
  await page.getByRole('link', { name: /My work\s*1$/ }).click();
  await expect(page).toHaveURL(/\/board\?/);
  await expect(page.locator('[data-issue-key]')).toHaveCount(1);
});

test('keyboard selection submits one atomic bulk edit and clears selection on filter change', async ({
  page
}) => {
  const { project, path, story, child, bug } = await seedTree(page);
  await page.goto(path);
  await key(page, story.key).focus();
  await page.keyboard.press('x');
  await page.keyboard.press('j');
  await expect(key(page, child.key)).toBeFocused();
  await page.keyboard.press('x');
  const group = page.getByRole('group', { name: 'Bulk actions' });
  await expect(group).toContainText('2 selected');
  const all = page.getByRole('checkbox', { name: 'Select all visible issues' });
  await expect(all).toHaveJSProperty('indeterminate', true);
  await button(group, 'Priority').click();
  const sent = page.waitForResponse(
    (res) => res.url().endsWith('/issues/bulk') && res.request().method() === 'POST'
  );
  await button(page.getByRole('dialog'), 'Highest').click();
  const response = await sent;
  expect(response.status()).toBe(200);
  expect(
    response
      .request()
      .postDataJSON()
      .items.map((item: Issue) => item.id)
      .sort()
  ).toEqual([story.id, child.id].sort());
  expect((await project.get(story.number)).priority).toBe('highest');
  expect((await project.get(child.number)).priority).toBe('highest');
  expect((await project.get(bug.number)).priority).toBe('high');
  await page.reload();
  await page.getByRole('checkbox', { name: 'Select ' + bug.key, exact: true }).check();
  await expect(group).toContainText('1 selected');
  await page.getByLabel('Filter by text or name', { exact: true }).fill('template');
  await expect(page).toHaveURL((url) => url.searchParams.get('q') === 'template');
  await expect(group).toHaveCount(0);
});

for (const theme of ['light', 'dark'] as const) {
  for (const width of [1440, 1024, 760, 390]) {
    test('All issues at ' + width + 'px in ' + theme, async ({ page }, info) => {
      const { path, bug } = await seedTree(page);
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
      await page.goto(path);
      const table = page.getByRole('table', { name: 'All issues' });
      await expect(table).toBeVisible();
      await expect(key(page, bug.key)).toBeInViewport();
      await expect(button(page, 'Filter')).toBeInViewport();
      await expect(button(page, 'Display')).toBeInViewport();
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        width + 1
      );
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: info.outputPath('issues.png'), animations: 'disabled' });
      if (width === 390 || width === 1440) {
        const audit = await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
          .analyze();
        expect(
          audit.violations.map((v) => ({ id: v.id, targets: v.nodes.map((n) => n.target) }))
        ).toEqual([]);
      }
      await button(table, 'More actions for ' + bug.key).click();
      await expect(page.getByRole('dialog')).toBeInViewport({ ratio: 0.95 });
      await page.keyboard.press('Escape');
      await expect(button(table, 'More actions for ' + bug.key)).toBeFocused();
    });
  }
}
