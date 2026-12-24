import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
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
      adminState,
      baseURL
    }, testInfo) => {
      const context = await browser.newContext({
        baseURL,
        storageState: adminState,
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
  // Use the browser's reload so the history under test is left intact.
  await Promise.all([page.waitForEvent('load'), page.evaluate(() => location.reload())]);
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

test('repeated card visits preserve the previous page and direct links close in place', async ({
  page
}) => {
  await page.goto('/');
  await page.getByRole('link', { name: /My work/ }).click();
  const card = page.locator('[data-issue-key="WR-16"]');
  for (let i = 0; i < 3; i++) {
    await card.click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page).toHaveURL(
      (url) => url.searchParams.get('assignee') === 'me' && !url.searchParams.has('issue')
    );
  }
  await page.goBack();
  await expect(page).toHaveURL((url) => url.pathname === '/' && !url.search);
  await page.goto('/p/WR/board?issue=WR-11');
  await expect(page.getByRole('dialog')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL((url) => url.pathname === '/p/WR/board' && !url.search);
});

test('project tabs retain keyboard focus on the first navigation from root', async ({ page }) => {
  await page.goto('/');
  await page.getByRole('tab', { name: 'Board', exact: true }).focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Enter');
  const backlog = page.getByRole('tab', { name: 'Backlog' });
  await expect(backlog).toHaveAttribute('aria-selected', 'true');
  await expect(backlog).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'All issues' })).toBeFocused();
});

for (const width of [390, 760, 1024]) {
  test(`J and K reveal the entire focused card at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 650 });
    await page.goto('/');
    const cards = page.locator('[data-issue-key]');
    await expect(cards).toHaveCount(12);
    let previous = -1;
    for (const i of [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 10, 9, 8, 7]) {
      await page.keyboard.press(i > previous ? 'j' : 'k');
      previous = i;
      await expect(cards.nth(i)).toBeFocused();
      await expect(cards.nth(i)).toBeInViewport({ ratio: 0.99 });
    }
  });
}

test('collapsed assignee control shows its keyboard focus outline', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 768 });
  await openBoard(page);
  await page.getByRole('button', { name: /Default view/ }).focus();
  await page.keyboard.press('Tab');
  const trigger = page.getByRole('button', { name: /Filter by assignee/ });
  await expect(trigger).toBeFocused();
  await expect(trigger).toHaveCSS('outline-style', 'solid');
  await expect(trigger).toHaveCSS('outline-width', '2px');
});

test('active sidebar project and view tab use the raised surface shadow', async ({ page }) => {
  await openBoard(page);
  const activeProject = page
    .getByRole('complementary', { name: 'Sidebar' })
    .getByRole('navigation', { name: 'Projects' })
    .locator('a[aria-current="page"]');
  await expect(activeProject).toBeVisible();
  const activeTab = page.getByRole('tab', { name: 'Board', exact: true });
  const raised = await page.evaluate(() => {
    const probe = document.createElement('div');
    probe.style.boxShadow = 'var(--raised)';
    document.body.append(probe);
    const shadow = getComputedStyle(probe).boxShadow;
    probe.remove();
    return shadow;
  });
  expect(raised).not.toBe('none');
  expect(raised).toMatch(/0px 0px 0px 1px/);
  for (const element of [activeProject, activeTab]) {
    const shadow = await element.evaluate((el) => getComputedStyle(el).boxShadow);
    expect(shadow).not.toBe('none');
    expect(shadow).toBe(raised);
  }
});

test('short viewports allow keyboard scrolling in the issue panel and shortcuts', async ({
  page
}) => {
  await page.setViewportSize({ width: 760, height: 360 });
  await openBoard(page);
  for (const key of ['Enter', '?']) {
    await page.locator('[data-issue-key="WR-11"]').focus();
    await page.keyboard.press(key);
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await checkAccessibility(page);
    const name = key === 'Enter' ? 'Issue details' : 'Keyboard shortcuts';
    const content = dialog.getByRole('region', { name, exact: true });
    await expect(content).toHaveAttribute('tabindex', '0');
    if (key === 'Enter') {
      // The watcher controls can arrive after the dialog's initial focus.
      await expect(
        dialog.getByRole('button', { name: /^(Unw|W)atch, \d+ watching$/ })
      ).toBeVisible();
      const controls = dialog.locator('header.header-row').locator('button:enabled, a[href]');
      await controls.first().focus();
      for (const control of await controls.all()) {
        // Some system Tab settings skip links. Every header button must be reachable.
        if (await control.evaluate((el) => el.matches('a[href]:not(:focus)'))) continue;
        await expect(control).toBeFocused();
        await page.keyboard.press('Tab');
      }
    } else {
      await dialog.getByRole('button', { name: 'Close', exact: true }).press('Tab');
    }
    await expect(content).toBeFocused();
    await page.keyboard.press('PageDown');
    await expect.poll(() => content.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
    await page.keyboard.press('Escape');
    await expect(dialog).not.toBeVisible();
  }
});

test('a previously opened drawer stays dismissed across desktop and mobile resizes', async ({
  page
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openBoard(page);
  await page.getByRole('button', { name: 'Toggle sidebar' }).click();
  await expect(page.getByRole('dialog', { name: 'Navigation' })).toBeVisible();
  await page.setViewportSize({ width: 1024, height: 844 });
  await expect(page.getByRole('dialog', { name: 'Navigation' })).not.toBeVisible();
  await page.locator('[data-issue-key="WR-11"]').click();
  const panel = page.getByRole('dialog', { name: /Stock goes negative/ });
  await expect(panel).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(panel).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(1);
  await expect(page.getByRole('dialog', { name: 'Navigation' })).toHaveCount(0);
});

test('a reloaded issue closes to one board entry with the original filters', async ({ page }) => {
  await page.goto('/');
  await page.getByRole('link', { name: /My work/ }).click();
  await page.locator('[data-issue-key="WR-16"]').click();
  await expect(page.getByRole('dialog')).toBeVisible();
  await Promise.all([page.waitForEvent('load'), page.evaluate(() => location.reload())]);
  await expect(page.getByRole('dialog')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.locator('[data-issue-key]')).toHaveCount(5);
  await expect(page).toHaveURL(
    (url) => url.searchParams.get('assignee') === 'me' && !url.searchParams.has('issue')
  );
  await page.goBack();
  await expect(page).toHaveURL((url) => url.pathname === '/' && !url.search);
});

test('Shift+Tab reveals the previous column after crossing a mobile column boundary', async ({
  page
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openBoard(page);
  for (let i = 0; i < 5; i++) await page.keyboard.press('j');
  await expect(page.locator('[data-issue-key="WR-6"]')).toBeFocused();
  const card = page.locator('[data-issue-key="WR-25"]');
  // Header controls and the separate card action button are tab stops too.
  for (let step = 0; step < 5; step++) {
    await page.keyboard.press('Shift+Tab');
    if (await card.evaluate((element) => document.activeElement === element)) break;
  }
  await expect(card).toBeFocused();
  await expect(card).toBeInViewport({ ratio: 0.99 });
  expect((await card.boundingBox())!.x).toBeGreaterThanOrEqual(3);
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(card).toBeFocused();
  await expect(card).toBeInViewport({ ratio: 0.99 });
  expect((await card.boundingBox())!.x).toBeGreaterThanOrEqual(3);
});

test('J reveals the final focused card after the board becomes narrow', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 844 });
  await openBoard(page);
  const last = page.locator('[data-issue-key]').last();
  await last.focus();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.keyboard.press('j');
  await expect(last).toBeFocused();
  await expect(last).toBeInViewport({ ratio: 0.99 });
});

test('the active Board preset exposes its selected state to assistive technology', async ({
  page
}) => {
  await openBoard(page);
  const choice = (name: string) => page.getByRole('menuitemcheckbox', { name, exact: true });
  await page.getByRole('button', { name: 'Default view', exact: true }).click();
  await expect(choice('Default view')).toBeChecked();
  await expect(choice('Open bugs')).not.toBeChecked();
  await choice('Open bugs').click();
  await expect(page).toHaveURL((url) => url.searchParams.get('type') === 'bug');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Open bugs', exact: true }).click();
  await expect(choice('Open bugs')).toBeChecked();
  await expect(choice('Default view')).not.toBeChecked();
  await page.keyboard.press('Escape');
});
