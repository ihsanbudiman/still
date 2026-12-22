import { test as base, expect, type APIRequestContext, type Page } from '@playwright/test';

export { expect };
export type Account = 'admin' | 'viewer' | 'member' | 'owner' | 'designer' | 'other';
type StoredSession = Awaited<ReturnType<APIRequestContext['storageState']>>;

export function testCredentials(account: Account) {
  const password = process.env.STILL_E2E_PASSWORD;
  if (!password || !process.env.STILL_TEST_URL) {
    throw new Error('Use make e2e to provision a disposable browser workspace.');
  }
  return { email: (account === 'owner' ? 'josé' : account) + '@still.test', password };
}

export async function loginAPI(request: APIRequestContext, account: Account) {
  const response = await request.post('/api/v1/auth/login', {
    headers: { Origin: process.env.STILL_TEST_URL! },
    data: testCredentials(account)
  });
  expect(response.status(), 'expected a test session for ' + account).toBe(200);
}

export async function loginUI(page: Page, account: Account) {
  const credentials = testCredentials(account);
  await page.getByLabel('Email', { exact: true }).fill(credentials.email);
  await page.getByLabel('Password', { exact: true }).fill(credentials.password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).not.toHaveURL(/\/login(\?|$)/);
}

// Share only login state in memory. Each test still gets a new browser context.
export const test = base.extend<object, { adminState: StoredSession }>({
  adminState: [
    async ({ playwright }, use) => {
      const context = await playwright.request.newContext({ baseURL: process.env.STILL_TEST_URL });
      try {
        await loginAPI(context, 'admin');
        await use(await context.storageState());
      } finally {
        await context.dispose();
      }
    },
    { scope: 'worker' }
  ],
  storageState: async ({ adminState }, use) => use(adminState)
});
