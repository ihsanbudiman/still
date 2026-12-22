import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const tabs = ['Board', 'Backlog', 'All issues', 'Timeline', 'Burndown'];
const reference = pathToFileURL(resolve('..', 'mockups/list-view.html')).href;
const widths = [1440, 1024, 760, 390];

async function openBoard(page: Page) {
  await page.goto('/p/WR');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.evaluate(() => document.fonts.ready);
}

async function checkAccessibility(page: Page) {
  const audit = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(
    audit.violations.map(({ id, nodes }) => ({ id, nodes: nodes.map((node) => node.target) }))
  ).toEqual([]);
}

async function checkLayout(page: Page, width: number) {
  await expect(page.getByRole('tab')).toHaveCount(5);
  for (const [index, name] of tabs.entries()) {
    const tab = page.getByRole('tab').nth(index);
    await expect(tab).toHaveAccessibleName(name);
    await expect(tab).toBeInViewport({ ratio: 0.95 });
  }
  const sizes = await page.evaluate(() => ({
    width: document.documentElement.scrollWidth,
    font: getComputedStyle(document.body).fontSize,
    sidebar: document.querySelector('aside')?.getBoundingClientRect().width ?? 0
  }));
  expect(sizes.width).toBeLessThanOrEqual(width);
  expect(sizes.font).toBe('13px');
  if (width > 860) expect(sizes.sidebar).toBe(240);
}

for (const colorScheme of ['light', 'dark'] as const) {
  for (const width of widths) {
    test(`project shell at ${width}px in ${colorScheme}`, async ({
      browser,
      baseURL
    }, testInfo) => {
      const context = await browser.newContext({
        baseURL,
        colorScheme,
        reducedMotion: 'reduce',
        viewport: { width, height: 900 }
      });
      try {
        const prototype = await context.newPage();
        await prototype.route(/^https?:/, (route) => route.abort());
        await prototype.goto(reference);
        await expect(prototype.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
          'aria-selected',
          'true'
        );
        const referenceTabs = await prototype.getByRole('tablist').boundingBox();
        const referenceColumn = await prototype.locator('.kc').first().boundingBox();
        await testInfo.attach('reference', {
          body: await prototype.screenshot({ path: testInfo.outputPath('reference.png') }),
          contentType: 'image/png'
        });
        await prototype.close();

        const page = await context.newPage();
        const failures: string[] = [];
        page.on('pageerror', (error) => failures.push(error.message));
        page.on('console', (msg) => {
          if (msg.type() === 'error') failures.push(msg.text());
        });
        await page.route(/^https?:/, (route) => {
          if (new URL(route.request().url()).origin === new URL(baseURL!).origin)
            return route.continue();
          failures.push('Unexpected external request');
          return route.abort();
        });
        await openBoard(page);
        await checkLayout(page, width);
        await testInfo.attach('application', {
          body: await page.screenshot({ path: testInfo.outputPath('application.png') }),
          contentType: 'image/png'
        });
        const viewTabs = await page.getByRole('tablist').boundingBox();
        const column = await page.getByRole('region', { name: 'To do', exact: true }).boundingBox();
        expect(Math.abs(viewTabs!.x - referenceTabs!.x)).toBeLessThanOrEqual(3);
        expect(Math.abs(viewTabs!.y - referenceTabs!.y)).toBeLessThanOrEqual(3);
        expect(Math.abs(column!.x - referenceColumn!.x)).toBeLessThanOrEqual(3);
        expect(Math.abs(column!.width - referenceColumn!.width)).toBeLessThanOrEqual(5);
        expect(await page.evaluate(() => document.fonts.check('13px "Geist Variable"'))).toBe(true);
        await checkAccessibility(page);
        expect(failures).toEqual([]);
      } finally {
        await context.close();
      }
    });
  }
}

test('My work returns to the open assigned Board from every project view', async ({ page }) => {
  await openBoard(page);
  for (const name of tabs) {
    await page.getByRole('tab', { name, exact: true }).click();
    await expect(page.getByRole('tab', { name, exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
    await page.getByRole('link', { name: /My work\s*5/ }).click();
    await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
    await expect(page).toHaveURL(
      (url) =>
        url.searchParams.get('assignee') === 'me' &&
        url.searchParams.get('status') === 'open' &&
        url.searchParams.get('sprint') === 'all'
    );
    const cards = page.locator('[data-issue-key]');
    await expect(cards).toHaveCount(5);
    expect(
      await cards.evaluateAll((nodes) =>
        nodes.map((node) => node.getAttribute('data-issue-key')).sort()
      )
    ).toEqual(['WR-10', 'WR-13', 'WR-16', 'WR-19', 'WR-25']);
  }
  await page.reload();
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
});

test('keyboard commands respect the active input and close with Escape', async ({ page }) => {
  await openBoard(page);
  for (const shortcut of ['Control+k', 'Meta+k', 'c', '?']) {
    await page.keyboard.press(shortcut);
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    if (shortcut !== 'Meta+k') await checkAccessibility(page);
    if (shortcut !== '?') {
      await page.keyboard.type('c?/hello');
      await expect(dialog).toHaveCount(1);
      await expect(dialog.locator('input:focus,textarea:focus')).toHaveValue('c?/hello');
    }
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
  }
  await page.keyboard.press('/');
  await expect(page.locator('input:focus')).toHaveCount(1);
});

test('changing theme persists and resetting follows the system', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' });
  await openBoard(page);
  const profile = page
    .getByRole('complementary', { name: 'Sidebar' })
    .getByRole('button', { name: 'Rani Putri', exact: true });
  const background = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  const light = await background();
  await profile.click();
  await page.getByRole('menuitem', { name: 'Switch light or dark' }).click();
  await expect.poll(background).not.toBe(light);
  const dark = await background();
  await page.reload();
  await expect(profile).toBeVisible();
  expect(await background()).toBe(dark);
  await profile.click();
  await page.getByRole('menuitem', { name: 'Use system theme' }).click();
  await expect.poll(background).toBe(light);
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect.poll(background).toBe(dark);
});

test('narrow screen drawer navigates and returns focus when dismissed', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openBoard(page);
  const toggle = page.getByRole('button', { name: 'Toggle sidebar' });
  const sidebar = page.getByRole('complementary', { name: 'Sidebar' });
  await expect(sidebar).not.toBeVisible();
  await toggle.click();
  await expect(sidebar).toBeVisible();
  await checkAccessibility(page);
  expect((await sidebar.boundingBox())?.width).toBe(270);
  await page.keyboard.press('Escape');
  await expect(sidebar).not.toBeVisible();
  await expect(toggle).toBeFocused();
  await toggle.click();
  await sidebar.getByRole('link', { name: /My work/ }).click();
  await expect(sidebar).not.toBeVisible();
  await expect(page.getByText('Reprint any receipt from the last 90 days')).toBeVisible();
  await expect(page.getByText('Choose the default receipt template')).toHaveCount(0);
  await expect(page.getByText('Move stock between branches')).toHaveCount(0);
});

test('root and direct project links land on Board with browser navigation intact', async ({
  page
}) => {
  for (const path of ['/', '/p/WR', '/p/WR/board']) {
    await page.goto(path);
    await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
  }
  await page.getByRole('tab', { name: 'Burndown' }).click();
  await expect(page).toHaveURL(/\/burndown$/);
  await page.reload();
  await expect(page.getByRole('tab', { name: 'Burndown' })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.goBack();
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
});

test('keyboard navigation inside the project tab list wraps and activates on request', async ({
  page
}) => {
  await openBoard(page);
  const board = page.getByRole('tab', { name: 'Board', exact: true });
  const burndown = page.getByRole('tab', { name: 'Burndown' });
  await board.focus();
  await page.keyboard.press('ArrowLeft');
  await expect(burndown).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(burndown).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Home');
  await expect(board).toBeFocused();
  await page.keyboard.press('Space');
  await expect(board).toHaveAttribute('aria-selected', 'true');
});

test('board search filters visible results, survives reload, and clears an empty view', async ({
  page
}) => {
  await openBoard(page);
  const input = page.getByRole('textbox', { name: 'Filter by text or name' });
  await input.fill('duplicate sale');
  await expect(page.locator('[data-issue-key]')).toHaveCount(1);
  await expect(page.locator('[data-issue-key="WR-7"]')).toBeVisible();
  await page.reload();
  await expect(input).toHaveValue('duplicate sale');
  await input.fill('no such sale or issue');
  await expect(page.getByText('No matching issues')).toBeVisible();
  await page.getByRole('button', { name: 'Clear filters', exact: true }).click();
  await expect(input).toHaveValue('');
  await expect(page.locator('[data-issue-key="WR-7"]')).toBeVisible();
});

for (const width of [1440, 1024, 390]) {
  test(`issue panel opens with Enter and dismisses at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await openBoard(page);
    const card = page.locator('[data-issue-key="WR-11"]');
    await card.focus();
    await page.keyboard.press('Enter');
    const panel = page.getByRole('dialog');
    await expect(panel).toBeVisible();
    await expect(panel).toContainText('Stock goes negative when a refund is cancelled');
    await expect.poll(async () => (await panel.boundingBox())?.width).toBe(Math.min(width, 470));
    await expect(panel).toBeInViewport({ ratio: 0.98 });
    if (width === 1440 || width === 390) await checkAccessibility(page);
    await page.keyboard.press('Escape');
    await expect(panel).not.toBeVisible();
    await expect(card).toBeFocused();
  });
}

test('command palette finds a card and opens its direct link', async ({ page }) => {
  await openBoard(page);
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await page.keyboard.type('WR-11');
  await expect(dialog.getByRole('option', { name: /Stock goes negative/ })).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL((url) => url.searchParams.get('issue') === 'WR-11');
  await expect(dialog).toContainText('Stock goes negative when a refund is cancelled');
  await page.reload();
  await expect(dialog).toContainText('Stock goes negative when a refund is cancelled');
  await page.keyboard.press('Escape');
  await expect(dialog).not.toBeVisible();
  await expect(page).toHaveURL((url) => !url.searchParams.has('issue'));
});
