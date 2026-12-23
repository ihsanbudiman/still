import { randomUUID } from 'node:crypto';
import { expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import type { Board, Issue, Me, Project } from '../src/lib/api/client';
import { test as signedIn, loginAPI, loginUI, testCredentials } from './fixtures';

const origin = process.env.STILL_TEST_URL!;
const newKey = () => 'QA' + randomUUID().slice(0, 7).toUpperCase();
const headers = () => ({ Origin: origin, 'Idempotency-Key': randomUUID() });
const card = (scope: Page | Locator, key: string) =>
  scope.locator('[data-issue-key="' + key + '"]');
const column = (page: Page, name: string) => page.getByRole('region', { name, exact: true });

async function snapshot(request: APIRequestContext, project: Project): Promise<Board> {
  const response = await request.get('/api/v1/boards/' + project.defaultBoardId + '/cards');
  expect(response.status()).toBe(200);
  return response.json();
}

async function projectWithCards(request: APIRequestContext, assigned = false, prefix = '') {
  const me: Me = await (await request.get('/api/v1/me')).json();
  const key = newKey();
  const result = await request.post('/api/v1/projects', {
    headers: headers(),
    data: {
      key,
      name: 'Zebra test ' + key,
      visibility: 'private',
      leadId: me.user.id
    }
  });
  expect(result.status()).toBe(201);
  const project: Project = await result.json();
  const board = await snapshot(request, project);
  for (const title of ['First card', 'Second card', 'Third card']) {
    const created = await request.post('/api/v1/projects/' + key + '/issues', {
      headers: headers(),
      data: {
        title: prefix + title,
        columnId: board.columns[0].id,
        assigneeId: assigned ? me.user.id : undefined
      }
    });
    expect(created.status()).toBe(201);
  }
  return snapshot(request, project);
}

async function audit(page: Page) {
  const result = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(
    result.violations.map((item) => ({ id: item.id, nodes: item.nodes.map((node) => node.target) }))
  ).toEqual([]);
}

test('first administrator signs in, makes a private project, creates and moves two cards', async ({
  page
}) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: /Sign in/ })).toBeVisible();
  await audit(page);
  await loginUI(page, 'owner');
  await expect(page.getByRole('heading', { name: /Welcome/ })).toBeVisible();
  await expect(page.getByText('Warung POS')).toHaveCount(0);
  await page.getByRole('button', { name: 'Create project', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const key = newKey();
  await dialog.getByLabel('Project name').fill('Notebook');
  await dialog.getByLabel('Project key').fill(key.toLowerCase());
  await dialog.getByLabel('Visibility').selectOption('private');
  await expect(dialog.getByLabel('Lead')).toBeEnabled();
  await audit(page);
  await dialog.getByRole('button', { name: 'Create project', exact: true }).click();
  await expect(page).toHaveURL((url) => url.pathname === '/p/' + key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await expect(page.locator('[data-issue-key]')).toHaveCount(0);
  const project: Project = await (await page.request.get('/api/v1/projects/' + key)).json();
  expect(project.visibility).toBe('private');
  expect(project.lead.name).toBe('Test Owner');
  expect((await snapshot(page.request, project)).columns.map((c) => c.name)).toEqual([
    'To do',
    'In progress',
    'In review',
    'Done'
  ]);
  for (const [index, title] of ['Set up notebooks', 'Prepare invitations'].entries()) {
    await page.getByRole('button', { name: 'Add issue to To do' }).click();
    await dialog.getByLabel('Issue title').fill(title);
    await dialog
      .getByRole('textbox', { name: 'Description', exact: true })
      .fill('A synthetic description.');
    await dialog.getByRole('button', { name: 'Assignee: Unassigned' }).click();
    await page
      .getByRole('dialog', { name: 'Assignee', exact: true })
      .getByRole('button', { name: 'Test Owner', exact: true })
      .click();
    await dialog.getByRole('button', { name: 'Create issue', exact: true }).click();
    await expect(dialog).not.toBeVisible();
    await expect(card(column(page, 'To do'), key + '-' + (index + 1))).toContainText(title);
  }
  await card(page, key + '-1').focus();
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'More fields', exact: true }).click();
  await dialog
    .getByRole('combobox', { name: 'Move to', exact: true })
    .selectOption({ label: 'In progress' });
  const moved = page.waitForResponse(
    (res) => res.url().endsWith('/move') && res.request().method() === 'POST'
  );
  await dialog.getByRole('button', { name: 'Move issue', exact: true }).click();
  expect((await moved).status()).toBe(200);
  await expect(dialog.getByRole('combobox', { name: 'Move to', exact: true })).toBeEnabled();
  await page.keyboard.press('Escape');
  await expect(dialog).not.toBeVisible();
  await page.reload();
  await expect(card(column(page, 'In progress'), key + '-1')).toBeVisible();
  await expect(card(column(page, 'To do'), key + '-2')).toBeVisible();
  await page.goto('/issue/' + key + '-1');
  const detail = page.getByRole('article', { name: 'Issue', exact: true });
  await expect(detail).toBeVisible();
  await expect(detail).toContainText(key + '-1');
  await expect(detail).toContainText('Set up notebooks');
  await expect(detail).toContainText('A synthetic description.');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveCount(0);
  await audit(page);
  await page.goto('/p/' + key);
  await expect(card(page, key + '-2')).toBeVisible();
  await page
    .getByRole('complementary', { name: 'Sidebar' })
    .getByRole('button', { name: 'Test Owner', exact: true })
    .click();
  await page.getByRole('menuitem', { name: 'Sign out' }).click();
  await expect(page).toHaveURL(/\/login/);
  expect((await page.request.get('/api/v1/me')).status()).toBe(401);
  await page.goBack();
  await expect(page.locator('[data-issue-key]')).toHaveCount(0);
});

signedIn(
  'a dropped create response can be retried without creating a second card',
  async ({ page }) => {
    const { project } = await projectWithCards(page.request);
    await page.goto('/p/' + project.key);
    const url = '**/api/v1/projects/' + project.key + '/issues';
    const keys: string[] = [];
    await page.route(url, async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      keys.push(route.request().headers()['idempotency-key']);
      if (keys.length === 1) {
        const response = await route.fetch();
        expect(response.status()).toBe(201);
        return route.abort('connectionreset');
      }
      return route.continue();
    });
    await page.getByRole('button', { name: 'Add issue to To do' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Issue title').fill('Only one copy');
    await dialog.getByRole('button', { name: 'Create issue' }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await expect(dialog.getByLabel('Issue title')).toHaveValue('Only one copy');
    await dialog.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(dialog).not.toBeVisible();
    expect(keys).toHaveLength(2);
    expect(keys[0]).toBeTruthy();
    expect(keys[1]).toBe(keys[0]);
    expect(
      (await snapshot(page.request, project)).cards.filter((i) => i.title === 'Only one copy')
    ).toHaveLength(1);
    await page.reload();
    await expect(page.getByText('Only one copy', { exact: true })).toHaveCount(1);
  }
);

signedIn(
  'a rejected move restores exact order and a drag persists across reload',
  async ({ page }) => {
    const { project, cards } = await projectWithCards(page.request);
    await page.goto('/p/' + project.key);
    const first = card(page, cards[0].key);
    const second = card(page, cards[1].key);
    await expect(first).toBeVisible();
    await page.route(
      '**/api/v1/issues/' + cards[1].id + '/move',
      (route) =>
        route.fulfill({
          status: 409,
          json: { code: 'stale_position', message: 'Position changed. Refresh and try again.' }
        }),
      { times: 1 }
    );
    await second.click();
    const dialog = page.getByRole('dialog');
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await dialog
      .getByRole('combobox', { name: 'Move to', exact: true })
      .selectOption({ label: 'In review' });
    await dialog.getByRole('button', { name: 'Move issue', exact: true }).click();
    await expect(page.getByRole('alert').first()).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).not.toBeVisible();
    const order = () =>
      column(page, 'To do')
        .locator('[data-issue-key]')
        .evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-issue-key')));
    await expect.poll(order).toEqual(cards.map((c) => c.key));
    expect((await snapshot(page.request, project)).cards).toEqual(cards);
    await second.dragTo(first, { targetPosition: { x: 18, y: 8 } });
    const expected = [cards[1].key, cards[0].key, cards[2].key];
    await expect.poll(order).toEqual(expected);
    await expect
      .poll(async () => (await snapshot(page.request, project)).cards.map((c) => c.key))
      .toEqual(expected);
    await page.reload();
    await expect.poll(order).toEqual(expected);
  }
);

test('viewer sees only permitted data and cannot mutate cards through UI or API', async ({
  page
}) => {
  await loginAPI(page.request, 'viewer');
  await page.goto('/p/WR');
  await expect(card(page, 'WR-11')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Create', exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: /Add issue to/ })).toHaveCount(0);
  await page.keyboard.press('c');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await card(page, 'WR-11').click();
  await expect(page.getByRole('dialog')).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Move to', exact: true })).toHaveCount(0);
  const issue: Issue = await (await page.request.get('/api/v1/projects/WR/issues/11')).json();
  const denied = await page.request.post('/api/v1/projects/WR/issues', {
    headers: headers(),
    data: { title: 'Denied', columnId: issue.columnId }
  });
  expect(denied.status()).toBe(403);
  expect((await page.request.get('/api/v1/members')).status()).toBe(403);
  const badOrigin = await page.request.post('/api/v1/auth/logout', {
    headers: { Origin: 'https://invalid.test' }
  });
  expect(badOrigin.status()).toBe(403);
  expect((await page.request.get('/api/v1/me')).status()).toBe(200);
});

test('login respects a direct board destination and removes project data after revocation', async ({
  page
}) => {
  await page.goto('/p/WR/board?assignee=me&status=open&sprint=all');
  await expect(page).toHaveURL(/\/login\?next=/);
  await loginUI(page, 'member');
  await expect(page).toHaveURL(
    (url) => url.pathname === '/p/WR/board' && url.searchParams.get('assignee') === 'me'
  );
  await expect(card(page, 'WR-11')).toBeVisible();
  await expect(card(page, 'WR-9')).toHaveCount(0);
  expect(
    (await page.request.post('/api/v1/auth/logout', { headers: { Origin: origin } })).status()
  ).toBe(204);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(page).toHaveURL(/\/login/);
  await expect(page.locator('[data-issue-key]')).toHaveCount(0);
});

test('private projects stay hidden even from ungranted administrators', async ({ page }) => {
  await loginAPI(page.request, 'owner');
  expect((await page.request.get('/api/v1/projects/WR')).status()).toBe(404);
  expect((await page.request.get('/api/v1/projects/WR/issues/11')).status()).toBe(404);
  await page.goto('/p/WR');
  await expect(page.getByText(/Project not found|don’t have access/).first()).toBeVisible();
  await expect(page.getByText('Warung POS')).toHaveCount(0);
});

test('incorrect credentials stay generic and external return destinations are discarded', async ({
  page
}) => {
  const credentials = testCredentials('viewer');
  await page.goto('/login?next=' + encodeURIComponent('//invalid.test/'));
  await page.getByLabel('Email', { exact: true }).fill(credentials.email);
  await page.getByLabel('Password', { exact: true }).fill('incorrect-synthetic-passphrase');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText(/Email or password is incorrect/);
  await loginUI(page, 'viewer');
  await expect(page).toHaveURL((url) => url.origin === origin && url.pathname === '/');
  await expect(card(page, 'WR-11')).toBeVisible();
});

async function moveFromPanel(page: Page, destination: string) {
  await page
    .getByRole('combobox', { name: 'Move to', exact: true })
    .selectOption({ label: destination });
  await page.getByRole('button', { name: 'Move issue', exact: true }).click();
}

async function delayedFailure(page: Page, first: Issue) {
  const path = '/api/v1/issues/' + first.id + '/move';
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const retryKeys: string[] = [];
  await page.route('**' + path, async (route) => {
    retryKeys.push(route.request().headers()['idempotency-key']);
    if (retryKeys.length > 1) return route.continue();
    await gate;
    await route.fulfill({
      status: 503,
      json: { code: 'unavailable', message: 'Please try again.' }
    });
  });
  const posted = page.waitForRequest((req) => req.url().endsWith(path));
  const failed = page.waitForResponse((res) => res.url().endsWith(path) && res.status() === 503);
  return { release, posted, failed, retryKeys };
}

signedIn(
  'a direct issue retains a pending failure and retry after closing to Board',
  async ({ page }) => {
    const { project, cards } = await projectWithCards(page.request);
    const first = cards[0];
    const { release, posted, failed, retryKeys } = await delayedFailure(page, first);
    await page.goto('/issue/' + first.key);
    try {
      await moveFromPanel(page, 'In progress');
      await posted;
      await page.keyboard.press('Escape');
      await expect(page).toHaveURL((url) => url.pathname === '/p/' + project.key + '/board');
      await expect(card(page, first.key)).toBeVisible();
    } finally {
      release();
    }
    await failed;
    const alert = page.getByRole('alert').filter({ hasText: first.key });
    await expect(alert).toBeVisible();
    await expect(card(column(page, 'To do'), first.key)).toBeVisible();
    const saved = page.waitForResponse(
      (res) => res.url().endsWith('/move') && res.status() === 200
    );
    await alert.getByRole('button', { name: 'Retry', exact: true }).click();
    await saved;
    await expect(card(column(page, 'In progress'), first.key)).toBeVisible();
    expect(retryKeys).toHaveLength(2);
    expect(retryKeys[0]).toBeTruthy();
    expect(retryKeys[1]).toBe(retryKeys[0]);
  }
);

signedIn(
  'a delayed failure survives a successful move from a different panel',
  async ({ page }) => {
    const { project, cards, columns } = await projectWithCards(page.request);
    const [first, second] = cards;
    const { release, posted, failed, retryKeys } = await delayedFailure(page, first);
    await page.goto('/p/' + project.key + '/board');
    await card(page, first.key).click();
    const dialog = page.getByRole('dialog');
    try {
      await page.getByRole('button', { name: 'More fields', exact: true }).click();
      await moveFromPanel(page, 'In progress');
      await posted;
      await page.keyboard.press('Escape');
      await expect(dialog).not.toBeVisible();
      await card(page, second.key).click();
      await expect(dialog).toContainText(second.title);
    } finally {
      release();
    }
    await failed;
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await expect(dialog.getByRole('combobox', { name: 'Move to', exact: true })).toBeEnabled();
    await expect(dialog.getByRole('button', { name: 'Retry', exact: true })).toHaveCount(0);
    await expect(dialog).not.toContainText('Please try again.');
    const other = page.waitForResponse((res) => res.url().endsWith('/' + second.id + '/move'));
    await moveFromPanel(page, 'In review');
    expect((await other).status()).toBe(200);
    await expect(dialog.getByRole('combobox', { name: 'Move to', exact: true })).toBeEnabled();
    await page.keyboard.press('Escape');
    const alert = page.getByRole('alert').filter({ hasText: first.key });
    await expect(alert).toBeVisible();
    await alert.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(card(column(page, 'In progress'), first.key)).toBeVisible();
    await expect
      .poll(
        async () =>
          (await snapshot(page.request, project)).cards.find((item) => item.id === first.id)
            ?.positionVersion
      )
      .toBe(2);
    expect(retryKeys).toHaveLength(2);
    expect(retryKeys[0]).toBeTruthy();
    expect(retryKeys[1]).toEqual(retryKeys[0]);
    expect(
      (await snapshot(page.request, project)).cards.find((item) => item.id === second.id)
    ).toMatchObject({ columnId: columns[2].id, positionVersion: 2 });
  }
);

signedIn(
  'a saved move survives an unsuccessful refresh, including the next version',
  async ({ page }) => {
    const { project, cards, columns } = await projectWithCards(page.request);
    const issue = cards[0];
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/p/' + project.key + '/board');
    await card(page, issue.key).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText(issue.title);
    const path = '/api/v1/boards/' + project.defaultBoardId + '/cards';
    await page.route(
      '**' + path,
      (route) =>
        route.fulfill({
          status: 503,
          json: { code: 'unavailable', message: 'Not available yet.' }
        }),
      { times: 1 }
    );
    const moved = page.waitForResponse((res) => res.url().endsWith('/move'));
    const refresh = page.waitForResponse((res) => res.url().endsWith(path) && res.status() === 503);
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await moveFromPanel(page, 'In progress');
    expect((await moved).status()).toBe(200);
    await refresh;
    const select = dialog.getByRole('combobox', { name: 'Move to', exact: true });
    await expect(select).toBeEnabled();
    await expect(dialog.getByRole('alert').filter({ hasText: /refresh/i })).toBeVisible();
    await expect(dialog).not.toContainText('Could not move');
    await page.keyboard.press('Escape');
    await expect(card(column(page, 'In progress'), issue.key)).toBeVisible();
    await card(page, issue.key).click();
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await expect(select).toHaveValue(columns[1].id);
    const next = page.waitForResponse((res) => res.url().endsWith('/move'));
    await moveFromPanel(page, 'In review');
    const response = await next;
    expect(response.request().postDataJSON().expectedPositionVersion).toBe(2);
    expect(response.status()).toBe(200);
    await expect(select).toBeEnabled();
    await page.keyboard.press('Escape');
    await page.reload();
    await expect(card(column(page, 'In review'), issue.key)).toBeVisible();
  }
);

signedIn(
  'a panel URL from home still opens its own project after switching projects',
  async ({ page }) => {
    const { project, cards } = await projectWithCards(page.request);
    await page.goto('/p/' + project.key + '/board');
    await expect(card(page, cards[0].key)).toBeVisible();
    await page.goto('/');
    await card(page, cards[0].key).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText(cards[0].title);
    const link = page.url();
    await page.goto('/p/WR/board');
    await expect(card(page, 'WR-11')).toBeVisible();
    await page.goto('/');
    await expect(card(page, 'WR-11')).toBeVisible();
    await page.goto(link);
    await expect(dialog).toContainText(cards[0].key);
    await expect(dialog).toContainText(cards[0].title);
    await page.keyboard.press('Escape');
    await expect(card(page, cards[1].key)).toBeVisible();
  }
);

signedIn(
  'finishing a My work card restores keyboard focus to the remaining board',
  async ({ page }) => {
    const { project, cards } = await projectWithCards(page.request, true);
    await page.goto('/p/' + project.key + '/board?assignee=me&status=open&sprint=all');
    await card(page, cards[0].key).focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog');
    const moved = page.waitForResponse((res) => res.url().endsWith('/move'));
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await moveFromPanel(page, 'Done');
    expect((await moved).status()).toBe(200);
    await expect(dialog.getByRole('combobox', { name: 'Move to', exact: true })).toBeEnabled();
    await page.keyboard.press('Escape');
    await expect(card(page, cards[0].key)).toHaveCount(0);
    await expect(page.locator('[data-issue-key]:focus, #tab-board:focus')).toHaveCount(1);
    await expect(page.getByRole('link', { name: /My work\s*2/ })).toBeVisible();
  }
);

signedIn(
  'a successful move cannot replace an equal-numbered issue in another project',
  async ({ page }) => {
    const a = await projectWithCards(page.request, false, 'Origin · ');
    const b = await projectWithCards(page.request, false, 'Destination · ');
    const [first] = a.cards;
    const [other] = b.cards;
    expect(first.number).toEqual(other.number);
    expect(first.title).not.toBe(other.title);
    const path = '/api/v1/issues/' + first.id + '/move';
    await page.goto('/p/' + a.project.key + '/board');
    await card(page, first.key).click();
    const dialog = page.getByRole('dialog');
    let release!: () => void;
    let hasSaved!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const saved = new Promise<void>((resolve) => {
      hasSaved = resolve;
    });
    await page.route(
      '**' + path,
      async (route) => {
        const response = await route.fetch();
        expect(response.status()).toBe(200);
        hasSaved();
        await gate;
        await route.fulfill({ response });
      },
      { times: 1 }
    );
    const moved = page.waitForResponse((r) => r.url().endsWith(path));
    try {
      await page.getByRole('button', { name: 'More fields', exact: true }).click();
      await moveFromPanel(page, 'In progress');
      await saved;
      await page.keyboard.press('Escape');
      await expect(dialog).not.toBeVisible();
      await page
        .getByRole('complementary', { name: 'Sidebar' })
        .getByRole('link', { name: new RegExp(b.project.key) })
        .click();
      await expect(card(page, other.key)).toBeVisible();
    } finally {
      release();
    }
    await moved;
    await card(page, other.key).click();
    await expect(dialog).toContainText(other.title);
    await expect(dialog).not.toContainText(first.title);
    await page.getByRole('button', { name: 'More fields', exact: true }).click();
    await expect(dialog.getByRole('combobox', { name: 'Move to', exact: true })).toHaveValue(
      b.columns[0].id
    );
    const next = page.waitForResponse((r) => r.url().endsWith('/move'));
    await moveFromPanel(page, 'In review');
    const response = await next;
    expect(response.url()).toContain('/issues/' + other.id + '/move');
    expect(response.status()).toBe(200);
    const originCard = (await snapshot(page.request, a.project)).cards.find(
      (c) => c.id === first.id
    );
    const destinationCard = (await snapshot(page.request, b.project)).cards.find(
      (c) => c.id === other.id
    );
    expect(originCard).toMatchObject({ columnId: a.columns[1].id, positionVersion: 2 });
    expect(destinationCard).toMatchObject({ columnId: b.columns[2].id, positionVersion: 2 });
  }
);

for (const slower of ['options', 'cards'] as const) {
  signedIn('project opens when ' + slower + ' finishes last', async ({ page }) => {
    const { project, cards } = await projectWithCards(page.request);
    const optionsPath = '/api/v1/projects/' + project.key + '/issue-options';
    const cardsPath = '/api/v1/boards/' + project.defaultBoardId + '/cards';
    const leading = slower === 'options' ? cardsPath : optionsPath;
    const trailing = slower === 'options' ? optionsPath : cardsPath;
    const first = page.waitForResponse((res) => res.url().endsWith(leading));
    await page.route(
      '**' + trailing,
      async (route) => {
        const response = await first;
        await response.finished();
        // Give the leading result an entire paint before the other request resolves.
        await page.evaluate(
          () =>
            new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r())))
        );
        await route.continue();
      },
      { times: 1 }
    );
    await page.goto('/p/' + project.key + '/board');
    await expect(card(page, cards[0].key)).toBeVisible();
  });
}
