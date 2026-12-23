import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';
import type { Page } from '@playwright/test';

const card = (page: Page, key: string) => page.locator('[data-issue-key="' + key + '"]');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

// Delay delivery only. The real service must already have committed or read
// its snapshot by the time the test navigates away or issues another write.
async function holdResponse(page: Page, pattern: string, method: string) {
  let release!: () => void;
  let ack!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const captured = new Promise<void>((resolve) => (ack = resolve));
  let held = false;
  await page.route(pattern, async (route) => {
    if (held || route.request().method() !== method) return route.continue();
    held = true;
    const response = await route.fetch();
    expect(response.ok()).toBe(true);
    ack();
    await gate;
    await route.fulfill({ response });
  });
  return { captured, release };
}

test('Back before a delete response retains Undo for the originating project', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Rolling out samples');
  const delayed = await holdResponse(page, '**/issues/' + issue.id, 'DELETE');
  const path = '/p/' + p.key + '/board';
  await page.goto(path);
  await card(page, issue.key).click();
  await button(page, 'More actions').click();
  await page.getByRole('menuitem', { name: 'Delete issue', exact: true }).click();
  await button(page, 'Confirm delete').click();
  await delayed.captured;
  try {
    await page.goBack();
    await expect(page).toHaveURL(path);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  } finally {
    delayed.release();
  }
  await expect(page.getByRole('status').filter({ hasText: issue.key })).toBeVisible();
  await expect(card(page, issue.key)).toHaveCount(0);
  await button(page, 'Undo').click();
  await expect(card(page, issue.key)).toBeVisible();
});

test('a late row deletion leaves an unrelated open panel and its draft intact', async ({
  page
}) => {
  const p = await newProject(page.request);
  const a = await p.create('Retire an idea');
  const b = await p.create('Keep the notes');
  const delayed = await holdResponse(page, '**/issues/' + a.id, 'DELETE');
  await page.goto('/p/' + p.key + '/issues');
  await button(page, 'More actions for ' + a.key).click();
  await button(page, 'Delete').click();
  await button(page, 'Delete').click();
  await delayed.captured;
  const panel = page.getByRole('dialog');
  const comment = panel.getByRole('textbox', { name: 'Comment', exact: true });
  const reread = page.waitForResponse(
    (r) => r.url().includes('/issue-view') && r.request().method() === 'GET'
  );
  try {
    await card(page, b.key).click();
    await comment.fill('Keep this draft');
  } finally {
    delayed.release();
  }
  await reread;
  await expect(card(page, a.key)).toHaveCount(0);
  await expect(page).toHaveURL((url) => url.searchParams.get('issue') === b.key);
  await expect(comment).toContainText('Keep this draft');
  await button(page, 'Close').click();
  await expect(page.getByRole('status').filter({ hasText: a.key })).toBeVisible();
  await button(page, 'Undo').click();
  await expect(card(page, a.key)).toBeVisible();
});

test('a confirmed comment supersedes the initial in-flight empty activity read', async ({
  page
}) => {
  const p = await newProject(page.request);
  const a = await p.create('Discuss topics');
  const delayed = await holdResponse(page, '**/issues/' + a.id + '/comments?*', 'GET');
  await page.goto('/p/' + p.key + '/board?issue=' + a.key);
  const panel = page.getByRole('dialog');
  await delayed.captured;
  const comment = panel.getByRole('textbox', { name: 'Comment', exact: true });
  const content = 'Record the final agenda.';
  try {
    await comment.fill(content);
    const posted = page.waitForResponse(
      (r) => r.url().endsWith('/comments') && r.request().method() === 'POST'
    );
    await button(page, 'Post comment').click();
    expect((await posted).ok()).toBe(true);
    await expect(comment).toHaveText('');
    await expect(panel.getByText(content, { exact: true })).toBeVisible();
  } finally {
    delayed.release();
  }
  await expect(panel.getByText(content, { exact: true })).toBeVisible();
});
