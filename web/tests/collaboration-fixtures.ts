import type { Locator, Page } from '@playwright/test';
import { test as base, loginAPI, expect } from './fixtures';
import { body, newProject, read, write } from './issue-fixtures';
import type { DocSummary, Me } from '../src/lib/api/client';

export { expect };
export const test = base.extend<{ viewer: Page }>({
  viewer: async ({ browser }, use) => {
    const context = await browser.newContext({
      baseURL: process.env.STILL_TEST_URL,
      storageState: { cookies: [], origins: [] },
      reducedMotion: 'reduce'
    });
    try {
      await loginAPI(context.request, 'viewer');
      await use(await context.newPage());
    } finally {
      await context.close();
    }
  }
});

export async function sharedProject(page: Page, viewer: Page) {
  const { user } = await read<Me>(viewer.request, '/me');
  return { ...(await newProject(page.request, user.id)), viewer: user };
}

export function createPage(page: Page, project: { route: string }, title: string, content: string) {
  return write<DocSummary>(
    page.request,
    'POST',
    project.route + '/docs',
    { title, body: body(content), parentId: null },
    201
  );
}

export const textbox = (scope: Page | Locator, name: string) =>
  scope.getByRole('textbox', { name, exact: true });
export const link = (scope: Page | Locator, name: string) =>
  scope.getByRole('link', { name, exact: true });
export const article = (scope: Page | Locator) =>
  scope.getByRole('article', { name: 'Page content' });
export async function textSelection(page: Page, quote: string) {
  const target = article(page);
  await expect(target).toContainText(quote);
  await target.focus();
  await target.evaluate((el, text) => {
    const nodes = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    for (let node = nodes.nextNode(); node; node = nodes.nextNode()) {
      const start = node.textContent?.indexOf(text) ?? -1;
      if (start < 0) continue;
      const range = document.createRange();
      range.setStart(node, start);
      range.setEnd(node, start + text.length);
      const selection = window.getSelection()!;
      selection.removeAllRanges();
      selection.addRange(range);
      document.dispatchEvent(new Event('selectionchange'));
      return;
    }
    throw new Error('Quote not present in the visible text');
  }, quote);
  await expect.poll(() => page.evaluate(() => window.getSelection()?.toString())).toBe(quote);
}

export async function loseFirstReceipt(page: Page, path: string, status = 201) {
  const keys: string[] = [];
  const endpoint = '/api/v1' + path;
  // WebKit's intercepted request body omits disk-backed multipart files.
  // Let the browser send the original bytes, then lose only the response.
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === endpoint)
      keys.push(request.headers()['idempotency-key']);
  });
  const receipt = page.waitForResponse(
    (res) => res.request().method() === 'POST' && new URL(res.url()).pathname === endpoint
  );
  await page.evaluate((path) => {
    const send = window.fetch;
    window.fetch = async (input, init) => {
      const url = new URL(input instanceof Request ? input.url : input, location.href);
      if (url.pathname !== path || init?.method !== 'POST') return send(input, init);
      window.fetch = send;
      const response = await send(input, init);
      await response.arrayBuffer();
      throw new TypeError('Simulated loss after the server committed the response');
    };
  }, endpoint);
  return {
    async committed() {
      expect((await receipt).status()).toBe(status);
      await expect(page.getByRole('alert').first()).toBeVisible();
    },
    check(attempts = 2) {
      expect(keys).toHaveLength(attempts);
      expect(keys[0]).toBeTruthy();
      expect(new Set(keys).size).toBe(1);
    }
  };
}
