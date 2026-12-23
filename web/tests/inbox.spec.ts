import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';
import type { InboxItem } from '../src/lib/api/client';

test.use({ trace: 'off', screenshot: 'off' });

test('Inbox recovers remaining notifications when project denial beats the directory refresh', async ({
  page
}) => {
  const a = await newProject(page.request);
  const b = await newProject(page.request);
  const notification = (projectKey: string, title: string): InboxItem => ({
    id: projectKey,
    projectKey,
    issueKey: projectKey + '-1',
    actor: a.me.user,
    kind: 'mention',
    title,
    createdAt: '2026-01-01T00:00:00Z',
    read: false
  });
  const hidden = notification(a.key, 'Private handover');
  const visible = notification(b.key, 'Remaining handover');
  let revoked = false;
  let reads = 0;
  const pending = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  await page.route('**/api/v1/projects', async (route) => {
    if (revoked) {
      if (++reads > 1) return route.fulfill({ json: [b.project] });
      pending.resolve();
      await release.promise;
    }
    // An older read might still include the private project.
    await route.fulfill({ json: [a.project, b.project] });
  });
  await page.route('**/api/v1' + a.route + '/issue-options', async (route) => {
    if (!revoked) return route.fulfill({ json: a.options });
    await pending.promise;
    await route.fulfill({ status: 404, json: { code: 'not_found', message: 'Project hidden.' } });
  });
  await page.route('**/api/v1/inbox/unread-count', (route) =>
    route.fulfill({ json: { unread: revoked ? 1 : 2 } })
  );
  await page.route('**/api/v1/inbox?**', (route) => {
    const items = revoked ? [visible] : [hidden, visible];
    return route.fulfill({
      json: { items, unread: items.length, through: items.map((i) => i.id) }
    });
  });

  await page.goto('/p/' + a.key + '/board');
  await page.getByRole('link', { name: 'Inbox 2 unread' }).click();
  await expect(page.getByText(hidden.title)).toBeVisible();
  await expect(page.getByText(visible.title)).toBeVisible();
  revoked = true;
  try {
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect(page).toHaveTitle('Inbox · ' + b.project.name + ' · Still');
  } finally {
    release.resolve();
  }
  await expect(page).toHaveURL(/\/inbox$/);
  await expect(page.getByRole('link', { name: 'Inbox 1 unread' })).toBeVisible();
  await expect(page.getByText(visible.title)).toBeVisible();
  await expect(page.getByText(hidden.title)).toHaveCount(0);
  await expect(page.getByText(a.project.name)).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(reads).toBe(2);
  const announcement = page.locator('#svelte-announcer');
  await expect(announcement).not.toContainText(a.project.name);
  await page.getByRole('link', { name: 'Workspace settings' }).click();
  await expect(announcement).toHaveText('Workspace settings · Still');
});
