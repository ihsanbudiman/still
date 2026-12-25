import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect } from './fixtures';
import { read, write } from './issue-fixtures';
import type { components } from '../src/lib/api/schema';

export type AiSettings = components['schemas']['AiSettings'];

export { expect };
export const test = base.extend<{ consoleGuard: void }>({
  consoleGuard: [
    async ({ page }, use) => {
      const failures = collectConsoleErrors(page);
      await use();
      expect(failures, 'browser console errors').toEqual([]);
    },
    { auto: true }
  ]
});

export function collectConsoleErrors(page: Page) {
  const failures: string[] = [];
  page.on('pageerror', (error) => failures.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error') failures.push(message.text());
  });
  return failures;
}

export type FakeCall = { id: string; name: string; arguments: unknown };
export type FakeTurn = {
  text?: string[];
  calls?: FakeCall[];
  stop?: string;
  status?: number;
  delayMs?: number;
  truncate?: boolean;
  usage?: { input?: number; output?: number };
};
export type FakeRequest = {
  method: string;
  path: string;
  body: Record<string, unknown>;
  rawBody: string;
};

export const MODEL = 'fake-model';
const CHECK_TURNS: FakeTurn[] = [
  { calls: [{ id: 'check-call', name: 'still_check', arguments: {} }] },
  { text: ['ok'] }
];

function fakeAIURL() {
  const url = process.env.STILL_TEST_FAKE_AI_URL;
  if (!url) throw new Error('Use ci/verify-stack.sh to start the isolated fake AI provider.');
  return url;
}

export async function resetFakeAI(request: APIRequestContext, turns: FakeTurn[] = []) {
  const response = await request.post(fakeAIURL() + '/control/reset', { data: { turns } });
  expect(response.status(), 'reset fake AI provider').toBe(200);
}

export async function pushFakeAI(request: APIRequestContext, turns: FakeTurn[] = []) {
  const response = await request.post(fakeAIURL() + '/control/push', { data: { turns } });
  expect(response.status(), 'push fake AI turns').toBe(200);
}

export async function fakeRequests(request: APIRequestContext): Promise<FakeRequest[]> {
  const response = await request.get(fakeAIURL() + '/control/requests');
  expect(response.status(), 'read fake AI requests').toBe(200);
  return ((await response.json()) as { requests: FakeRequest[] }).requests;
}

export async function enableAssistant(
  request: APIRequestContext,
  turns: FakeTurn[] = [],
  limits: { daily?: number; monthly?: number; days?: number } = {}
) {
  await resetFakeAI(request, CHECK_TURNS);
  await write<AiSettings>(request, 'POST', '/admin/ai/check', { model: MODEL }, 200);
  const current = await read<AiSettings>(request, '/admin/ai');
  const saved = await write<AiSettings>(
    request,
    'PATCH',
    '/admin/ai',
    {
      enabled: true,
      model: MODEL,
      dailyMessagesPerUser: limits.daily ?? 100,
      monthlyTokens: limits.monthly ?? 5_000_000,
      tokenMaxDays: limits.days ?? 90,
      expectedVersion: current.version
    },
    200
  );
  await resetFakeAI(request, turns);
  return saved;
}

export async function disableAssistant(request: APIRequestContext) {
  const current = await read<AiSettings>(request, '/admin/ai');
  if (!current.enabled) return current;
  return write<AiSettings>(
    request,
    'PATCH',
    '/admin/ai',
    {
      enabled: false,
      model: current.model || MODEL,
      dailyMessagesPerUser: current.dailyMessagesPerUser,
      monthlyTokens: current.monthlyTokens,
      tokenMaxDays: current.tokenMaxDays,
      expectedVersion: current.version
    },
    200
  );
}

export const assistantDialog = (page: Page) =>
  page.getByRole('dialog', { name: 'Assistant', exact: true });

export const composer = (page: Page) =>
  assistantDialog(page).getByRole('textbox', { name: 'Message assistant', exact: true });

export async function sendAssistant(page: Page, text: string) {
  const input = composer(page);
  await input.fill(text);
  await input.press('Enter');
}

export async function conversationText(page: Page) {
  return assistantDialog(page).getByRole('region', { name: 'Conversation' }).innerText();
}
