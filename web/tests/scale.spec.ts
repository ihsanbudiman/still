import { test, expect } from './fixtures';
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
      filterLast: search,
      list: Date.now() - listStart
    })
  );
});
