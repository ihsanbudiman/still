import type { Page } from '@playwright/test';
import { test, expect } from './fixtures';
import { refocus } from './account-fixtures';
import { boardURL, card } from './board-fixtures';
import { createPage, article } from './collaboration-fixtures';
import { newProject } from './issue-fixtures';

const sidebar = (page: Page) => page.getByRole('complementary', { name: 'Sidebar' });
const status = (page: Page, text: string) => page.getByRole('status').filter({ hasText: text });

async function hold(page: Page, url: string) {
  const seen = Promise.withResolvers<void>();
  const wait = Promise.withResolvers<void>();
  await page.route(url, async (route) => {
    seen.resolve();
    await wait.promise;
    await route.continue();
  });
  return { started: seen.promise, release: wait.resolve };
}

test('opening the board from another view loads inside the mounted shell', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Arrives later');
  await page.goto('/p/' + p.key + '/issues');
  await expect(page.getByText('Arrives later')).toBeVisible();
  const shell = await sidebar(page).elementHandle();
  const cards = await hold(page, '**/boards/*/cards');
  for (const [tab, message] of [
    ['Backlog', 'Loading backlog…'],
    ['Board', 'Loading board…']
  ]) {
    await page.getByRole('tab', { name: tab, exact: true }).click();
    await cards.started;
    await expect(status(page, message)).toBeVisible();
    await expect(page.getByRole('tab')).toHaveCount(5);
    await expect(page.getByRole('tab', { name: tab, exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
  }
  cards.release();
  await expect(card(page, issue.key)).toBeVisible();
  expect(await shell!.evaluate((node) => node.isConnected)).toBe(true);
});

test('opening another project keeps the sidebar and tabs while it loads', async ({ page }) => {
  const from = await newProject(page.request);
  const to = await newProject(page.request);
  const issue = await to.create('Second project');
  await page.goto(boardURL(from));
  await expect(page.getByRole('tab')).toHaveCount(5);
  const options = await hold(page, '**/projects/' + to.key + '/issue-options');
  await sidebar(page)
    .getByRole('link', { name: new RegExp(to.key) })
    .click();
  await options.started;
  await expect(status(page, 'Loading project…')).toBeVisible();
  await expect(sidebar(page)).toBeVisible();
  await expect(page.getByRole('tab')).toHaveCount(5);
  await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toContainText(to.key);
  options.release();
  await expect(card(page, issue.key)).toBeVisible();
});

test('moving between pages keeps the shell mounted', async ({ page }) => {
  const p = await newProject(page.request);
  await createPage(page, p, 'First page', 'One');
  await createPage(page, p, 'Second page', 'Two');
  await page.goto('/p/' + p.key + '/docs');
  const docs = page.getByRole('navigation', { name: 'Docs sidebar' });
  await docs.getByRole('link', { name: 'First page' }).click();
  await expect(article(page)).toHaveText('One');
  const shell = await sidebar(page).elementHandle();
  const locator = await hold(page, '**/docs/*/summary');
  await docs.getByRole('link', { name: 'Second page' }).click();
  await locator.started;
  await expect(article(page)).toHaveText('Two');
  locator.release();
  expect(await shell!.evaluate((node) => node.isConnected)).toBe(true);
});

test('returning to the tab keeps the page in place unless the session check is slow', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Stays put');
  await page.goto(boardURL(p));
  await expect(card(page, issue.key)).toBeVisible();
  const title = await page.title();
  // Record every state the page passes through, not only what a poll can see.
  await page.evaluate(() => {
    const session = document.getElementById('still-session')!;
    const seen: string[] = [];
    Object.assign(window, { seen });
    new MutationObserver(() =>
      seen.push(session.style.display + (session.inert ? ' inert' : '') + ' ' + document.title)
    ).observe(session, { attributes: true });
  });
  const seen = () => page.evaluate(() => (window as unknown as { seen: string[] }).seen);
  await refocus(page);
  await expect.poll(seen).toContain('contents ' + title);
  expect((await seen()).filter((state) => !state.startsWith('contents'))).toEqual([]);
  expect((await seen()).filter((state) => !state.endsWith(title))).toEqual([]);

  const identity = await hold(page, '**/api/v1/me');
  await refocus(page);
  await identity.started;
  await expect(status(page, 'Checking your session…')).toBeVisible();
  await expect(card(page, issue.key)).toBeHidden();
  identity.release();
  await expect(card(page, issue.key)).toBeVisible();
});
