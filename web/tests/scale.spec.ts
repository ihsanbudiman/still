import { test, expect } from './fixtures';
import { button, combo, rows } from './board-fixtures';

test('10k board and list remain searchable and navigable', async ({ page }) => {
  test.setTimeout(90000);
  const started = Date.now();
  await page.goto('/p/LOAD/board');
  const card = page.locator('[data-issue-key]');
  await card.first().waitFor({ timeout: 40000 });
  async function paint() {
    await page.evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
        )
    );
  }
  await paint();
  const firstPaint = Date.now() - started;
  const count = await card.count();
  const nodes = await page.locator('*').count();
  expect(count).toBe(200);
  expect(nodes).toBeLessThan(15000);
  await expect(page.locator('[data-more-cards]')).toHaveCount(4);
  const startedSearch = Date.now();
  await page.getByLabel('Filter by text or name', { exact: true }).fill('LOAD-10000');
  await expect(card).toHaveCount(1, { timeout: 30000 });
  await expect(card).toHaveAttribute('data-issue-key', 'LOAD-10000');
  await paint();
  const search = Date.now() - startedSearch;
  await rows(page, 'Epic');
  const headings = page.locator('[data-lane-heading]');
  await expect(headings).toHaveCount(1);
  await expect(headings).toContainText('LOAD-10500');
  await page.getByLabel('Filter by text or name', { exact: true }).fill('');
  await expect(headings).toHaveCount(20);
  await expect(card).toHaveCount(20);
  const groupedNodes = await page.locator('*').count();
  expect(groupedNodes).toBeLessThan(15000);
  const more = page.locator('[data-more-lanes]');
  await expect(more).toContainText('481 left');
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(headings).toHaveCount(40);
  await expect(card.nth(20)).toBeFocused();
  await expect(card.nth(20)).toHaveAttribute('data-issue-key', 'LOAD-9521');
  await expect(card.nth(20)).toBeInViewport({ ratio: 0.9 });
  const dialog = page.getByRole('dialog');
  await page.keyboard.press('m');
  const row = combo(dialog, 'Epic row');
  await expect(row.locator('option')).toHaveCount(51);
  await button(dialog, 'Next epic row options').click();
  await expect(row.locator('option')).toHaveCount(52);
  const searchRows = dialog.getByLabel('Search epic row');
  await searchRows.fill('LOAD-10500');
  const target = row.locator('option').filter({ hasText: 'LOAD-10500' });
  await expect(target).toHaveCount(1);
  const id = (await target.getAttribute('value'))!;
  await row.selectOption(id);
  await searchRows.fill('LOAD-10001');
  await expect(row).toHaveValue(id);
  await expect(row.locator('option:checked')).toContainText('LOAD-10500');
  await page.keyboard.press('Escape');
  await rows(page, 'None');
  await expect(card).toHaveCount(200);
  await card.first().press('m');
  const position = combo(dialog, 'Position');
  await expect(position.locator('option')).toHaveCount(51);
  await dialog.getByLabel('Search position').fill('LOAD-9997');
  const last = position.locator('option').filter({ hasText: 'LOAD-9997' });
  await expect(last).toHaveCount(1);
  await position.selectOption((await last.getAttribute('value'))!);
  await expect(button(dialog, 'Move issue')).toBeEnabled();
  await page.keyboard.press('Escape');
  await expect(card.first()).toBeFocused();
  const listStart = Date.now();
  await page.getByRole('tab', { name: 'All issues' }).click();
  await page.getByRole('table', { name: 'All issues' }).waitFor({ timeout: 30000 });
  await expect(card).toHaveCount(50, { timeout: 10000 });
  await paint();
  console.log(
    'LOAD_RESULT',
    JSON.stringify({
      firstPaint,
      renderedCards: count,
      nodes,
      groupedNodes,
      filterLast: search,
      list: Date.now() - listStart
    })
  );
});
