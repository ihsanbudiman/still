import type { Locator } from '@playwright/test';
import { expect, test } from './fixtures';
import { boardURL, button, card, combo } from './board-fixtures';
import { newProject } from './issue-fixtures';

async function flat(element: Locator) {
  await expect(element).toHaveCSS('outline-style', 'none');
  await expect(element).toHaveCSS('box-shadow', 'none');
  for (const edge of ['top', 'right', 'bottom', 'left']) {
    await expect(element).toHaveCSS('border-' + edge + '-width', '0px');
  }
}

async function keyboardFocus(element: Locator, axis: 'left' | 'bottom') {
  await expect(element).toBeFocused();
  await expect(element).toHaveCSS('outline-style', 'none');
  const offset = axis === 'left' ? /3px 0px/ : /0px -2px/;
  await expect(element).toHaveCSS('box-shadow', offset);
  await expect(element).toHaveCSS('box-shadow', /inset/);
}

for (const [width, colorScheme] of [
  [1440, 'light'],
  [390, 'dark']
] as const) {
  test(
    'Board and inline issue fields stay flat through selection and focus return at ' + width + 'px',
    async ({ page }, info) => {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
      const project = await newProject(page.request);
      const issue = await project.create('Trace a returned order');
      await page.goto(boardURL(project));
      const tile = card(page, issue.key);
      await expect(tile).toBeVisible();
      await flat(tile);
      await tile.hover();
      await flat(tile);
      await info.attach('Card on hover', {
        body: await tile.locator('..').screenshot(),
        contentType: 'image/png'
      });
      await tile.click();
      const panel = page.getByRole('dialog', { name: issue.title });
      const assignee = combo(panel, 'Assignee');
      await expect(assignee).toBeVisible();
      await assignee.click();
      await assignee.selectOption(project.me.user.id);
      await expect(assignee).toHaveValue(project.me.user.id);
      await page.mouse.move(1, 1);
      await expect(assignee).toBeFocused();
      await flat(assignee);
      const space = await assignee.evaluate((el) => ({
        select: el.getBoundingClientRect().width,
        row: el.parentElement!.getBoundingClientRect().width
      }));
      expect(space.select).toBeLessThan(space.row - 24);
      await info.attach('Assignee after mouse selection', {
        body: await panel.screenshot(),
        contentType: 'image/png'
      });
      await page.keyboard.press('Tab');
      await keyboardFocus(combo(panel, 'Priority'), 'bottom');
      await page.keyboard.press('Shift+Tab');
      await keyboardFocus(assignee, 'bottom');
      await page.keyboard.press('Shift+Tab');
      await expect(combo(panel, 'Status')).toBeFocused();
      await expect(panel.locator('.status .badge')).toHaveCSS('text-decoration-line', 'underline');
      const points = panel.getByLabel('Points', { exact: true });
      await points.press('Shift+Tab');
      await page.keyboard.press('Tab');
      await keyboardFocus(points, 'bottom');
      await button(panel, 'More fields').click();
      for (const label of ['Priority', 'Sprint', 'Reporter']) {
        const field = combo(panel, label);
        await field.click();
        await field.selectOption(await field.inputValue());
        await flat(field);
      }
      await button(panel, 'Save changes').click();
      await expect
        .poll(async () => (await project.get(issue.number)).assignee?.id)
        .toBe(project.me.user.id);
      await button(panel, 'Close').click();
      await expect(tile).toBeFocused();
      await flat(tile);
      await tile.press('Enter');
      await expect(panel).toBeVisible();
      await page.keyboard.press('Escape');
      await keyboardFocus(tile, 'left');
      await info.attach('Card after keyboard dismissal', {
        body: await tile.locator('..').screenshot(),
        contentType: 'image/png'
      });
      await tile.click();
      await expect(panel).toBeVisible();
      await flat(tile);
    }
  );
}

test('Menus restore a keyboard cue and drop it when the pointer takes over', async ({ page }) => {
  await page.goto('/p/WR/board');
  const display = button(page, 'Display');
  await display.press('Enter');
  const menu = page.getByRole('menu');
  await expect(menu).toBeVisible();
  await page.keyboard.press('ArrowDown');
  const option = menu.locator(':focus');
  await expect(option).toBeVisible();
  await keyboardFocus(option, 'bottom');
  await page.keyboard.press('Escape');
  await keyboardFocus(display, 'bottom');
  await display.click();
  await expect(menu).toBeVisible();
  await page.mouse.click(1, 1);
  await expect(menu).toBeHidden();
  await expect(display).toHaveCSS('outline-style', 'none');
  await expect(display).not.toHaveCSS('box-shadow', /0px -2px/);
});

test.describe('Touch controls', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 }, colorScheme: 'dark' });

  test('Tapping inline properties and dismissing the panel never paints a focus box', async ({
    page
  }) => {
    await page.goto('/p/WR/board');
    const tile = card(page, 'WR-11');
    await tile.tap();
    const panel = page.getByRole('dialog');
    const assignee = combo(panel, 'Assignee');
    await assignee.tap();
    await assignee.selectOption(await assignee.inputValue());
    await flat(assignee);
    const points = panel.getByLabel('Points', { exact: true });
    await points.tap();
    await expect(points).toBeFocused();
    await flat(points);
    await button(panel, 'Close').tap();
    await expect(panel).toBeHidden();
    await expect(tile).toBeFocused();
    await flat(tile);
    await button(page, 'Create').tap();
    const title = page.getByRole('textbox', { name: 'Issue title', exact: true });
    await expect(title).toBeFocused();
    await flat(title);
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
  await keyboardFocus(pill, 'bottom');
  await expect(pill).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
});

// Check the rendered pixels as opaque sticky headers can cover a valid computed style.
async function visibleScrollMark(region: Locator) {
  await expect(region).toBeFocused();
  const shot = await region.screenshot({ scale: 'css', animations: 'disabled' });
  const difference = await region.evaluate(async (el, encoded) => {
    const img = new Image();
    img.src = 'data:image/png;base64,' + encoded;
    await img.decode();
    const canvas = document.createElement('canvas');
    canvas.width = 2;
    canvas.height = 1;
    const ctx = canvas.getContext('2d')!;
    ctx.drawImage(img, 1, 12, 1, 1, 0, 0, 1, 1);
    ctx.fillStyle = getComputedStyle(el, '::before').backgroundColor;
    ctx.fillRect(1, 0, 1, 1);
    const pixels = ctx.getImageData(0, 0, 2, 1).data;
    return Math.max(...[0, 1, 2, 3].map((i) => Math.abs(pixels[i] - pixels[i + 4])));
  }, shot.toString('base64'));
  expect(difference, 'keyboard marker must be painted above scrolled content').toBeLessThanOrEqual(
    4
  );
  return shot;
}

for (const [path, label] of [
  ['board', 'Team board'],
  ['timeline', 'Project timeline'],
  ['issues', 'Issue list']
] as const) {
  test(label + ' draws its focus mark above scrolled content', async ({ page }, info) => {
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
    const body = await visibleScrollMark(region);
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
