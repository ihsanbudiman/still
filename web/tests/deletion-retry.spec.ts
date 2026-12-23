import type { Page, Locator } from '@playwright/test';
import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';

const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const card = (page: Page, key: string) => page.locator('[data-issue-key="' + key + '"]');

// Drop the browser response only after the real DELETE / bulk POST committed.
// The next request must recover that same batch, not create a second deletion.
async function loseResponse(page: Page, path: string, method: 'DELETE' | 'POST') {
  let release!: () => void;
  let ack!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const committed = new Promise<void>((resolve) => (ack = resolve));
  const sent: { method: string; url: string; body: string | null; key: string }[] = [];
  const batches: string[] = [];
  await page.route('**/api/v1' + path, async (route) => {
    const req = route.request();
    if (req.method() !== method) return route.continue();
    sent.push({
      method: req.method(),
      url: req.url(),
      body: req.postData(),
      key: req.headers()['idempotency-key']
    });
    const response = await route.fetch();
    expect(response.status()).toBe(200);
    batches.push((await response.json()).batchId);
    if (sent.length === 1) {
      ack();
      await gate;
      await route.abort();
    } else await route.fulfill({ response });
  });
  return {
    committed,
    release,
    async retryAndUndo(key: string, count: number) {
      await button(page, 'Retry deletion').click();
      await expect(page.getByRole('status').filter({ hasText: key })).toContainText(
        'Deleted ' + count
      );
      await expect(button(page, 'Retry deletion')).toHaveCount(0);
      await expect(button(page, 'Undo')).toHaveCount(1);
      expect(sent[0].key).toBeTruthy();
      expect(sent).toEqual([sent[0], sent[0]]);
      expect(batches[0]).toBeTruthy();
      expect(batches).toEqual([batches[0], batches[0]]);
      await button(page, 'Undo').click();
      await expect(button(page, 'Undo')).toHaveCount(0);
      await expect(card(page, key)).toBeVisible();
    }
  };
}

async function deleteRow(page: Page, key: string) {
  await button(page, 'More actions for ' + key).click();
  await button(page, 'Delete').click();
  await button(page.getByRole('dialog'), 'Delete').click();
}

test('panel deletion retry survives a focus refresh returning 404 and restores without a stale confirmation', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Remove temporary page');
  const lost = await loseResponse(page, '/issues/' + issue.id, 'DELETE');
  await page.goto('/p/' + p.key + '/board');
  await card(page, issue.key).click();
  await button(page, 'More actions').click();
  await page.getByRole('menuitem', { name: 'Delete issue', exact: true }).click();
  await button(page, 'Confirm delete').click();
  await lost.committed;
  lost.release();
  const panel = page.getByRole('dialog');
  await expect(button(panel, 'Retry deletion')).toBeVisible();
  await button(panel, 'More actions').click();
  await expect(page.getByRole('menuitem', { name: 'Delete issue', exact: true })).toBeDisabled();
  await page.keyboard.press('Escape');
  const read = page.waitForResponse((r) => r.url().endsWith(p.route + '/issues/' + issue.number));
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  expect((await read).status()).toBe(404);
  await expect(panel.getByText('Issue unavailable')).toBeVisible();
  await expect(panel.getByRole('alert').filter({ hasText: issue.key })).toContainText(
    'Could not reach Still'
  );
  await expect(button(panel, 'Dismiss')).toBeVisible();
  await lost.retryAndUndo(issue.key, 1);
  await card(page, issue.key).click();
  await button(panel, 'More actions').click();
  await expect(page.getByRole('menuitem', { name: 'Delete issue', exact: true })).toBeEnabled();
  await page.keyboard.press('Escape');
  await expect(button(page, 'Confirm delete')).toHaveCount(0);
});

for (const bulk of [false, true]) {
  test(`${bulk ? 'bulk' : 'row'} retry survives navigating away before a committed response is lost`, async ({
    page
  }) => {
    const p = await newProject(page.request);
    const first = await p.create('First page');
    const second = await p.create('Second page');
    const lost = bulk
      ? await loseResponse(page, p.route + '/issues/bulk', 'POST')
      : await loseResponse(page, '/issues/' + first.id, 'DELETE');
    await page.goto('/p/' + p.key + '/issues');
    if (bulk) {
      for (const issue of [first, second]) {
        await page.getByRole('checkbox', { name: 'Select ' + issue.key, exact: true }).check();
      }
      await button(page.getByRole('group', { name: 'Bulk actions' }), 'Delete').click();
      await button(page.getByRole('dialog'), 'Delete').click();
    } else await deleteRow(page, first.key);
    await lost.committed;
    try {
      await page.getByRole('tab', { name: 'Board', exact: true }).click();
      await expect(page).toHaveURL('/p/' + p.key + '/board');
      await expect(page.getByRole('table', { name: 'All issues' })).toHaveCount(0);
    } finally {
      lost.release();
    }
    const alert = page.getByRole('alert').filter({ hasText: first.key });
    await expect(alert).toContainText('Could not reach Still');
    await expect(card(page, first.key)).toHaveCount(0);
    if (bulk) await expect(alert).toContainText(second.key);
    await lost.retryAndUndo(first.key, bulk ? 2 : 1);
    await expect(card(page, second.key)).toBeVisible();
  });
}

test('unrelated row edits and a list refresh do not replace the deletion retry', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('Remove an obsolete page');
  const second = await p.create('Keep an active page');
  const lost = await loseResponse(page, '/issues/' + first.id, 'DELETE');
  await page.goto('/p/' + p.key + '/issues');
  await deleteRow(page, first.key);
  await lost.committed;
  lost.release();
  await expect(button(page, 'Retry deletion')).toBeVisible();
  await button(page, 'More actions for ' + second.key).click();
  await button(page.getByRole('dialog'), 'Add flag').click();
  await expect(card(page, first.key)).toHaveCount(0);
  await lost.retryAndUndo(first.key, 1);
  expect((await p.get(second.number)).flagged).toBe(true);
});

test('dismissal permits a fresh attempt and a role change clears outstanding retries', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Keep the original');
  const keys: string[] = [];
  // No commit here: the original row remains actionable while the client
  // cannot tell whether the server received the request.
  await page.route('**/api/v1/issues/' + issue.id, (route) => {
    keys.push(route.request().headers()['idempotency-key']);
    return route.abort();
  });
  await page.goto('/p/' + p.key + '/issues');
  await deleteRow(page, issue.key);
  const retry = button(page, 'Retry deletion');
  await expect(retry).toBeVisible();
  await deleteRow(page, issue.key);
  await expect(page.getByRole('alert')).toContainText('Review this deletion');
  expect(keys).toHaveLength(1);
  await button(page.getByRole('alert').filter({ hasText: issue.key }), 'Dismiss').click();
  await expect(retry).toHaveCount(0);
  await expect(page.getByText(/Review this deletion/)).toHaveCount(0);
  await deleteRow(page, issue.key);
  await expect(retry).toBeVisible();
  expect(new Set(keys).size).toBe(2);

  await page.route(
    '**/api/v1/me',
    (route) =>
      route.fulfill({
        json: { ...p.me, permissions: p.me.permissions.filter((name) => name !== 'issue.write') }
      }),
    { times: 1 }
  );
  const select = page.getByRole('checkbox', { name: 'Select ' + issue.key, exact: true });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(select).toHaveCount(0);
  await expect(card(page, issue.key)).toBeVisible();
  await expect(retry).toHaveCount(0);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(select).toBeVisible();
  await expect(retry).toHaveCount(0);
});
