import type { Locator } from '@playwright/test';
import { expect, test } from './fixtures';
import { boardURL, button, card, choose, combo, expectValue } from './board-fixtures';
import { newProject } from './issue-fixtures';

async function noOutline(element: Locator) {
  await expect(element).toHaveCSS('outline-style', 'none');
}

async function hasOutline(element: Locator) {
  await expect(element).toHaveCSS('outline-style', 'solid');
  await expect(element).toHaveCSS('outline-width', '2px');
}

async function keyboardFocus(element: Locator) {
  await expect(element).toBeFocused();
  await hasOutline(element);
}

async function compactSelect(element: Locator) {
  const space = await element.evaluate((el) => ({
    select: el.getBoundingClientRect().width,
    row: el.parentElement!.getBoundingClientRect().width
  }));
  expect(space.select).toBeLessThan(space.row - 24);
}

for (const [width, colorScheme] of [
  [1440, 'light'],
  [390, 'dark']
] as const) {
  test(
    'Board cards and inline issue fields match the mockup surfaces and focus at ' + width + 'px',
    async ({ page }, info) => {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
      const project = await newProject(page.request);
      const issue = await project.create('Trace a returned order');
      await page.goto(boardURL(project));
      const sprintFilter = combo(page, 'Sprint');
      await sprintFilter.click();
      await expect(page.locator('.ds-popover')).toBeVisible();
      await choose(sprintFilter, 'none');
      await expectValue(sprintFilter, 'none');
      await page.mouse.move(1, 1);
      await noOutline(sprintFilter);
      const tile = card(page, issue.key);
      await expect(tile).toBeVisible();
      await expect(tile).not.toHaveCSS('box-shadow', 'none');
      await expect(tile).toHaveCSS('box-shadow', /0px 0px 0px 1px/);
      await noOutline(tile);
      const restingShadow = await tile.evaluate((el) => getComputedStyle(el).boxShadow);
      await tile.hover();
      await expect(tile).not.toHaveCSS('box-shadow', restingShadow);
      await expect(tile).toHaveCSS('box-shadow', /0px 3px 8px -2px/);
      await noOutline(tile);
      await info.attach('Card on hover', {
        body: await tile.locator('..').screenshot(),
        contentType: 'image/png'
      });
      await tile.click();
      const panel = page.getByRole('dialog', { name: issue.title });
      await expect(panel).toBeVisible();
      await expect(tile).toHaveAttribute('aria-current', 'true');
      await expect(tile).toHaveCSS('box-shadow', /0px 0px 0px 1\.5px/);
      await noOutline(tile);
      const assignee = combo(panel, 'Assignee');
      await expect(assignee).toBeVisible();
      await choose(assignee, project.me.user.id);
      await expectValue(assignee, project.me.user.id);
      await page.mouse.move(1, 1);
      await expect(assignee).toBeFocused();
      await noOutline(assignee);
      await compactSelect(assignee);
      await info.attach('Assignee after mouse selection', {
        body: await panel.screenshot(),
        contentType: 'image/png'
      });
      await page.keyboard.press('Tab');
      await keyboardFocus(combo(panel, 'Priority'));
      await page.keyboard.press('Shift+Tab');
      await keyboardFocus(assignee);
      await page.keyboard.press('Shift+Tab');
      const status = combo(panel, 'Status');
      await expect(status).toBeFocused();
      await hasOutline(status);
      const points = panel.getByLabel('Points', { exact: true });
      await points.press('Shift+Tab');
      await page.keyboard.press('Tab');
      await expect(points).toBeFocused();
      await noOutline(points);
      await expect(points).toHaveCSS('box-shadow', /0px 0px 0px 1px/);
      await expect(points).not.toHaveCSS('box-shadow', /0px 0px 0px 4px/);
      await button(panel, 'More fields').click();
      for (const label of ['Priority', 'Sprint', 'Reporter', 'Release']) {
        const field = combo(panel, label);
        await expect(field).toBeVisible();
        const current = (await field.getAttribute('data-value')) ?? '';
        await choose(field, current);
        await noOutline(field);
        await compactSelect(field);
      }
      await expect
        .poll(async () => (await project.get(issue.number)).assignee?.id)
        .toBe(project.me.user.id);
      await button(panel, 'Close').click();
      await expect(panel).toBeHidden();
      await expect(tile).toBeFocused();
      await noOutline(tile);
      await expect(tile).not.toHaveCSS('box-shadow', /0px 0px 0px 1\.5px/);
      await tile.press('Enter');
      await expect(panel).toBeVisible();
      await page.keyboard.press('Escape');
      await keyboardFocus(tile);
      await expect(tile).not.toHaveCSS('box-shadow', /0px 0px 0px 1\.5px/);
      await info.attach('Card after keyboard dismissal', {
        body: await tile.locator('..').screenshot(),
        contentType: 'image/png'
      });
      await tile.click();
      await expect(panel).toBeVisible();
      await expect(tile).toHaveAttribute('aria-current', 'true');
      await expect(tile).toHaveCSS('box-shadow', /0px 0px 0px 1\.5px/);
      await noOutline(tile);
    }
  );
}

test('Menus highlight the focused option and restore the Display trigger cue', async ({ page }) => {
  await page.goto('/p/WR/board');
  const display = button(page, 'Display');
  await display.press('Enter');
  const menu = page.getByRole('menu');
  await expect(menu).toBeVisible();
  const option = menu.locator('.ds-option:focus');
  for (let step = 0; step < 6 && !(await option.count()); step++)
    await page.keyboard.press('ArrowDown');
  await expect(option).toBeFocused();
  await noOutline(option);
  const background = await option.evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(background).not.toBe('rgba(0, 0, 0, 0)');
  expect(background).not.toBe('transparent');
  await page.keyboard.press('Escape');
  await keyboardFocus(display);
  await display.click();
  await expect(menu).toBeVisible();
  await page.mouse.click(1, 1);
  await expect(menu).toBeHidden();
  await noOutline(display);
});

test.describe('Touch controls', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 }, colorScheme: 'dark' });

  test('Tapping cards and inline properties leaves no unintended focus rings', async ({ page }) => {
    await page.goto('/p/WR/board');
    const tile = card(page, 'WR-11');
    await tile.tap();
    await expect(tile).toHaveAttribute('aria-current', 'true');
    await noOutline(tile);
    const panel = page.getByRole('dialog');
    const assignee = combo(panel, 'Assignee');
    const current = (await assignee.getAttribute('data-value')) ?? '';
    await assignee.tap();
    const list = page.locator('.ds-popover').last();
    await expect(list).toBeVisible();
    await list
      .locator(
        '[role="option"][data-value="' + current.replace(/\\/g, '\\\\').replace(/"/g, '\\"') + '"]'
      )
      .tap();
    await expect(list).toBeHidden();
    await expect(assignee).toHaveCSS('box-shadow', 'none');
    const points = panel.getByLabel('Points', { exact: true });
    await points.tap();
    await expect(points).toBeFocused();
    await noOutline(points);
    await expect(points).toHaveCSS('box-shadow', 'none');
    await button(panel, 'Close').tap();
    await expect(panel).toBeHidden();
    await expect(tile).toBeFocused();
    await noOutline(tile);
    await button(page, 'Create').tap();
    const title = page.getByRole('textbox', { name: 'Issue title', exact: true });
    await expect(title).toBeFocused();
    await expect(title).toHaveCSS('outline-width', '0px');
    await expect(title).toHaveCSS('box-shadow', 'none');
  });
});

test('Keyboard focus stays visible on selected Display choices', async ({ page }) => {
  await page.goto('/p/WR/issues');
  await button(page, 'Display').press('Enter');
  const display = page.getByRole('dialog', { name: 'Display' });
  const pill = display
    .getByRole('group', { name: 'Columns' })
    .getByRole('button', { pressed: true })
    .first();
  await pill.press('Shift+Tab');
  await page.keyboard.press('Tab');
  await keyboardFocus(pill);
  await expect(pill).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await expect(display).toBeHidden();
});

async function scrollOutline(region: Locator) {
  await expect(region).toBeFocused();
  await expect(region).toHaveCSS('outline-style', 'solid');
  await expect(region).toHaveCSS('outline-width', '2px');
  await expect(region).toHaveCSS('outline-offset', '-2px');
}

for (const [path, label] of [
  ['board', 'Team board'],
  ['timeline', 'Project timeline'],
  ['issues', 'Issue list']
] as const) {
  test(label + ' shows its keyboard focus outline while scrolled', async ({ page }, info) => {
    await page.setViewportSize({ width: 390, height: 440 });
    await page.goto('/p/WR/' + path);
    const region = page.getByRole('region', { name: label, exact: true });
    if (path === 'issues') {
      const all = region.getByRole('checkbox', { name: 'Select all visible issues' });
      await all.check();
      await expect(all).toBeChecked();
      await all.press('Shift+Tab');
    } else {
      await expect(region).toHaveAttribute('tabindex', '0');
      await region.press('Tab');
      await page.keyboard.press('Shift+Tab');
    }
    await expect(region).toBeFocused();
    const scroll = await region.evaluate((el) => {
      el.scrollTo(50, 130);
      return { x: el.scrollLeft, y: el.scrollTop };
    });
    if (path !== 'issues') expect(scroll.x).toBeGreaterThan(0);
    expect(scroll.y).toBeGreaterThan(0);
    await scrollOutline(region);
    const body = await region.screenshot({ scale: 'css', animations: 'disabled' });
    await info.attach(label + ' while scrolled', { body, contentType: 'image/png' });
  });
}

test('High contrast keeps the active Search result distinct while the input owns focus', async ({
  page,
  browserName
}) => {
  test.skip(
    browserName !== 'chromium',
    'The high-contrast check uses Chromium forced-colors emulation.'
  );
  await page.emulateMedia({ forcedColors: 'active' });
  await page.goto('/p/WR/board');
  await expect(card(page, 'WR-11')).toBeVisible();
  await page.keyboard.press('ControlOrMeta+k');
  const dialog = page.getByRole('dialog', { name: 'Search' });
  const current = dialog.getByRole('option', { selected: true });
  await expect(current).toHaveCSS('outline-style', 'solid');
  const first = await current.getAttribute('id');
  await page.keyboard.press('ArrowDown');
  await expect(current).not.toHaveAttribute('id', first!);
  await expect(current).toHaveCSS('outline-width', '2px');
  const search = dialog.locator('input');
  await expect(search).toBeFocused();
  await expect(search).toHaveAttribute(
    'aria-activedescendant',
    (await current.getAttribute('id'))!
  );
  await expect(search).toHaveCSS('outline-style', 'solid');
});
