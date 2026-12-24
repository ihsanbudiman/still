import AxeBuilder from '@axe-core/playwright';
import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';
import {
  boardURL,
  button,
  card,
  choose,
  combo,
  item,
  namedBoard,
  switcher
} from './board-fixtures';

for (const theme of ['light', 'dark'] as const) {
  for (const width of [1440, 1024, 760, 390]) {
    test('grouped Board at ' + width + 'px in ' + theme, async ({ page }, info) => {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
      const p = await newProject(page.request);
      const epic = await p.create('Improve reporting for the support team', { type: 'epic' });
      const issue = await p.create('Make weekly totals available in the report', {
        type: 'story',
        priority: 'lowest',
        points: 5,
        parentId: epic.id,
        assigneeId: p.me.user.id
      });
      await p.create('Clarify open work', {
        type: 'task',
        parentId: epic.id,
        columnId: p.options.columns[1].id,
        flagged: true
      });
      await p.create('Fix a broken link', {
        type: 'bug',
        priority: 'high',
        points: 2,
        columnId: p.options.columns[3].id
      });
      const view = await namedBoard(page, p, 'Support operations');
      await page.goto(boardURL(p, view.id) + '?group=epic');
      await expect(switcher(page, view.name)).toBeInViewport();
      await expect(card(page, issue.key)).toBeInViewport({ ratio: 0.94 });
      await expect(page.locator('[data-lane-heading]')).toHaveCount(2);
      await expect(page.getByText('1 of 3 done', { exact: true })).toBeVisible();
      await expect(page.getByText('2 of 7 points done', { exact: true })).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        width + 1
      );
      await page.screenshot({ path: info.outputPath('board.png'), animations: 'disabled' });
      if (width === 390 || width === 1440) {
        const audit = await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
          .analyze();
        expect(
          audit.violations.map((v) => ({ id: v.id, targets: v.nodes.map((n) => n.target) }))
        ).toEqual([]);
      }
      await button(page, 'Actions for ' + issue.key).click();
      const menu = page.getByRole('menu');
      await expect(menu).toBeInViewport({ ratio: 0.95 });
      await item(page, 'Move').click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeInViewport({ ratio: 0.95 });
      await page.keyboard.press('Escape');
      await expect(card(page, issue.key)).toBeFocused();
    });
  }
}

test.describe('touch placement', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });
  test('a phone can move an issue across rows and reorder columns without dragging', async ({
    page
  }) => {
    const p = await newProject(page.request);
    const first = await p.create('Write release notes');
    const next = await p.create('Send release notes', {
      assigneeId: p.me.user.id,
      columnId: p.options.columns[1].id
    });
    await page.goto(boardURL(p) + '?group=assignee');
    await button(page, 'Actions for ' + first.key).tap();
    await item(page, 'Move').tap();
    const dialog = page.getByRole('dialog');
    await choose(combo(dialog, 'Assignee row'), p.me.user.id);
    await choose(combo(dialog, 'Move to'), next.columnId);
    await choose(combo(dialog, 'Position'), next.id);
    await button(dialog, 'Move issue').tap();
    await expect.poll(async () => (await p.get(first.number)).assignee?.id).toBe(p.me.user.id);
    const cells = page.locator('[data-column-id="' + next.columnId + '"] [data-issue-key]');
    await expect(cells).toHaveCount(2);
    await expect(cells.first()).toHaveAttribute('data-issue-key', first.key);
    await button(page, 'Options for the To do column').tap();
    await item(page, 'Move right').tap();
    await expect(page.locator('[data-column-header]').first()).toHaveAttribute(
      'data-column-header',
      next.columnId
    );
    await page.reload();
    await expect(page.locator('[data-column-header]').first()).toHaveAttribute(
      'data-column-header',
      next.columnId
    );
    await expect(card(page, first.key)).toBeInViewport({ ratio: 0.95 });
  });
});
