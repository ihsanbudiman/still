import type { Page, Route } from '@playwright/test';
import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import {
  boardURL,
  button,
  card,
  choose,
  chooseBoardAction,
  combo,
  expectValue,
  item,
  namedBoard,
  submitDialog,
  switcher
} from './board-fixtures';

async function action(page: Page, key: string, name: string) {
  await button(page, 'Actions for ' + key).click();
  await item(page, name).click();
}

const busy = (route: Route) =>
  route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Unavailable' } });

for (const editing of [false, true]) {
  test(
    'a split refresh keeps ' +
      (editing ? 'the priority editor' : 'the focused card') +
      ' mounted across a board rename',
    async ({ page }) => {
      const p = await newProject(page.request);
      const first = await p.create('First');
      const second = await p.create('Second');
      const view = await namedBoard(page, p, 'Triage');
      await page.goto(boardURL(p, view.id) + '?group=epic');
      const dialog = page.getByRole('dialog');
      const priority = combo(dialog, 'Priority');
      const focused = card(page, second.key);
      const save = Promise.withResolvers<void>();
      if (editing) {
        // Hold the automatic save so the editor is still open during the refresh.
        await page.route('**/issues/' + second.id, async (r) => {
          if (r.request().method() === 'PATCH') await save.promise;
          await r.continue();
        });
        await action(page, second.key, 'Priority');
        await choose(priority, 'highest');
      } else {
        await card(page, first.key).focus();
        await page.keyboard.press('j');
        await expect(focused).toBeFocused();
      }
      await write(page.request, 'PUT', p.route + '/boards/' + view.id, {
        name: 'Triage tasks',
        kind: view.kind,
        scope: view.scope,
        expectedVersion: view.version
      });
      await write(page.request, 'PATCH', '/issues/' + first.id, {
        changes: [{ field: 'assigneeId', expected: null, value: p.me.user.id }]
      });
      const hold = Promise.withResolvers<void>();
      const sent = Promise.withResolvers<void>();
      await page.route(
        '**/boards/' + view.id + '/cards',
        async (r) => {
          const response = await r.fetch();
          sent.resolve();
          await hold.promise;
          await r.fulfill({ response });
        },
        { times: 1 }
      );
      const ready = page.waitForResponse((r) => r.url().endsWith('/issue-options'));
      try {
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await sent.promise;
        expect((await (await ready).json()).myWorkCount).toBe(1);
        await expect(page.locator('aside').getByText('My work', { exact: false })).toContainText(
          '1'
        );
        if (editing) await expectValue(priority, 'highest');
        else await expect(focused).toBeFocused();
      } finally {
        hold.resolve();
      }
      await expect(page.locator('[aria-label="Switch board: Triage tasks"]')).toBeVisible();
      if (editing) {
        await expectValue(priority, 'highest');
        save.resolve();
        await expect(dialog).toHaveCount(0);
        await expect.poll(async () => (await p.get(second.number)).priority).toBe('highest');
      } else await expect(focused).toBeFocused();
    }
  );
}

test('confirmed board settings survive a failure of both follow-up reads', async ({ page }) => {
  const p = await newProject(page.request);
  const out = await p.create('Outside');
  const inside = await p.create('Inside', { type: 'bug' });
  const view = await namedBoard(page, p, 'Triage');
  await page.goto(boardURL(p, view.id));
  await expect(card(page, out.key)).toBeVisible();
  const dialog = await chooseBoardAction(page, view.name, 'Board settings');
  await page.route('**/boards/' + view.id + '/cards', busy);
  await page.route('**/issue-options', busy);
  const saved = page.waitForResponse(
    (r) => r.request().method() === 'PUT' && r.url().endsWith('/boards/' + view.id)
  );
  await choose(combo(dialog, 'Scope'), 'type');
  await expectValue(combo(dialog, 'Issue type'), 'bug');
  await submitDialog(page, 'Done');
  expect((await saved).status()).toBe(200);
  await expect(page.getByRole('alert')).toContainText('refresh');
  await expect(card(page, out.key)).toHaveCount(0);
  await expect(card(page, inside.key)).toBeVisible();
  await button(page, 'Add issue to To do').click();
  await expectValue(combo(dialog, 'Type'), 'bug');
});

test('Assign to me removes an unassigned card and updates My work when cards cannot refresh', async ({
  page
}) => {
  const p = await newProject(page.request);
  const task = await p.create('Unassigned');
  await page.goto(boardURL(p) + '?group=assignee&assignee=none');
  await expect(card(page, task.key)).toBeVisible();
  await page.route('**/boards/*/cards', busy);
  const options = page.waitForResponse((r) => r.url().endsWith('/issue-options'));
  await action(page, task.key, 'Assign to me');
  expect((await (await options).json()).myWorkCount).toBe(1);
  await expect(page.getByRole('alert')).toContainText('refresh');
  await expect(page.getByRole('link', { name: /My work\s*1/ })).toBeVisible();
  await expect(card(page, task.key)).toHaveCount(0);
  await button(page, 'Clear filters').click();
  await expect(card(page, task.key)).toBeVisible();
  await expect(page.locator('[data-lane-id="' + p.me.user.id + '"] [data-issue-key]')).toHaveCount(
    1
  );
});

for (const name of ['Priority', 'Duplicate']) {
  test(
    'a reopened ' + name + ' action closes after the original save without inviting another write',
    async ({ page }) => {
      const p = await newProject(page.request);
      const issue = await p.create('Review this', { priority: 'medium' });
      await namedBoard(page, p, 'Triage');
      await page.goto(boardURL(p));
      await chooseBoardAction(page, 'Board', 'Triage');
      await expect(switcher(page, 'Triage')).toBeVisible();
      await action(page, issue.key, name);
      const dialog = page.getByRole('dialog');
      const duplicate = name === 'Duplicate';
      const path = '/issues/' + issue.id + (duplicate ? '/duplicate' : '');
      let submissions = 0;
      const pause = Promise.withResolvers<void>();
      const started = Promise.withResolvers<void>();
      await page.route('**' + path, async (route) => {
        if (route.request().method() === 'GET') return route.continue();
        submissions++;
        started.resolve();
        await pause.promise;
        await route.continue();
      });
      const saved = page.waitForResponse(
        (r) => r.url().endsWith(path) && r.request().method() !== 'GET'
      );
      try {
        if (duplicate) await button(dialog, 'Duplicate issue').click();
        else await choose(combo(dialog, 'Priority'), 'highest');
        await started.promise;
        await page.goBack();
        await expect(switcher(page, 'Board')).toBeVisible();
        await action(page, issue.key, name);
        if (duplicate) await expect(button(dialog, 'Saving…')).toBeDisabled();
        else await expect(dialog.getByRole('status').filter({ hasText: 'Saving…' })).toBeVisible();
        if (!duplicate) await expectValue(combo(dialog, 'Priority'), 'highest');
      } finally {
        pause.resolve();
      }
      expect((await saved).status()).toBe(duplicate ? 201 : 200);
      await expect(dialog).toHaveCount(0);
      if (duplicate) await expect(card(page, p.key + '-2')).toBeVisible();
      else await expect(card(page, issue.key)).toContainText('highest priority');
      expect(submissions).toBe(1);
      const persisted = await p.board();
      expect(persisted.cards).toHaveLength(duplicate ? 2 : 1);
      if (!duplicate) expect(persisted.cards[0].priority).toBe('highest');
    }
  );
}

for (const name of ['Epic', 'Move']) {
  test(
    name + ' disables a removed destination epic until a replacement is selected',
    async ({ page }) => {
      const p = await newProject(page.request);
      const epic = await p.create('Retired epic', { type: 'epic' });
      const other = await p.create('Next epic', { type: 'epic' });
      const issue = await p.create('Independent task');
      await namedBoard(page, p, 'Guides', { kind: 'epic', epicId: epic.id });
      await page.goto(boardURL(p) + '?group=epic');
      await action(page, issue.key, name);
      const dialog = page.getByRole('dialog');
      const moving = name === 'Move';
      const submit = button(dialog, 'Move issue');
      // An epic pick saves by itself. Refuse the first save so its draft stays open.
      const path = '**/issues/' + issue.id;
      if (!moving) await page.route(path, busy);
      async function select(key: string, title: string) {
        if (moving) await button(dialog, 'Find another epic').click();
        await dialog.getByLabel('Search parent issues').fill(key);
        await dialog.getByRole('button', { name: new RegExp(title) }).click();
        if (moving) await expect(submit).toBeEnabled();
      }
      await select(epic.key, epic.title);
      await write(page.request, 'DELETE', '/issues/' + epic.id, {});
      const loaded = page.waitForResponse((r) => r.url().endsWith('/issue-options'));
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      expect((await loaded).status()).toBe(200);
      await expect(dialog).toContainText(/epic is unavailable/i);
      await expect(dialog).not.toContainText(epic.title);
      if (moving) await expect(submit).toBeDisabled();
      else await page.unroute(path, busy);
      await select(other.key, other.title);
      if (moving) await submit.click();
      await expect.poll(async () => (await p.get(issue.number)).parent?.id).toBe(other.id);
    }
  );
}
