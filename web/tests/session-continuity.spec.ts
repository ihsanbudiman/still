import type { Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { test, expect, loginAPI } from './fixtures';
import {
  account,
  authPost,
  button,
  enroll,
  enterCode,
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
async function rotate(
  guest: Page,
  user: ReturnType<typeof account>,
  watched: string,
  duringCheck?: () => Promise<void>,
  beforeFocus?: () => Promise<void>
) {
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
  await beforeFocus?.();
  const refreshed = guest.waitForResponse(
    (r) => new URL(r.url()).pathname === '/api/v1' + watched && r.status() === 200
  );
  const checking = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  if (duringCheck) {
    await guest.route('**/api/v1/me', async (route) => {
      const identity = await route.fetch();
      checking.resolve();
      await release.promise;
      await route.fulfill({ response: identity });
    });
  }
  await refocus(guest);
  if (duringCheck) {
    await checking.promise;
    try {
      await duringCheck();
    } finally {
      release.resolve();
    }
  }
  await refreshed;
  if (duringCheck) await guest.unroute('**/api/v1/me');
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
    await write(guest.request, 'PATCH', p.route + '/settings', {
      name: 'Zinc  ' + p.key,
      expectedRevision: p.project.revision,
      leadId: p.project.lead.id,
      color: p.project.color,
      visibility: p.project.visibility
    });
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

async function changeInOtherTab(
  guest: Page,
  user: ReturnType<typeof account>,
  deny: () => Promise<void>,
  refocusAfter = true
) {
  const sibling = await guest.context().newPage();
  const committed = Promise.withResolvers<number>();
  const deliver = Promise.withResolvers<void>();
  let waiting = true;
  try {
    await sibling.goto('/account');
    await button(sibling, 'Change password').click();
    await field(sibling, 'Current password').fill(user.password);
    await newPassword(sibling, account().password);
    await sibling.route('**/api/v1/me/password', async (route) => {
      const saved = await route.fetch();
      committed.resolve(saved.status());
      await deliver.promise;
      await route.fulfill({ response: saved });
    });
    await button(sibling, 'Change password').click();
    expect(await committed.promise).toBe(204);
    // Model the interval between commit and the browser receiving Set-Cookie.
    // Some browser runners apply the intercepted headers to their API context early.
    let earlyReads = 0;
    await guest.route('**/api/v1/me', async (route) => {
      if (!waiting) return route.continue();
      earlyReads++;
      await route.fulfill(expired);
    });
    await deny();
    await expect(
      guest.getByRole('status').filter({ hasText: 'Checking your session…' })
    ).toBeVisible();
    expect(earlyReads).toBe(0);
    waiting = false;
    deliver.resolve();
    await expect(sibling.getByText(/Password changed\./)).toBeVisible();
    if (refocusAfter) await refocus(guest);
  } finally {
    deliver.resolve();
    // Keep focus unchanged until the caller has checked the automatic recovery.
    if (refocusAfter) await sibling.close();
  }
}

for (const kind of [
  'invitation',
  'import',
  'import during verification',
  'import before refocus',
  'import with a stale identity read',
  'import while a sibling saves'
] as const) {
  test(`a delayed 401 on ${kind} preserves the retry receipt after rotation`, async ({
    page,
    browser
  }) => {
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
      const deny = async () => {
        const response = guest.waitForResponse(
          (r) => r.url().endsWith(endpoint) && r.status() === 401
        );
        hold.resolve();
        await (await response).finished();
      };
      if (kind === 'import with a stale identity read') {
        // Hold an already completed read in this tab. Cancelling a network
        // route here would prevent the old response from ever reaching the client.
        await guest.evaluate(
          () =>
            new Promise<void>((captured) => {
              const send = window.fetch;
              window.fetch = async (input, init) => {
                const url = new URL(input instanceof Request ? input.url : input, location.href);
                if (url.pathname !== '/api/v1/me') return send(input, init);
                window.fetch = send;
                const response = await send(input, init);
                const previous = await response.arrayBuffer();
                captured();
                await new Promise<void>((resolve) =>
                  window.addEventListener('deliver-identity', () => resolve(), { once: true })
                );
                return new Response(previous, {
                  status: response.status,
                  headers: response.headers
                });
              };
              window.dispatchEvent(new Event('focus'));
            })
        );
      }
      const duringCheck =
        kind === 'import during verification'
          ? async () => {
              await deny();
              // Keep the newer /me response in flight while the browser receives the old result.
              await guest.evaluate(
                () =>
                  new Promise<void>((resolve) =>
                    requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
                  )
              );
              await expect(
                guest.getByRole('status').filter({ hasText: 'Checking your session…' })
              ).toBeVisible();
            }
          : undefined;
      const beforeFocus =
        kind === 'import before refocus' || kind === 'import with a stale identity read'
          ? async () => {
              await deny();
              if (kind === 'import with a stale identity read') {
                await guest.evaluate(() => window.dispatchEvent(new Event('deliver-identity')));
              }
              // No focus or visibility event has told this tab about the changed cookie.
              await expect(retry).toBeEnabled();
            }
          : undefined;
      if (kind === 'import while a sibling saves') await changeInOtherTab(guest, user, deny);
      else
        await rotate(
          guest,
          user,
          kind === 'invitation' ? '/admin/people' : '/projects',
          duringCheck,
          beforeFocus
        );
      hold.resolve();
      await expect(retry).toBeEnabled();
      await retry.click();
      if (kind === 'invitation') {
        await getLink(guest, 'invite');
        await expect(guest.locator('[data-entry=invite]').filter({ hasText: address })).toHaveCount(
          1
        );
      } else {
        await expect(guest.getByText('Imported 1 issue into ' + p.key + '.')).toBeVisible();
        expect((await p.board()).cards).toHaveLength(1);
      }
      lost.check(3);
    } finally {
      hold.resolve();
      await guest.context().close();
    }
  });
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
    await link(guest, 'Admin').click();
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

test('a verified replacement kit owns the next invitation before acknowledgement', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  try {
    const user = await administrator(guest, page);
    await guest.goto('/account');
    const codes = await enroll(guest, user.password);
    await button(guest, 'Replace recovery codes').click();
    await field(guest, 'Current password').fill(user.password);
    await field(guest, 'Authenticator or recovery code').fill(codes[0]);
    await button(guest, 'Replace recovery codes').click();
    await expect(guest.locator('li > code')).toHaveCount(10);
    await link(guest, 'People').click();
    await button(guest, 'Invite').click();
    await field(guest.getByRole('dialog'), 'Email').fill(account().email);
    await button(guest, 'Create link').click();
    await getLink(guest, 'invite');
  } finally {
    await guest.context().close();
  }
});

for (const early of [true, false]) {
  test(
    'a delayed settings response ' +
      (early ? 'before delivery' : 'after delivery') +
      ' cannot discard new recovery codes',
    async ({ page, browser }) => {
      const guest = await visitor(browser);
      const hold = Promise.withResolvers<void>();
      const deliver = Promise.withResolvers<void>();
      try {
        const user = await administrator(guest, page);
        const p = await newProject(guest.request);
        const endpoint = '/api/v1' + p.route + '/settings';
        await guest.goto('/p/' + p.key + '/settings/general');
        await field(guest, 'Project name').fill('Zinc proposed ' + p.key);
        await guest.route('**' + endpoint, async (route) => {
          if (route.request().method() !== 'PATCH') return route.continue();
          await hold.promise;
          await route.fulfill(expired);
        });
        const pending = guest.waitForRequest(
          (r) => r.method() === 'PATCH' && r.url().endsWith(endpoint)
        );
        await button(guest, 'Save changes').click();
        await pending;
        await link(guest, 'Admin').click();
        await link(guest, 'Account security').click();
        await button(guest, 'Set up two-step sign-in').click();
        await field(guest, 'Current password').fill(user.password);
        await button(guest, 'Continue').click();
        await enterCode(guest);
        await field(guest, 'Current password').fill(user.password);
        const committed = Promise.withResolvers<number>();
        if (early) {
          await guest.route('**/api/v1/me/security/confirm', async (route) => {
            const confirmation = await route.fetch();
            committed.resolve(confirmation.status());
            await deliver.promise;
            await route.fulfill({ response: confirmation });
          });
        }
        await button(guest, 'Enable two-step sign-in').click();
        const list = guest.locator('li > code');
        if (early) expect(await committed.promise).toBe(200);
        else await expect(list).toHaveCount(10);
        const denial = guest.waitForResponse(
          (r) => r.url().endsWith(endpoint) && r.status() === 401
        );
        hold.resolve();
        await (await denial).finished();
        if (early) {
          // The other response must be handled while the enrollment is still in flight.
          await guest.evaluate(
            () =>
              new Promise<void>((resolve) =>
                requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
              )
          );
          deliver.resolve();
        }
        await expect(list).toHaveCount(10);
        await expect(
          guest.getByRole('heading', { name: 'Save your recovery codes' })
        ).toBeFocused();
        await expect(button(guest, 'I saved my recovery codes')).toBeVisible();
        await button(guest, 'I saved my recovery codes').click({ timeout: 5_000 });
        await expect(button(guest, 'Replace authenticator')).toBeVisible();
      } finally {
        hold.resolve();
        deliver.resolve();
        await guest.context().close();
      }
    }
  );
}

test('a late project edit denial retires an in-flight Activity log and refreshes access', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const edit = Promise.withResolvers<void>();
  const audit = Promise.withResolvers<void>();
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
    await guest.goto('/p/' + p.key + '/settings/general');
    await field(guest, 'Project name').fill('Zinc proposed ' + p.key);
    const endpoint = '/api/v1' + p.route + '/settings';
    await guest.route('**' + endpoint, async (route) => {
      if (route.request().method() === 'PATCH') await edit.promise;
      await route.continue();
    });
    const pending = guest.waitForRequest(
      (r) => r.method() === 'PATCH' && r.url().endsWith(endpoint)
    );
    await button(guest, 'Save changes').click();
    await pending;
    const captured = Promise.withResolvers<boolean>();
    let reads = 0;
    await guest.route('**/api/v1/admin/audit?**', async (route) => {
      if (++reads > 1) return route.continue();
      const previous = await route.fetch();
      captured.resolve((await previous.text()).includes(p.key));
      await audit.promise;
      await route.fulfill({ response: previous });
    });
    await link(guest, 'Admin').click();
    await link(guest, 'Activity log').click();
    expect(await captured.promise).toBe(true);
    await grant(false);
    const denial = guest.waitForResponse((r) => r.url().endsWith(endpoint) && r.status() === 404);
    edit.resolve();
    await (await denial).finished();
    audit.resolve();
    await expect(guest.getByRole('table')).toBeVisible();
    await expect(guest.getByRole('table')).not.toContainText(p.key);
    expect(reads).toBeGreaterThan(1);
  } finally {
    edit.resolve();
    audit.resolve();
    await guest.context().close();
  }
});

test('a competing account change keeps the same person signed in and blanks the old form', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const hold = Promise.withResolvers<void>();
  try {
    const user = await administrator(guest, page);
    await guest.goto('/account');
    await button(guest, 'Change password').click();
    await field(guest, 'Current password').fill(user.password);
    await newPassword(guest, account().password);
    const pending = Promise.withResolvers<void>();
    await guest.route('**/api/v1/me/password', async (route) => {
      pending.resolve();
      await hold.promise;
      await route.fulfill(expired);
    });
    await button(guest, 'Change password').click();
    await pending.promise;
    const sibling = await guest.context().newPage();
    const changed = await sibling.request.post('/api/v1/me/password', {
      headers: { Origin: process.env.STILL_TEST_URL! },
      data: { currentPassword: user.password, password: account().password }
    });
    expect(changed.status()).toBe(204);
    const denied = guest.waitForResponse(
      (response) => response.url().endsWith('/me/password') && response.status() === 401
    );
    hold.resolve();
    await (await denied).finished();
    await expect(heading(guest, 'Account security')).toBeVisible();
    await expect(guest.getByRole('alert')).toContainText('session changed');
    await button(guest, 'Change password').click();
    await expect(field(guest, 'Current password')).toBeEditable();
    await expect(field(guest, 'Current password')).toHaveValue('');
    await expect(field(guest, 'New password')).toHaveValue('');
    await expect(guest).toHaveURL(/\/account$/);
  } finally {
    hold.resolve();
    await guest.context().close();
  }
});

test('a slow account change releases the session check and still finishes', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const sending = Promise.withResolvers<void>();
  const finish = Promise.withResolvers<void>();
  try {
    const user = await administrator(guest, page);
    await guest.goto('/account');
    await button(guest, 'Change password').click();
    await field(guest, 'Current password').fill(user.password);
    await newPassword(guest, account().password);
    await guest.route('**/api/v1/me/password', async (route) => {
      sending.resolve();
      await finish.promise;
      await route.continue();
    });
    await button(guest, 'Change password').click();
    await sending.promise;
    await guest.evaluate(() => window.dispatchEvent(new Event('focus')));
    const prompt = guest.getByRole('dialog', { name: 'Check your session' });
    await expect(prompt).toBeVisible({ timeout: 22_000 });
    await expect(prompt.getByRole('alert')).toContainText('account change is still pending');
    await expect(button(prompt, 'Retry')).toBeEnabled();
    finish.resolve();
    await expect(guest.getByText(/Password changed\./)).toBeVisible();
    await expect(prompt).toHaveCount(0);
    await expect(heading(guest, 'Account security')).toBeVisible();
  } finally {
    finish.resolve();
    await guest.context().close();
  }
});

test('an older focus check denied during an account update keeps a committed import retryable', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const denyOld = Promise.withResolvers<void>();
  try {
    const user = await administrator(guest, page);
    const p = await newProject(guest.request);
    await guest.goto('/p/' + p.key + '/settings/data');
    await field(guest, 'Jira CSV file').setInputFiles({
      name: 'handover.csv',
      mimeType: 'text/csv',
      buffer: Buffer.from('Issue key,Summary\n' + p.key + '-24,Review handover\n')
    });
    await button(guest, 'Preview import').click();
    const lost = await loseFirstReceipt(guest, p.route + '/csv/apply', 200);
    await button(guest, 'Import 1 issue').click();
    await lost.committed();
    const captured = Promise.withResolvers<void>();
    await guest.route(
      '**/api/v1/me',
      async (route) => {
        captured.resolve();
        await denyOld.promise;
        await route.fulfill(expired);
      },
      { times: 1 }
    );
    await guest.evaluate(() => window.dispatchEvent(new Event('focus')));
    await captured.promise;
    let reads = 0;
    guest.on('request', (request) => {
      if (new URL(request.url()).pathname === '/api/v1/me') reads++;
    });
    await changeInOtherTab(
      guest,
      user,
      async () => {
        const rejection = guest.waitForResponse(
          (response) => response.url().endsWith('/me') && response.status() === 401
        );
        denyOld.resolve();
        await (await rejection).finished();
      },
      false
    );
    const retry = button(guest, 'Retry import');
    await expect(retry).toBeEnabled();
    expect(reads).toBe(1);
    await retry.click();
    await expect(guest.getByText('Imported 1 issue into ' + p.key + '.')).toBeVisible();
    expect((await p.board()).cards).toHaveLength(1);
    lost.check(2);
  } finally {
    denyOld.resolve();
    await guest.context().close();
  }
});
