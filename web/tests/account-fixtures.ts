import { createHash, createHmac, randomBytes, randomUUID } from 'node:crypto';
import type { Browser, Locator, Page, APIRequestContext } from '@playwright/test';
import { expect } from './fixtures';
import { write } from './issue-fixtures';

export const button = (root: Page | Locator, name: string) =>
  root.getByRole('button', { name, exact: true });
export const link = (root: Page | Locator, name: string) =>
  root.getByRole('link', { name, exact: true });
export const field = (root: Page | Locator, name: string) => root.getByLabel(name, { exact: true });
export const heading = (page: Page, name: string) =>
  page.getByRole('heading', { name, exact: true, level: 1 });

export function account() {
  const stub = randomUUID().slice(0, 8);
  return {
    email: 'join-' + stub + '@testing.example',
    name: 'Morgan ' + stub,
    password: randomBytes(24).toString('hex')
  };
}

export async function visitor(browser: Browser) {
  const context = await browser.newContext({
    baseURL: process.env.STILL_TEST_URL,
    storageState: { cookies: [], origins: [] },
    reducedMotion: 'reduce'
  });
  return context.newPage();
}

export async function authPost(
  request: APIRequestContext,
  path: string,
  data: unknown,
  status: number
) {
  const response = await request.post('/api/v1/auth/' + path, {
    headers: { Origin: process.env.STILL_TEST_URL! },
    data
  });
  expect(response.status(), path + ' status').toBe(status);
}

export async function provision(
  request: APIRequestContext,
  role: 'member' | 'viewer' | 'admin' = 'member',
  overrides: Partial<ReturnType<typeof account>> = {}
) {
  const user = { ...account(), ...overrides };
  const token = randomBytes(32).toString('base64url');
  const tokenDigest = createHash('sha256').update(token).digest('hex');
  await write(
    request,
    'POST',
    '/admin/handoffs',
    { kind: 'invite', role, email: user.email, tokenDigest },
    201
  );
  await authPost(
    request,
    'invitations/accept',
    { token, name: user.name, password: user.password },
    204
  );
  return user;
}

export async function signIn(page: Page, user: ReturnType<typeof account>, next = '/account') {
  await page.goto('/login?next=' + encodeURIComponent(next));
  await field(page, 'Email').fill(user.email);
  await field(page, 'Password').fill(user.password);
  await button(page, 'Sign in').click();
}

export async function newPassword(page: Page, password: string) {
  await field(page, 'New password').fill(password);
  await field(page, 'Confirm new password').fill(password);
}

export async function getLink(page: Page, kind: 'reset' | 'invite') {
  const dialog = page.getByRole('dialog');
  const out = field(dialog, 'Private link');
  await expect(out).toBeVisible();
  const value = await out.inputValue();
  const url = new URL(value);
  expect(url.pathname).toBe('/' + kind);
  expect(url.origin).toBe(process.env.STILL_TEST_URL);
  expect(url.search).toBe('');
  expect(/^#[A-Za-z0-9_-]{43}$/.test(url.hash)).toBe(true);
  await button(dialog, 'Done').click();
  await expect(dialog).toBeHidden();
  return value;
}

export async function openPrivate(page: Page, url: string) {
  const sent: string[] = [];
  const raw = new URL(url).hash.slice(1);
  page.on('request', (r) => sent.push(r.url(), r.headers().referer ?? ''));
  await page.goto(url);
  await expect(field(page, 'New password')).toBeVisible();
  expect(new URL(page.url()).hash.length).toBe(0);
  expect(sent.some((u) => u.includes(raw))).toBe(false);
  expect(
    await page.evaluate(
      (t) =>
        [
          JSON.stringify(localStorage),
          JSON.stringify(sessionStorage),
          JSON.stringify(history.state)
        ].some((x) => x?.includes(t)),
      raw
    )
  ).toBe(false);
}

// A separate implementation of the authenticator's code for this disposable account.
function authenticator(secret: string) {
  const bits = Array.from(secret, (c) =>
    'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')
  ).join('');
  const key = Buffer.from(bits.match(/.{8}/g)!.map((pair) => parseInt(pair, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const hash = createHmac('sha1', key).update(counter).digest();
  return String((hash.readUInt32BE(hash[19] & 15) & 0x7fffffff) % 1000000).padStart(6, '0');
}
export async function enterCode(page: Page) {
  const code = page.locator('code[aria-label="Setup key"]');
  await expect(code).toBeVisible();
  await expect(page.getByRole('img', { name: /Scan with your authenticator/ })).toBeVisible();
  await field(page, 'Authenticator code').fill(authenticator((await code.innerText()).trim()));
}
export async function refocus(page: Page) {
  await page.bringToFront();
  // Headless engines may consider both tabs focused. Trigger the browser's
  // focus handler even if no native focus transition was needed.
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
}

export async function saveCodes(page: Page) {
  await expect(page.getByRole('heading', { name: 'Save your recovery codes' })).toBeVisible();
  const list = page.locator('li > code');
  await expect(list).toHaveCount(10);
  const codes = await list.allTextContents();
  expect(new Set(codes).size).toBe(10);
  expect(
    await page.evaluate(
      (items) =>
        items.some((item) =>
          [
            JSON.stringify(localStorage),
            JSON.stringify(sessionStorage),
            JSON.stringify(history.state)
          ].some((x) => x?.includes(item))
        ),
      codes
    )
  ).toBe(false);
  await button(page, 'I saved my recovery codes').click();
  await expect(list).toHaveCount(0);
  return codes;
}
export async function enroll(page: Page, password: string) {
  await page.bringToFront();
  await button(page, 'Set up two-step sign-in').click();
  await field(page, 'Current password').fill(password);
  await button(page, 'Continue').click();
  await enterCode(page);
  await field(page, 'Current password').fill(password);
  await button(page, 'Enable two-step sign-in').click();
  return saveCodes(page);
}
