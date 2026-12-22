import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';

test('a long column filters beyond the first slice and preserves its drop boundary', async ({
  page
}) => {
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
  await more.focus();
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
});
