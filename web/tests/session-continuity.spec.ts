import type { Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { test, expect, loginAPI } from './fixtures';
import {
  account,
  authPost,
  button,
  field,
  getLink,
  heading,
  link,
  newPassword,
  openPrivate,
  provision,
  refocus,
  visitor
} from './account-fixtures';
import { loseFirstReceipt } from './collaboration-fixtures';
import { newProject, read, write } from './issue-fixtures';
import type { Me, ProjectSettings } from '../src/lib/api/client';

test.use({ trace: 'off', screenshot: 'off' });
test.beforeEach(() => test.setTimeout(60_000));

const offline = { status: 503, json: { code: 'unavailable', message: 'Offline' } };
const expired = { status: 401, json: { code: 'unauthorized', message: 'Sign in again.' } };

async function administrator(guest: Page, host: Page) {
  const user = await provision(host.request, 'admin');
  await authPost(guest.request, 'login', { email: user.email, password: user.password }, 200);
  return user;
}

// The second tab rotates the shared cookie while the first tab still has
// a pending response. Wait for a refresh from the verified session.
async function rotate(guest: Page, user: ReturnType<typeof account>, watched: string) {
  const sibling = await guest.context().newPage();
  const before = await read<Me>(guest.request, '/me');
  const password = account().password;
  const changed = await sibling.request.post('/api/v1/me/password', {
    headers: { Origin: process.env.STILL_TEST_URL! },
    data: { currentPassword: user.password, password }
  });
  expect(changed.status()).toBe(204);
  user.password = password;
  expect((await read<Me>(guest.request, '/me')).sessionTag === before.sessionTag).toBe(false);
  const refreshed = guest.waitForResponse(
    (r) => new URL(r.url()).pathname === '/api/v1' + watched && r.status() === 200
  );
  await refocus(guest);
  await refreshed;
  await sibling.close();
}

test('browser title drops private names while verifying and after a project becomes unavailable', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  try {
    await administrator(guest, page);
    const p = await newProject(guest.request);
    await guest.goto('/p/' + p.key + '/board');
    await expect(guest).toHaveTitle(new RegExp('Zinc ' + p.key));
    const sibling = await guest.context().newPage();
    await authPost(sibling.request, 'logout', undefined, 204);
    await loginAPI(sibling.request, 'viewer');
    await guest.route('**/api/v1/me', (route) => route.fulfill(offline));
    await refocus(guest);
    await expect(guest.getByRole('alert')).toContainText('verify');
    await expect(guest).toHaveTitle('Still');
    await guest.unroute('**/api/v1/me');
    await button(guest, 'Retry').click();
    await expect(guest.getByRole('alert')).toContainText('Project not found');
    await expect(guest).toHaveTitle('Still');
    await expect(guest.locator('body')).not.toContainText('Zinc ' + p.key);
  } finally {
    await guest.context().close();
  }
});

test('an invitation result survives verification without offering sign-out for the wrong person', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  try {
    const invitee = account();
    await page.goto('/admin/people');
    await button(page, 'Invite').click();
    const dialog = page.getByRole('dialog');
    await field(dialog, 'Email').fill(invitee.email);
    await button(dialog, 'Create link').click();
    const invite = await getLink(page, 'invite');
    await loginAPI(guest.request, 'member');
    const first = await read<Me>(guest.request, '/me');
    await openPrivate(guest, invite);
    await field(guest, 'Name').fill(invitee.name);
    await newPassword(guest, invitee.password);
    await button(guest, 'Accept invitation').click();
    const result = heading(guest, 'Invitation accepted');
    await expect(result).toBeVisible();
    await expect(guest.getByText(/currently signed in/)).toContainText(first.user.name);
    const sibling = await guest.context().newPage();
    await authPost(sibling.request, 'logout', undefined, 204);
    await loginAPI(sibling.request, 'viewer');
    const current = await read<Me>(sibling.request, '/me');
    await guest.route('**/api/v1/me', (route) => route.fulfill(offline));
    const failure = guest.waitForResponse(
      (r) => r.url().endsWith('/api/v1/me') && r.status() === 503
    );
    await refocus(guest);
    await failure;
    await expect(result).toBeVisible();
    await expect(guest.locator('body')).not.toContainText(first.user.name);
    await expect(button(guest, 'Sign out')).toHaveCount(0);
    await guest.unroute('**/api/v1/me');
    await button(guest, 'Retry').click();
    await expect(guest.getByText(/currently signed in/)).toContainText(current.user.name);
    await expect(result).toBeVisible();
    await expect(button(guest, 'Sign out')).toBeEnabled();
  } finally {
    await guest.context().close();
  }
});

for (const mode of ['lookup', 'creation'] as const) {
  test(
    'a delayed 401 during project ' + mode + ' leaves the newer session and draft intact',
    async ({ page, browser }) => {
      const guest = await visitor(browser);
      const hold = Promise.withResolvers<void>();
      try {
        const user = await administrator(guest, page);
        const path = mode === 'lookup' ? '/api/v1/members' : '/api/v1/projects';
        await guest.goto('/admin/projects');
        await expect(button(guest, 'New project')).toBeVisible();
        const first = Promise.withResolvers<void>();
        await guest.route(
          '**' + path,
          async (route) => {
            first.resolve();
            await hold.promise;
            await route.fulfill(expired);
          },
          { times: 1 }
        );
        await button(guest, 'New project').click();
        const dialog = guest.getByRole('dialog');
        const key = 'QC' + randomUUID().slice(0, 6).toUpperCase();
        const name = 'Zinc delayed ' + key;
        await field(dialog, 'Project name').fill(name);
        await field(dialog, 'Project key').fill(key);
        if (mode === 'creation') await button(dialog, 'Create project').click();
        await first.promise;
        await rotate(guest, user, '/admin/projects');
        hold.resolve();
        await expect(dialog.getByRole('alert')).toBeVisible();
        await expect(field(dialog, 'Project name')).toHaveValue(name);
        expect((await read<Me>(guest.request, '/me')).user.name).toBe(user.name);
        await button(dialog, 'Retry').click();
        if (mode === 'lookup') await button(dialog, 'Create project').click();
        await expect(dialog).toHaveCount(0);
        const row = guest.getByRole('row').filter({ hasText: key });
        await expect(link(row, 'Settings')).toBeVisible();
        await expect(row).toContainText(name);
      } finally {
        hold.resolve();
        await guest.context().close();
      }
    }
  );
}

for (const kind of ['invitation', 'import'] as const) {
  test(
    'a delayed 401 during ' + kind + ' retry keeps the original receipt after rotation',
    async ({ page, browser }) => {
      const guest = await visitor(browser);
      const hold = Promise.withResolvers<void>();
      try {
        const user = await administrator(guest, page);
        const p = await newProject(guest.request);
        const folder = kind === 'invitation' ? '/admin/people' : '/p/' + p.key + '/settings/data';
        const endpoint = kind === 'invitation' ? '/admin/handoffs' : p.route + '/csv/apply';
        const address = account().email;
        const retry = button(guest, kind === 'invitation' ? 'Retry' : 'Retry import');
        await guest.goto(folder);
        if (kind === 'invitation') {
          await button(guest, 'Invite').click();
          await field(guest.getByRole('dialog'), 'Email').fill(address);
        } else {
          await field(guest, 'Jira CSV file').setInputFiles({
            name: 'office.csv',
            mimeType: 'text/csv',
            buffer: Buffer.from('Issue key,Summary\n' + p.key + '-22,Maintain receipts\n')
          });
          await button(guest, 'Preview import').click();
        }
        const lost = await loseFirstReceipt(guest, endpoint, kind === 'invitation' ? 201 : 200);
        await button(guest, kind === 'invitation' ? 'Create link' : 'Import 1 issue').click();
        await lost.committed();
        const first = Promise.withResolvers<void>();
        await guest.route(
          '**/api/v1' + endpoint,
          async (route) => {
            first.resolve();
            await hold.promise;
            await route.fulfill(expired);
          },
          { times: 1 }
        );
        await retry.click();
        await first.promise;
        await rotate(guest, user, kind === 'invitation' ? '/admin/people' : '/projects');
        hold.resolve();
        await expect(retry).toBeEnabled();
        await retry.click();
        if (kind === 'invitation') {
          await getLink(guest, 'invite');
          await expect(
            guest.locator('[data-entry=invite]').filter({ hasText: address })
          ).toHaveCount(1);
        } else {
          await expect(guest.getByText('Imported 1 issue into ' + p.key + '.')).toBeVisible();
          expect((await p.board()).cards).toHaveLength(1);
        }
        lost.check(3);
      } finally {
        hold.resolve();
        await guest.context().close();
      }
    }
  );
}

test('a newer private project denial supersedes an older directory refresh', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const access = Promise.withResolvers<void>();
  const edit = Promise.withResolvers<void>();
  const stale = Promise.withResolvers<void>();
  try {
    await administrator(guest, page);
    const p = await newProject(page.request);
    const userId = (await read<Me>(guest.request, '/me')).user.id;
    const grant = async (granted: boolean) => {
      const { project } = await read<ProjectSettings>(page.request, p.route + '/settings');
      await write(page.request, 'PUT', p.route + '/access', {
        userId,
        expectedRevision: project.revision,
        granted
      });
    };
    await grant(true);
    const settings = '/api/v1' + p.route + '/settings';
    const accessPath = '/api/v1' + p.route + '/access';
    await guest.goto('/p/' + p.key + '/settings/access');
    await guest.route('**' + accessPath, async (route) => {
      await access.promise;
      await route.fulfill({
        status: 404,
        json: { code: 'not_found', message: 'Person unavailable.' }
      });
    });
    const first = guest.waitForRequest('**' + accessPath);
    await button(
      guest.getByRole('row').filter({ hasText: 'Maya Hartono' }),
      'Grant access'
    ).click();
    await first;
    await link(guest, 'Details').click();
    await field(guest, 'Project name').fill('Zinc pending ' + p.key);
    await guest.route('**' + settings, async (route) => {
      if (route.request().method() === 'PATCH') await edit.promise;
      await route.continue();
    });
    const second = guest.waitForRequest(
      (r) => r.method() === 'PATCH' && r.url().endsWith(settings)
    );
    await button(guest, 'Save changes').click();
    await second;
    await link(guest, 'Projects').click();
    const row = guest.getByRole('row').filter({ hasText: p.key });
    await expect(row).toBeVisible();

    const captured = Promise.withResolvers<void>();
    let reads = 0;
    await guest.route('**/api/v1/admin/projects', async (route) => {
      if (++reads > 1) return route.fulfill(offline);
      const previous = await route.fetch();
      captured.resolve();
      await stale.promise;
      await route.fulfill({ response: previous });
    });
    access.resolve();
    await captured.promise;
    await expect(row).toHaveCount(0);
    await grant(false);
    const rejected = guest.waitForResponse((r) => r.url().endsWith(settings) && r.status() === 404);
    edit.resolve();
    await (await rejected).finished();
    stale.resolve();
    await expect(guest.getByRole('alert').first()).toBeVisible();
    await expect(row).toHaveCount(0);
    await expect(guest.locator('body')).not.toContainText('Zinc ' + p.key);
    expect(reads).toBeGreaterThan(1);
    await guest.unroute('**/api/v1/admin/projects');
    await button(guest, 'Refresh').first().click();
    await expect(guest.getByRole('alert')).toHaveCount(0);
    await expect(row).toHaveCount(0);
  } finally {
    access.resolve();
    edit.resolve();
    stale.resolve();
    await guest.context().close();
  }
});
