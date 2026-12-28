import { test, expect } from './fixtures';
import { button, heading, refocus } from './account-fixtures';
import type { Locator, Page } from '@playwright/test';
import type {
  AgentConnection,
  AgentDirectory,
  AgentInput,
  AgentProfile,
  AgentProject,
  AgentProvider
} from '../src/lib/features/admin/agents';

test.use({ trace: 'off', screenshot: 'off' });

async function chooseAction(page: Page, scope: Locator, action: string) {
  await scope.getByRole('button', { name: /^Actions for / }).click();
  await page.getByRole('menuitem', { name: action, exact: true }).click();
}

function actionsButton(scope: Locator) {
  return scope.getByRole('button', { name: /^Actions for / });
}

const project: AgentProject = {
  id: '11111111-1111-1111-1111-111111111111',
  key: 'DEMO',
  name: 'Demo project'
};

const CORALBRICKS_MODEL = 'deepseek-v4.1-flash-abliterated-value';
const FIREWORKS_MODEL = 'accounts/fireworks/models/deepseek-v4p1-flash';

function sampleProvider(
  id: string,
  name: string,
  baseUrl: string,
  models: string[]
): AgentProvider {
  return {
    id,
    name,
    protocol: id === 'anthropic' ? 'anthropic-messages' : 'openai-completions',
    baseUrl,
    bearerAuth: false,
    hasApiKey: false,
    models: models.map((model) => ({
      id: model,
      inputPrice: 0.5,
      outputPrice: 2,
      thinking: false,
      images: false
    })),
    version: 1,
    updatedAt: '2026-06-15T12:00:00Z'
  };
}

const providers: AgentProvider[] = [
  sampleProvider('anthropic', 'Anthropic', 'https://api.anthropic.com', [
    'claude-opus-5-6',
    'claude-sonnet-5-6'
  ]),
  sampleProvider('coralbricks', 'Coralbricks', 'https://inference.coralbricks.ai/v1', [
    CORALBRICKS_MODEL,
    'deepseek-v4.1-flash-value'
  ]),
  sampleProvider('fireworks', 'Fireworks', 'https://api.fireworks.ai/inference/v1', [
    FIREWORKS_MODEL,
    'accounts/fireworks/models/kimi-k3'
  ])
];

const disconnected: AgentConnection = {
  connected: false,
  hasCredentials: false,
  config: {},
  version: 1
};
const instabox: AgentConnection = {
  connected: true,
  provider: 'instabox',
  hasCredentials: true,
  config: {},
  connectedBy: { id: 'u1', name: 'Rani Putri' },
  connectedAt: '2026-06-15T12:00:00Z',
  version: 2
};
const openSandbox: AgentConnection = {
  ...instabox,
  provider: 'opensandbox',
  config: {
    serverUrl: 'http://sandbox.internal:8080',
    image: 'example/agent:1',
    vcpus: 2,
    memoryMiB: 4096
  }
};

function profileFrom(input: AgentInput, version = 1): AgentProfile {
  const now = '2026-06-15T12:00:00Z';
  return {
    id: '22222222-2222-2222-2222-222222222222',
    ...input,
    keyName: input.keyName ?? '',
    projects: input.projectIds.includes(project.id) ? [project] : [],
    restrictedProjects: 0,
    paused: false,
    unfinishedSessions: 0,
    version,
    createdAt: now,
    updatedAt: now
  };
}

test('admin connects InstaBox, creates an agent, tests, pauses and removes it', async ({
  page
}) => {
  let directory: AgentDirectory = { available: true, providers, items: [] };
  let connection = disconnected;
  let current: AgentProfile | undefined;
  const requests: { method: string; path: string; body: unknown }[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [{ project }], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    requests.push({ method: req.method(), path: url.pathname, body: req.postDataJSON() });
    if (req.method() === 'GET') return route.fulfill({ status: 200, json: connection });
    if (req.method() === 'PUT') {
      connection = { ...instabox, version: connection.version + 1 };
      return route.fulfill({ status: 200, json: connection });
    }
    if (req.method() === 'DELETE') {
      connection = { ...disconnected, version: connection.version + 1 };
      return route.fulfill({ status: 200, json: connection });
    }
    return route.continue();
  });
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const body = req.method() === 'GET' ? undefined : req.postDataJSON();
    requests.push({ method: req.method(), path, body });

    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === '/api/v1/admin/agents' && req.method() === 'POST') {
      current = profileFrom(body as AgentInput);
      directory = { ...directory, items: [current] };
      return route.fulfill({ status: 200, json: current });
    }
    if (path.endsWith('/paused') && req.method() === 'PUT' && current) {
      current = {
        ...current,
        paused: (body as { paused: boolean }).paused,
        version: current.version + 1
      };
      directory = { ...directory, items: [current] };
      return route.fulfill({ status: 200, json: current });
    }
    if (path.endsWith('/test') && req.method() === 'POST') {
      return route.fulfill({
        status: 200,
        json: { ok: true, message: 'Runner and key are ready.' }
      });
    }
    if (path === `/api/v1/admin/agents/${current?.id}` && req.method() === 'DELETE') {
      current = undefined;
      directory = { ...directory, items: [] };
      return route.fulfill({ status: 200, json: { affectedCount: 1 } });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  await expect(heading(page, 'Agents')).toBeVisible();
  await expect(page.getByText('InstaBox is connected')).toHaveCount(0);

  await page.getByLabel('InstaBox API key', { exact: true }).fill('ibk_synthetic');
  await button(page, 'Connect InstaBox').click();
  await expect(page.getByRole('status').filter({ hasText: 'InstaBox connected.' })).toBeVisible();
  await expect(page.getByText('InstaBox is connected', { exact: true })).toBeVisible();
  expect(
    requests.find((r) => r.method === 'PUT' && r.path === '/api/v1/admin/agent-connection')?.body
  ).toEqual({ provider: 'instabox', apiKey: 'ibk_synthetic', expectedVersion: 1 });

  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await page.getByLabel('Agent name', { exact: true }).fill('Calvin');
  await page.getByLabel('InstaBox key name', { exact: true }).fill('sk-this-is-a-key');
  await expect(dialog.getByRole('alert')).toContainText('not the key itself');
  await page.getByLabel('InstaBox key name', { exact: true }).fill('CALVIN_KEY');
  await dialog.getByLabel(/Demo project/).check();
  await button(dialog, 'Create agent').click();
  await expect(page.getByRole('status').filter({ hasText: 'Agent created.' })).toBeVisible();
  await expect(dialog).toBeHidden();
  const created = requests.find((r) => r.method === 'POST' && r.path === '/api/v1/admin/agents');
  expect(created?.body).toMatchObject({
    name: 'Calvin',
    tool: 'claude-code',
    provider: 'anthropic',
    model: 'claude-opus-5-6',
    keyName: 'CALVIN_KEY',
    maxMinutes: 60,
    maxCostCents: 500,
    projectIds: [project.id]
  });

  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toContainText('Claude Code');
  await expect(row).toContainText('Anthropic · claude-opus-5-6');
  await expect(row).toContainText('CALVIN_KEY');
  await expect(row).toContainText('1 h · $5.00');
  await expect(row).toContainText('Active');

  await chooseAction(page, row, 'Test');
  await expect(row.getByRole('status')).toHaveText('Runner and key are ready.');
  await chooseAction(page, row, 'Pause');
  await expect(page.getByRole('status').filter({ hasText: 'Calvin paused.' })).toBeVisible();
  await expect(row).toContainText('Paused');
  await chooseAction(page, row, 'Resume');
  await expect(page.getByRole('status').filter({ hasText: 'Calvin resumed.' })).toBeVisible();
  await expect(row).toContainText('Active');

  await chooseAction(page, row, 'Remove');
  const confirm = page.getByRole('dialog', { name: 'Remove Calvin?' });
  await button(confirm, 'Remove agent').click();
  await expect(confirm).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: 'Calvin removed.' })).toBeVisible();
  await expect(page.getByText('No agents yet.')).toBeVisible();
  expect(
    requests.some(
      (r) =>
        r.method === 'DELETE' &&
        r.path === '/api/v1/admin/agents/22222222-2222-2222-2222-222222222222'
    )
  ).toBe(true);
});

test('profiles can be created while the runner is off', async ({ page }) => {
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', (route) =>
    route.fulfill({ status: 200, json: { available: false, providers, items: [] } })
  );
  await page.goto('/admin/agents');
  await expect(
    page.getByText('Agents are turned off on this server.', { exact: false })
  ).toBeVisible();
  await expect(button(page, 'New agent')).toBeEnabled();
  await button(page, 'New agent').click();
  await expect(page.getByRole('dialog')).toBeVisible();
});

test('disconnect keeps the dialog open and shows the server error inside it', async ({ page }) => {
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', async (route) => {
    const req = route.request();
    if (req.method() === 'GET')
      return route.fulfill({
        status: 200,
        json: instabox
      });
    if (req.method() === 'DELETE')
      return route.fulfill({
        status: 409,
        json: {
          code: 'agent_machines_active',
          message:
            'Agents still have machines in InstaBox, and Still needs the saved key to delete them.'
        }
      });
    return route.continue();
  });
  await page.route('**/api/v1/admin/agents**', (route) =>
    route.fulfill({ status: 200, json: { available: true, providers, items: [] } })
  );

  await page.goto('/admin/agents');
  await expect(page.getByText('InstaBox is connected', { exact: true })).toBeVisible();
  await button(page, 'Disconnect').click();
  const dialog = page.getByRole('dialog', { name: 'Disconnect InstaBox?' });
  await expect(dialog).toBeVisible();
  await button(dialog, 'Disconnect').click();
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('alert')).toContainText(
    'Agents still have machines in InstaBox, and Still needs the saved key to delete them.'
  );
  await expect(page.getByRole('alert')).toHaveCount(1);
});

test('creating a duplicate agent shows the conflict inside the dialog', async ({ page }) => {
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    if (req.method() === 'GET')
      return route.fulfill({ status: 200, json: { available: true, providers, items: [] } });
    if (req.method() === 'POST')
      return route.fulfill({
        status: 409,
        json: { code: 'agent_name_taken', message: 'Another agent already has this name.' }
      });
    return route.continue();
  });

  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await page.getByLabel('Agent name', { exact: true }).fill('Calvin');
  await page.getByLabel('InstaBox key name', { exact: true }).fill('CALVIN_KEY');
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('alert')).toContainText('Another agent already has this name.');
});

function sampleInput(overrides: Partial<AgentInput> = {}): AgentInput {
  return {
    name: 'Calvin',
    avatarColor: '#465BC9',
    tool: 'claude-code',
    provider: 'anthropic',
    model: 'claude-opus-5-6',
    keyName: 'CALVIN_KEY',
    instructions: 'Fix bugs. Always add a test.',
    maxMinutes: 60,
    maxCostCents: 500,
    projectIds: [],
    ...overrides
  };
}

test('edit conflict keeps the typed draft and saves with the refreshed version', async ({
  page
}) => {
  let current = profileFrom(sampleInput({ instructions: 'Old instructions.' }));
  let directory: AgentDirectory = { available: true, providers, items: [current] };
  const puts: { agent: AgentInput; expectedVersion: number }[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === `/api/v1/admin/agents/${current.id}` && req.method() === 'PUT') {
      const body = req.postDataJSON() as { agent: AgentInput; expectedVersion: number };
      puts.push(body);
      if (body.expectedVersion === 1) {
        current = { ...current, version: 2, maxMinutes: 90 };
        directory = { available: true, providers, items: [current] };
        return route.fulfill({
          status: 409,
          json: {
            code: 'version_conflict',
            message: 'This agent has changed. Refresh and try again.'
          }
        });
      }
      current = profileFrom(body.agent, body.expectedVersion + 1);
      directory = { available: true, providers, items: [current] };
      return route.fulfill({ status: 200, json: current });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toBeVisible();
  await chooseAction(page, row, 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('Instructions', { exact: true }).fill('Keep my typed instructions.');
  await button(dialog, 'Save agent').click();

  await expect(dialog.getByRole('alert')).toContainText('This agent has changed.');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByLabel('Instructions', { exact: true })).toHaveValue(
    'Keep my typed instructions.'
  );

  await button(dialog, 'Save agent').click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: 'Agent saved.' })).toBeVisible();
  expect(puts).toHaveLength(2);
  expect(puts[0]).toMatchObject({
    expectedVersion: 1,
    agent: { instructions: 'Keep my typed instructions.' }
  });
  expect(puts[1]).toEqual({
    expectedVersion: 2,
    agent: sampleInput({ instructions: 'Keep my typed instructions.', maxMinutes: 90 })
  });
});

test('a newer profile version disables saving while the draft stays as-is', async ({ page }) => {
  let current = profileFrom(sampleInput({ instructions: 'Old instructions.' }));
  let directory: AgentDirectory = { available: true, providers, items: [current] };
  const puts: unknown[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === `/api/v1/admin/agents/${current.id}` && req.method() === 'PUT') {
      puts.push(req.postDataJSON());
      return route.fulfill({ status: 200, json: current });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toBeVisible();
  await chooseAction(page, row, 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('Instructions', { exact: true }).fill('Keep my typed instructions.');

  current = { ...current, version: 2, maxMinutes: 90 };
  directory = { available: true, providers, items: [current] };
  const refreshed = page.waitForResponse(
    (response) =>
      response.request().method() === 'GET' &&
      new URL(response.url()).pathname === '/api/v1/admin/agents'
  );
  await refocus(page);
  await refreshed;

  await expect(dialog.getByRole('alert')).toContainText('This agent changed elsewhere.');
  await expect(button(dialog, 'Save agent')).toBeDisabled();
  await expect(dialog.getByLabel('Instructions', { exact: true })).toHaveValue(
    'Keep my typed instructions.'
  );
  expect(puts).toHaveLength(0);

  await button(dialog, 'Reload').click();
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await expect(button(dialog, 'Save agent')).toBeEnabled();
  await expect(dialog.getByLabel('Time limit in minutes')).toHaveValue('90');
  await button(dialog, 'Save agent').click();
  await expect.poll(() => puts.length).toBe(1);
  expect(puts[0]).toMatchObject({
    expectedVersion: 2,
    agent: {
      name: 'Calvin',
      maxMinutes: 90,
      instructions: 'Keep my typed instructions.'
    }
  });
});

test('a pending retry disables starting or editing another agent until it is retried', async ({
  page
}) => {
  const first = profileFrom(sampleInput({ name: 'Calvin' }));
  const second = {
    ...profileFrom(sampleInput({ name: 'Ada', keyName: 'ADA_KEY' })),
    id: '33333333-3333-3333-3333-333333333333'
  };
  let directory: AgentDirectory = { available: true, providers, items: [first, second] };
  let fail = true;
  const puts: { agent: AgentInput; expectedVersion: number }[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === `/api/v1/admin/agents/${first.id}` && req.method() === 'PUT') {
      const body = req.postDataJSON() as { agent: AgentInput; expectedVersion: number };
      puts.push(body);
      if (fail) {
        fail = false;
        return route.fulfill({
          status: 503,
          json: { code: 'unavailable', message: 'Could not confirm the save.' }
        });
      }
      const saved = profileFrom(body.agent, body.expectedVersion + 1);
      directory = { available: true, providers, items: [saved, second] };
      return route.fulfill({ status: 200, json: saved });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  const firstRow = page.getByRole('row').filter({ hasText: 'Calvin' });
  const secondRow = page.getByRole('row').filter({ hasText: 'Ada' });
  await expect(firstRow).toBeVisible();
  await expect(secondRow).toBeVisible();
  await chooseAction(page, firstRow, 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('Instructions', { exact: true }).fill('Pending instructions.');
  await button(dialog, 'Save agent').click();
  await expect(dialog.getByRole('alert')).toContainText('Could not confirm the change.');

  await button(dialog, 'Cancel').click();
  await expect(dialog).toBeHidden();

  await expect(button(page, 'New agent')).toBeDisabled();
  await expect(actionsButton(secondRow)).toBeDisabled();
  await expect(actionsButton(firstRow)).toBeDisabled();
  const feedback = page.getByRole('alert').filter({ hasText: 'Could not confirm the change.' });
  await expect(feedback).toBeVisible();

  await button(feedback, 'Retry').click();
  await expect(page.getByRole('status').filter({ hasText: 'Agent saved.' })).toBeVisible();
  await expect(button(page, 'New agent')).toBeEnabled();
  await expect(actionsButton(secondRow)).toBeEnabled();
  expect(puts).toHaveLength(2);
  expect(puts[1]).toEqual(puts[0]);
});

test('remove conflict stays in the dialog and retries with the refreshed version', async ({
  page
}) => {
  let current = profileFrom(sampleInput());
  let directory: AgentDirectory = { available: true, providers, items: [current] };
  const deletes: number[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === `/api/v1/admin/agents/${current.id}` && req.method() === 'DELETE') {
      const body = req.postDataJSON() as { expectedVersion: number };
      deletes.push(body.expectedVersion);
      if (body.expectedVersion === 1) {
        current = { ...current, version: 2 };
        directory = { available: true, providers, items: [current] };
        return route.fulfill({
          status: 409,
          json: {
            code: 'version_conflict',
            message: 'This agent has changed. Refresh and try again.'
          }
        });
      }
      directory = { available: true, providers, items: [] };
      return route.fulfill({ status: 200, json: { affectedCount: 1 } });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toBeVisible();
  await chooseAction(page, row, 'Remove');
  const dialog = page.getByRole('dialog', { name: 'Remove Calvin?' });
  await expect(dialog).toBeVisible();
  await button(dialog, 'Remove agent').click();

  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('alert')).toContainText('This agent has changed.');

  await button(dialog, 'Remove agent').click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: 'Calvin removed.' })).toBeVisible();
  expect(deletes).toEqual([1, 2]);
});

test('agent dialog closes when the profile disappears', async ({ page }) => {
  const current = profileFrom(sampleInput());
  let directory: AgentDirectory = { available: true, providers, items: [current] };

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === `/api/v1/admin/agents/${current.id}` && req.method() === 'PUT') {
      directory = { available: true, providers, items: [] };
      return route.fulfill({
        status: 404,
        json: { code: 'not_found', message: 'The agent no longer exists.' }
      });
    }
    return route.continue();
  });

  await page.goto('/admin/agents');
  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toBeVisible();
  await chooseAction(page, row, 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('Instructions', { exact: true }).fill('This should disappear.');
  await button(dialog, 'Save agent').click();
  await expect(dialog).toBeHidden();
});

test('an old dialog error does not leak into the next dialog', async ({ page }) => {
  const current = profileFrom(sampleInput());
  const directory: AgentDirectory = { available: true, providers, items: [current] };

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === '/api/v1/admin/agents' && req.method() === 'GET')
      return route.fulfill({ status: 200, json: directory });
    if (path === '/api/v1/admin/agents' && req.method() === 'POST')
      return route.fulfill({
        status: 409,
        json: { code: 'agent_name_taken', message: 'Another agent already has this name.' }
      });
    return route.continue();
  });

  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const create = page.getByRole('dialog');
  await expect(create).toBeVisible();
  await create.getByLabel('Agent name', { exact: true }).fill('Calvin');
  await create.getByLabel('InstaBox key name', { exact: true }).fill('CALVIN_KEY');
  await button(create, 'Create agent').click();
  await expect(create.getByRole('alert')).toContainText('Another agent already has this name.');

  await button(create, 'Cancel').click();
  await expect(create).toBeHidden();
  await expect(page.getByText('Another agent already has this name.')).toHaveCount(0);

  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await chooseAction(page, row, 'Edit');
  const edit = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(edit).toBeVisible();
  await expect(edit.getByRole('alert')).toHaveCount(0);
  await expect(page.getByText('Another agent already has this name.')).toHaveCount(0);
});

test('typing the required fields clears the problem and enables Create agent', async ({ page }) => {
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [{ project }], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: instabox })
  );
  await page.route('**/api/v1/admin/agents**', (route) =>
    route.fulfill({ status: 200, json: { available: true, providers, items: [] } })
  );

  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const name = dialog.getByLabel('Agent name', { exact: true });
  const key = dialog.getByLabel('InstaBox key name', { exact: true });
  const create = button(dialog, 'Create agent');
  const alert = dialog.getByRole('alert');

  await name.pressSequentially('Calvin');
  await expect(name).toHaveValue('Calvin');
  await expect(alert).toHaveText('Enter the name of the key saved in InstaBox.');
  await expect(create).toBeDisabled();
  await key.pressSequentially('CALVIN_KEY');
  await expect(alert).toHaveCount(0);
  await expect(create).toBeEnabled();

  await name.fill('');
  await expect(alert).toHaveText('Enter an agent name.');
  await expect(create).toBeDisabled();
});

test('an untouched New agent form shows examples, not an error', async ({ page }) => {
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', (route) =>
    route.fulfill({ status: 200, json: { available: true, providers, items: [] } })
  );

  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  await expect(button(dialog, 'Create agent')).toBeDisabled();
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  // A bare "Calvin" reads as a filled-in name next to "Enter an agent name."
  for (const label of ['Agent name', 'InstaBox key name', 'Instructions']) {
    const field = dialog.getByLabel(label, { exact: true });
    await expect(field).toHaveValue('');
    await expect(field).toHaveAttribute('placeholder', /^Such as /);
  }

  // Once something changes, the missing name is explained.
  await dialog.getByLabel('Instructions', { exact: true }).fill('Fix bugs.');
  await expect(dialog.getByRole('alert')).toHaveText('Enter an agent name.');
});

test('editing an agent name validates, enables saving and sends the new name', async ({ page }) => {
  let current = profileFrom(sampleInput());
  const puts: { agent: AgentInput; expectedVersion: number }[] = [];

  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: disconnected })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    if (req.method() === 'PUT') {
      const body = req.postDataJSON() as { agent: AgentInput; expectedVersion: number };
      puts.push(body);
      current = profileFrom(body.agent, body.expectedVersion + 1);
      return route.fulfill({ status: 200, json: current });
    }
    return route.fulfill({ status: 200, json: { available: true, providers, items: [current] } });
  });

  await page.goto('/admin/agents');
  await chooseAction(page, page.getByRole('row').filter({ hasText: 'Calvin' }), 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  const name = dialog.getByLabel('Agent name', { exact: true });
  const save = button(dialog, 'Save agent');
  const alert = dialog.getByRole('alert');
  await expect(name).toHaveValue('Calvin');
  await expect(save).toBeDisabled();
  await expect(alert).toHaveCount(0);

  await name.fill('');
  await expect(alert).toHaveText('Enter an agent name.');
  await expect(save).toBeDisabled();
  await name.pressSequentially('Hobbes');
  await expect(alert).toHaveCount(0);
  await expect(save).toBeEnabled();

  await save.click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('row').filter({ hasText: 'Hobbes' })).toBeVisible();
  expect(puts).toEqual([{ expectedVersion: 1, agent: sampleInput({ name: 'Hobbes' }) }]);
});

type Mock = { directory: AgentDirectory; posts: AgentInput[]; puts: unknown[] };

// Answers for agents and providers from one directory, as the server would.
async function mockAgents(
  page: Page,
  items: AgentProfile[] = [],
  connection = disconnected
): Promise<Mock> {
  const mock: Mock = {
    directory: { available: true, items, providers: structuredClone(providers) },
    posts: [],
    puts: []
  };
  await page.route('**/api/v1/admin/projects**', (route) =>
    route.fulfill({ status: 200, json: { items: [], nextCursor: null } })
  );
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: connection })
  );
  await page.route('**/api/v1/admin/agents**', async (route) => {
    const req = route.request();
    if (req.method() === 'GET') return route.fulfill({ status: 200, json: mock.directory });
    if (req.method() === 'PUT') {
      const body = req.postDataJSON() as { agent: AgentInput; expectedVersion: number };
      mock.puts.push(body);
      const saved = profileFrom(body.agent, body.expectedVersion + 1);
      mock.directory.items = [saved];
      return route.fulfill({ status: 200, json: saved });
    }
    const input = req.postDataJSON() as AgentInput;
    mock.posts.push(input);
    mock.directory.items = [profileFrom(input)];
    return route.fulfill({ status: 201, json: mock.directory.items[0] });
  });
  return mock;
}

function agentFields(dialog: Locator) {
  const combo = (name: string) => dialog.getByRole('combobox', { name, exact: true });
  const choose = async (field: Locator, option: string) => {
    await field.click();
    await dialog.page().getByRole('option', { name: option, exact: true }).click();
  };
  return {
    name: dialog.getByLabel('Agent name', { exact: true }),
    key: dialog.getByLabel('InstaBox key name', { exact: true }),
    tool: combo('Coding tool'),
    provider: combo('Provider'),
    model: combo('Model'),
    choose
  };
}

test('Pi starts with Coralbricks and any provider and model can be chosen', async ({ page }) => {
  const mock = await mockAgents(page);
  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const { name, key, tool, provider, model, choose } = agentFields(dialog);

  await name.fill('Calvin');
  await key.fill('CORALBRICKS_KEY');
  await choose(tool, 'Pi');
  await expect(provider).toHaveText('Coralbricks');
  await expect(model).toHaveText(CORALBRICKS_MODEL);
  await expect(dialog.getByText('Runs at inference.coralbricks.ai')).toBeVisible();

  // Every configured provider is offered, and each brings its own models.
  await provider.click();
  await expect(page.getByRole('option')).toHaveText(['Anthropic', 'Coralbricks', 'Fireworks']);
  await page.getByRole('option', { name: 'Fireworks', exact: true }).click();
  await expect(model).toHaveText(FIREWORKS_MODEL);
  await choose(model, 'accounts/fireworks/models/kimi-k3');
  await choose(provider, 'Anthropic');
  await expect(model).toHaveText('claude-opus-5-6');

  // Going back brings back the choice, also through another tool.
  await choose(provider, 'Fireworks');
  await expect(model).toHaveText('accounts/fireworks/models/kimi-k3');
  await choose(tool, 'Claude Code');
  await expect(provider).toHaveText('Anthropic');
  await choose(tool, 'Pi');
  await expect(provider).toHaveText('Fireworks');
  await expect(model).toHaveText('accounts/fireworks/models/kimi-k3');
  await expect(name).toHaveValue('Calvin');
  await expect(key).toHaveValue('CORALBRICKS_KEY');

  await choose(provider, 'Coralbricks');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeHidden();
  expect(mock.posts).toHaveLength(1);
  expect(mock.posts[0]).toMatchObject({
    name: 'Calvin',
    tool: 'pi',
    provider: 'coralbricks',
    model: CORALBRICKS_MODEL,
    keyName: 'CORALBRICKS_KEY'
  });
});

test('Claude Code takes any model name', async ({ page }) => {
  const mock = await mockAgents(page);
  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const { name, key, provider, model } = agentFields(dialog);
  await name.fill('Calvin');
  await key.fill('CALVIN_KEY');
  await expect(provider).toHaveText('Anthropic');
  await model.fill('');
  await expect(dialog.getByRole('alert')).toHaveText('Choose a model.');
  await model.fill('claude-next');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeHidden();
  expect(mock.posts[0]).toMatchObject({ provider: 'anthropic', model: 'claude-next' });
});

test('a new agent starts with the provider that Pi agents use already', async ({ page }) => {
  await mockAgents(page, [
    profileFrom(sampleInput({ tool: 'pi', provider: 'fireworks', model: FIREWORKS_MODEL }))
  ]);
  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const { tool, provider, model, choose } = agentFields(dialog);
  await choose(tool, 'Pi');
  await expect(provider).toHaveText('Fireworks');
  await expect(model).toHaveText(FIREWORKS_MODEL);
});

test('editing shows a saved provider and model that are gone', async ({ page }) => {
  const mock = await mockAgents(page, [
    profileFrom(sampleInput({ tool: 'pi', provider: 'groq', model: 'custom-model' }))
  ]);
  await page.goto('/admin/agents');
  await chooseAction(page, page.getByRole('row').filter({ hasText: 'Calvin' }), 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Calvin' });
  const { provider, model, name, choose } = agentFields(dialog);
  await expect(provider).toHaveText('groq (not available)');
  await expect(model).toHaveText('custom-model (not available)');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await name.fill('Hobbes');
  await expect(dialog.getByRole('alert')).toContainText('groq is not set up here');
  await expect(button(dialog, 'Save agent')).toBeDisabled();

  await choose(provider, 'Fireworks');
  await expect(model).toHaveText(FIREWORKS_MODEL);
  await button(dialog, 'Save agent').click();
  await expect(dialog).toBeHidden();
  expect(mock.puts).toMatchObject([
    { expectedVersion: 1, agent: { name: 'Hobbes', provider: 'fireworks', model: FIREWORKS_MODEL } }
  ]);
});

test('a provider can be added while creating an agent, through the real server', async ({
  page
}) => {
  const suffix = Date.now().toString(36);
  const title = 'Gateway ' + suffix;
  const agent = 'Calvin ' + suffix;
  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const { name, key, tool, provider, model, choose } = agentFields(dialog);
  await name.fill(agent);
  await key.fill('GATEWAY_KEY');
  await choose(tool, 'Pi');
  await button(dialog, 'Add provider').click();

  const add = page.getByRole('dialog', { name: 'Add provider' });
  await expect(add).toBeVisible();
  await expect(dialog).toHaveCount(0);
  await expect(add.getByRole('alert')).toHaveCount(0);
  await add.getByLabel('Provider name', { exact: true }).fill(title);
  await expect(add.getByRole('alert')).toHaveText('Enter the base URL of the API.');
  const url = add.getByLabel('Base URL', { exact: true });
  await url.fill('https://llm.example.com/v1/chat/completions');
  await expect(add.getByRole('alert')).toContainText('Leave out /chat/completions');
  await url.fill('https://llm.example.com/v1');
  await expect(
    add.getByText('Agents call https://llm.example.com/v1/chat/completions')
  ).toBeVisible();
  await add.getByLabel('Model name', { exact: true }).fill('vendor/one:free');
  await expect(add.getByRole('alert')).toContainText('input and output price of vendor/one:free');
  await add.getByLabel('Input price', { exact: true }).fill('0');
  await add.getByLabel('Output price', { exact: true }).fill('0.4');
  await expect(button(add, 'Add provider')).toBeDisabled();
  await add.getByLabel('Input price', { exact: true }).fill('0.1');
  await expect(add.getByRole('alert')).toHaveCount(0);
  await button(add, 'Add provider').click();

  // Back in the same draft, with the new provider chosen.
  await expect(dialog).toBeVisible();
  await expect(add).toHaveCount(0);
  await expect(name).toHaveValue(agent);
  await expect(key).toHaveValue('GATEWAY_KEY');
  await expect(tool).toHaveText('Pi');
  await expect(provider).toHaveText(title);
  await expect(model).toHaveText('vendor/one:free');

  // A model that is missing is added on the way, too.
  await button(dialog, `Add a model or edit ${title}`).click();
  const edit = page.getByRole('dialog', { name: 'Edit ' + title });
  await button(edit, 'Add model').click();
  const added = edit.getByRole('group', { name: 'New model' });
  await expect(added.getByLabel('Model name', { exact: true })).toBeFocused();
  await page.keyboard.type('vendor/two');
  const second = edit.getByRole('group', { name: 'vendor/two' });
  await second.getByLabel('Input price', { exact: true }).fill('1.5');
  await second.getByLabel('Output price', { exact: true }).fill('6');
  await button(edit, 'Save provider').click();
  await expect(dialog).toBeVisible();
  await expect(model).toHaveText('vendor/two');
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeHidden();
  const row = page.getByRole('row').filter({ hasText: agent });
  await expect(row).toContainText(`${title} · vendor/two`);

  // The provider is in use now, so it stays.
  const table = page.getByRole('region', { name: 'Model providers' }).last();
  const line = table.getByRole('row').filter({ hasText: title });
  await expect(line).toContainText('1 agent');
  await chooseAction(page, line, 'Remove');
  const remove = page.getByRole('dialog', { name: `Remove ${title}?` });
  await button(remove, 'Remove provider').click();
  await expect(remove.getByRole('alert')).toContainText(`${agent} uses this provider.`);
  await button(remove, 'Cancel').click();

  await chooseAction(page, row, 'Remove');
  await button(page.getByRole('dialog'), 'Remove agent').click();
  await expect(row).toHaveCount(0);
  await chooseAction(page, line, 'Remove');
  await button(remove, 'Remove provider').click();
  await expect(remove).toBeHidden();
  await expect(line).toHaveCount(0);
});

test('leaving the provider dialog keeps the agent draft', async ({ page }) => {
  await mockAgents(page);
  await page.goto('/admin/agents');
  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  const { name, tool, provider, model, choose } = agentFields(dialog);
  await name.fill('Calvin');
  await choose(tool, 'Pi');
  await choose(model, 'deepseek-v4.1-flash-value');
  await button(dialog, 'Add provider').click();
  await button(page.getByRole('dialog', { name: 'Add provider' }), 'Back to agent').click();
  await expect(name).toHaveValue('Calvin');
  await expect(provider).toHaveText('Coralbricks');
  await expect(model).toHaveText('deepseek-v4.1-flash-value');

  // A new dialog starts afresh.
  await button(dialog, 'Cancel').click();
  await button(page, 'New agent').click();
  await expect(name).toHaveValue('');
});

test('a provider that changed elsewhere keeps the draft until the latest is loaded', async ({
  page
}) => {
  const mock = await mockAgents(page);
  const sent: { expectedVersion: number; provider: AgentProvider }[] = [];
  await page.route('**/api/v1/admin/agent-providers/coralbricks', (route) => {
    const body = route.request().postDataJSON() as (typeof sent)[number];
    sent.push(body);
    const index = mock.directory.providers.findIndex((item) => item.id === 'coralbricks');
    const current = mock.directory.providers[index];
    if (sent.length === 1) {
      mock.directory.providers[index] = {
        ...current,
        baseUrl: 'https://new.example.com',
        version: 2
      };
      return route.fulfill({
        status: 409,
        json: { code: 'version_conflict', message: 'This AI provider has changed.' }
      });
    }
    const next = { ...current, ...body.provider, version: 3 };
    mock.directory.providers[index] = next;
    return route.fulfill({ status: 200, json: next });
  });
  await page.goto('/admin/agents');
  await chooseAction(page, page.getByRole('row').filter({ hasText: 'Coralbricks' }), 'Edit');
  const dialog = page.getByRole('dialog', { name: 'Edit Coralbricks' });
  await expect(button(dialog, 'Save provider')).toBeDisabled();
  await dialog.getByLabel('Provider name', { exact: true }).fill('Bricks');
  await button(dialog, 'Save provider').click();
  await expect(dialog.getByRole('alert')).toContainText('This provider changed elsewhere.');
  await expect(dialog.getByLabel('Provider name', { exact: true })).toHaveValue('Bricks');
  await expect(button(dialog, 'Save provider')).toBeDisabled();
  await button(dialog, 'Load latest').click();
  await expect(dialog.getByLabel('Base URL', { exact: true })).toHaveValue(
    'https://new.example.com'
  );
  await dialog.getByLabel('Provider name', { exact: true }).fill('Bricks');
  await button(dialog, 'Save provider').click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('row').filter({ hasText: 'new.example.com' })).toContainText(
    'Bricks'
  );
  expect(sent.map((body) => body.expectedVersion)).toEqual([1, 2]);
});

test('the sandbox form tests a draft, explains a switch and keeps the draft when it is refused', async ({
  page
}) => {
  await mockAgents(page);
  const sent: { method: string; path: string; body: unknown }[] = [];
  let connection = instabox;
  await page.route('**/api/v1/admin/agent-connection**', (route) => {
    const req = route.request();
    if (req.method() === 'GET') return route.fulfill({ status: 200, json: connection });
    const path = new URL(req.url()).pathname.replace('/api/v1/admin/agent-connection', '');
    const body = req.postDataJSON();
    sent.push({ method: req.method(), path, body });
    if (path === '/test')
      return route.fulfill({
        status: 200,
        json: body.provider
          ? { ok: false, message: 'OpenSandbox refused the API key.' }
          : { ok: true, message: 'InstaBox answered and accepted the connection.' }
      });
    if (sent.filter((item) => item.method === 'PUT').length === 1)
      return route.fulfill({
        status: 409,
        json: { code: 'agent_machines_active', message: 'Agents still have machines in InstaBox.' }
      });
    connection = { ...openSandbox, version: 3 };
    return route.fulfill({ status: 200, json: connection });
  });
  await page.goto('/admin/agents');
  const panel = page.getByRole('region', { name: 'Sandbox', exact: true });
  await button(panel, 'Test connection').click();
  await expect(panel.getByRole('status')).toHaveText(
    'InstaBox answered and accepted the connection.'
  );
  expect(sent).toEqual([{ method: 'POST', path: '/test', body: {} }]);

  await button(panel, 'Edit').click();
  await expect(panel.getByRole('status')).toHaveCount(0);
  await expect(panel.getByText('Saved', { exact: true })).toBeVisible();
  await expect(button(panel, 'Save connection')).toBeDisabled();
  await panel.getByRole('combobox', { name: 'Sandbox service' }).click();
  await page.getByRole('option', { name: 'OpenSandbox', exact: true }).click();
  await expect(panel.getByText('Saved', { exact: true })).toHaveCount(0);
  await expect(panel.getByText(/Saving switches new sessions from InstaBox/)).toBeVisible();
  await expect(panel.getByText('mode = "dns+nft"')).toBeVisible();
  await expect(panel.getByRole('alert')).toHaveText('Enter the address of the server.');
  await expect(button(panel, 'Test connection')).toBeDisabled();
  await panel.getByLabel('Server URL', { exact: true }).fill('http://sandbox.internal:8080');
  await panel.getByLabel('OpenSandbox API key', { exact: true }).fill('synthetic-key');
  await expect(panel.getByLabel('Container image', { exact: true })).toHaveValue(
    'node:22-bookworm'
  );
  await expect(panel.getByLabel('Memory (MiB)', { exact: true })).toHaveValue('8192');
  await panel.getByLabel('CPUs', { exact: true }).fill('2');
  const draft = {
    provider: 'opensandbox',
    apiKey: 'synthetic-key',
    config: {
      serverUrl: 'http://sandbox.internal:8080',
      image: 'node:22-bookworm',
      vcpus: 2,
      memoryMiB: 8192
    }
  };
  await button(panel, 'Test connection').click();
  await expect(panel.getByRole('alert')).toHaveText('OpenSandbox refused the API key.');
  expect(sent.at(-1)).toEqual({ method: 'POST', path: '/test', body: draft });

  await button(panel, 'Switch to OpenSandbox').click();
  await expect(page.getByText('Agents still have machines in InstaBox.')).toBeVisible();
  await expect(panel.getByLabel('OpenSandbox API key', { exact: true })).toHaveValue(
    'synthetic-key'
  );
  await button(panel, 'Switch to OpenSandbox').click();
  await expect(
    page.getByRole('status').filter({ hasText: 'Switched to OpenSandbox.' })
  ).toBeVisible();
  expect(sent.at(-1)).toEqual({ method: 'PUT', path: '', body: { ...draft, expectedVersion: 2 } });
  await expect(panel.getByText('OpenSandbox is connected', { exact: true })).toBeVisible();
  await expect(panel.getByText('example/agent:1')).toBeVisible();

  // Cancel leaves nothing of the draft.
  await button(panel, 'Edit').click();
  await expect(panel.getByLabel('OpenSandbox API key', { exact: true })).toHaveValue('');
  await button(panel, 'Remove saved key').click();
  await panel.getByLabel('Server URL', { exact: true }).fill('http://other.internal:8080');
  await button(panel, 'Cancel').click();
  await button(panel, 'Edit').click();
  await expect(panel.getByLabel('Server URL', { exact: true })).toHaveValue(
    'http://sandbox.internal:8080'
  );
  await expect(button(panel, 'Remove saved key')).toBeVisible();
  await expect(button(panel, 'Save connection')).toBeDisabled();
});

test('a connection that changed elsewhere does not overwrite a draft', async ({ page }) => {
  await mockAgents(page);
  let connection = openSandbox;
  await page.route('**/api/v1/admin/agent-connection**', (route) =>
    route.fulfill({ status: 200, json: connection })
  );
  await page.goto('/admin/agents');
  const panel = page.getByRole('region', { name: 'Sandbox', exact: true });
  await button(panel, 'Edit').click();
  const cpus = panel.getByLabel('CPUs', { exact: true });
  await cpus.fill('3');
  connection = {
    ...openSandbox,
    version: 3,
    config: { ...openSandbox.config, vcpus: 6 }
  };
  await refocus(page);
  await expect(panel.getByRole('alert')).toContainText('changed elsewhere');
  await expect(cpus).toHaveValue('3');
  await expect(button(panel, 'Save connection')).toBeDisabled();
  await button(panel, 'Reload').click();
  await expect(panel.getByText('6 CPUs · 4096 MiB')).toBeVisible();
});

test('the agent dialog asks for what the active sandbox needs', async ({ page }) => {
  const mock = await mockAgents(page, [profileFrom(sampleInput())], openSandbox);
  await page.route('**/api/v1/admin/agent-providers/anthropic', (route) => {
    const { provider } = route.request().postDataJSON();
    mock.puts.push(provider);
    const next = { ...mock.directory.providers[0], hasApiKey: true, version: 2 };
    mock.directory.providers[0] = next;
    return route.fulfill({ status: 200, json: next });
  });
  await page.goto('/admin/agents');
  const row = page.getByRole('row').filter({ hasText: 'Calvin' });
  await expect(row).toContainText('Missing');

  // A name from the time with InstaBox can still be seen and removed.
  await chooseAction(page, row, 'Edit');
  const edit = page.getByRole('dialog', { name: 'Edit Calvin' });
  await expect(edit.getByLabel('InstaBox key name', { exact: true })).toHaveValue('CALVIN_KEY');
  await expect(edit.getByText('Only InstaBox uses this.')).toBeVisible();
  await button(edit, 'Cancel').click();

  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  await expect(dialog.getByLabel('InstaBox key name', { exact: true })).toHaveCount(0);
  await expect(dialog.getByText(/Anthropic has no saved API key/)).toBeVisible();
  await dialog.getByLabel('Agent name', { exact: true }).fill('Hobbes');
  await button(dialog, 'Add API key').click();
  const provider = page.getByRole('dialog', { name: 'Edit Anthropic' });
  await provider.getByLabel('Provider API key', { exact: true }).fill('sk-synthetic');
  await button(provider, 'Save provider').click();
  await expect(
    dialog.getByText('Uses the saved API key from Anthropic via OpenSandbox Credential Vault.')
  ).toBeVisible();
  await expect(dialog.getByLabel('Agent name', { exact: true })).toHaveValue('Hobbes');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeHidden();
  expect(mock.puts).toMatchObject([{ name: 'Anthropic', apiKey: 'sk-synthetic' }]);
  expect(mock.posts).toMatchObject([{ name: 'Hobbes', keyName: '' }]);
});
