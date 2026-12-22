import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';

test('a long column filters beyond the first slice and preserves its drop boundary', async ({
  page
}) => {
  await page.setViewportSize({ width: 1100, height: 700 });
  const p = await newProject(page.request);
  for (let i = 1; i <= 52; i++) await p.create('Sample card ' + i);
  const path = '/p/' + p.key + '/board';
  await page.goto(path);
  const cards = page.locator('[data-issue-key]');
  const more = page.locator('[data-more-cards]');
  await expect(cards).toHaveCount(50);
  await expect(more).toContainText('2 more');
  const search = page.getByLabel('Filter by text or name', { exact: true });
  await search.fill('Sample card 52');
  await expect(cards).toHaveCount(1);
  await expect(cards).toHaveAttribute('data-issue-key', p.key + '-52');
  await search.fill('');
  await expect(cards).toHaveCount(50);
  await cards.nth(49).focus();
  await page.keyboard.press('j');
  await expect(more).toBeFocused();
  await expect(more).toBeInViewport({ ratio: 0.95 });
  await page.keyboard.press('Enter');
  await expect(cards).toHaveCount(52);
  await expect(cards.nth(50)).toBeFocused();
  await page.reload();
  await expect(cards).toHaveCount(50);
  const moved = page.waitForResponse(
    (r) => r.url().endsWith('/move') && r.request().method() === 'POST'
  );
  await cards.nth(48).dragTo(more);
  expect((await moved).ok()).toBe(true);
  await expect(cards).toHaveCount(52);
  await expect(cards.nth(49)).toHaveAttribute('data-issue-key', p.key + '-49');
  expect((await p.board()).cards.slice(-4).map((i) => i.number)).toEqual([50, 49, 51, 52]);

  await page.reload();
  await expect(cards).toHaveCount(50);
  await page.getByRole('button', { name: 'Add issue to To do', exact: true }).click();
  const create = page.getByRole('dialog', { name: 'New issue' });
  await create.getByLabel('Issue title', { exact: true }).fill('One more');
  await create.getByRole('button', { name: 'Create issue', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: p.key + '-53' })).toBeVisible();
  await page.getByRole('button', { name: 'Open issue', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('One more');
});
