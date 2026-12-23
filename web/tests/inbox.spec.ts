import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';
import type { InboxItem } from '../src/lib/api/client';

test.use({ trace: 'off', screenshot: 'off' });

for (const stage of ['mounted', 'loading', 'initial'] as const) {
  test(
    'Inbox recovers remaining notifications when project denial beats the directory refresh · ' +
      stage,
    async ({ page }) => {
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
      const optionsRequested = Promise.withResolvers<void>();
      const pending = Promise.withResolvers<void>();
      const release = Promise.withResolvers<void>();
      await page.route('**/api/v1/projects', async (route) => {
        if (revoked) {
          if (++reads > 1 || stage === 'initial') return route.fulfill({ json: [b.project] });
          pending.resolve();
          await release.promise;
        }
        // An older read might still include the private project.
        await route.fulfill({ json: [a.project, b.project] });
      });
      await page.route('**/api/v1' + a.route + '/issue-options', async (route) => {
        if (stage !== 'mounted') {
          revoked = true;
          optionsRequested.resolve();
          if (stage === 'initial') pending.resolve();
        }
        if (!revoked) return route.fulfill({ json: a.options });
        await pending.promise;
        await route.fulfill({
          status: 404,
          json: { code: 'not_found', message: 'Project hidden.' }
        });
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

      if (stage === 'mounted') {
        await page.goto('/p/' + a.key + '/board');
        await page.getByRole('link', { name: 'Inbox 2 unread' }).click();
        await expect(page.getByText(hidden.title)).toBeVisible();
        await expect(page.getByText(visible.title)).toBeVisible();
        revoked = true;
      } else {
        // The first option read can be denied before Inbox has a query of its own.
        await page.goto('/inbox');
        await optionsRequested.promise;
      }
      try {
        if (stage !== 'initial')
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
      expect(reads).toBe(stage === 'initial' ? 1 : 2);
      const announcement = page.locator('#svelte-announcer');
      await expect(announcement).not.toContainText(a.project.name);
      await page.getByRole('link', { name: 'Workspace settings' }).click();
      await expect(announcement).toHaveText('Workspace settings · Still');
    }
  );
}
