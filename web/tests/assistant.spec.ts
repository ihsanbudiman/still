import { randomUUID } from 'node:crypto';
import {
  test,
  expect,
  enableAssistant,
  pushFakeAI,
  fakeRequests,
  assistantDialog,
  composer,
  sendAssistant,
  conversationText,
  collectConsoleErrors
} from './assistant-fixtures';
import { loginAPI } from './fixtures';
import { newProject, read, write, body } from './issue-fixtures';
import type { DocSummary, Issue, IssueOptions } from '../src/lib/api/client';

test.beforeEach(async () => {
  test.setTimeout(60_000);
});

const chip = (page: Parameters<typeof assistantDialog>[0]) =>
  assistantDialog(page).locator('[title^="Context: "]');

test('assistant opens from sidebar, shortcut, command palette, an issue and a doc', async ({
  page
}) => {
  await enableAssistant(page.request);
  const p = await newProject(page.request);
  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );

  const sidebar = page.getByRole('complementary', { name: 'Sidebar' });
  await sidebar.getByRole('button', { name: 'Assistant', exact: true }).click();
  let dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toBeHidden();

  await page.keyboard.press('a');
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();

  await page.keyboard.press('Control+k');
  const search = page.getByRole('dialog', { name: 'Search', exact: true });
  await expect(search).toBeVisible();
  await page.keyboard.type('Ask assistant');
  await expect(search.getByRole('option', { name: 'Ask assistant', exact: true })).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(search).toBeHidden();
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toBeHidden();

  const issue = await p.create('Entry point issue');
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  const issuePanel = page.locator('[data-issue-panel]');
  await expect(issuePanel).toContainText(issue.title);
  await issuePanel.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Back to issue ' + issue.key })).toBeVisible();
  await expect(chip(page)).toHaveAttribute('title', `Context: ${issue.key} ${issue.title}`);
  await dialog.getByRole('link', { name: 'Back to issue ' + issue.key }).click();
  await expect(dialog).toBeHidden();
  await expect(issuePanel).toContainText(issue.title);

  const doc = await write<DocSummary>(
    page.request,
    'POST',
    '/projects/' + p.key + '/docs',
    { title: 'Entry doc', body: body('Read me'), parentId: null },
    201
  );
  await page.goto('/docs/' + doc.id);
  await expect(page.getByRole('heading', { name: 'Entry doc', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await expect(chip(page)).toHaveAttribute('title', 'Context: Entry doc');
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toBeHidden();
});

test('context follows the page and can be removed', async ({ page }) => {
  await enableAssistant(page.request);
  const p = await newProject(page.request);
  const issue = await p.create('Context issue');
  const doc = await write<DocSummary>(
    page.request,
    'POST',
    '/projects/' + p.key + '/docs',
    { title: 'Context doc', body: body('Doc body'), parentId: null },
    201
  );
  const projectLabel = 'Zinc ' + p.key;

  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await expect(chip(page)).toHaveAttribute('title', 'Context: ' + projectLabel);
  await dialog.getByRole('button', { name: 'Remove context', exact: true }).click();
  await expect(chip(page)).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  await expect(page.locator('[data-issue-panel]')).toContainText(issue.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  await expect(dialog).toBeVisible();
  const issueLabel = `${issue.key} ${issue.title}`;
  await expect(chip(page)).toHaveAttribute('title', 'Context: ' + issueLabel);
  await pushFakeAI(page.request, [{ text: ['Issue context answer.'] }]);
  await sendAssistant(page, 'What is this?');
  await expect(dialog).toContainText('Issue context answer.');
  let requests = await fakeRequests(page.request);
  let system = String(requests.at(-1)?.body.system ?? '');
  expect(system).toContain(issue.key);
  expect(system).toContain(issue.title);

  await dialog.getByRole('button', { name: 'Remove context', exact: true }).click();
  await expect(chip(page)).toHaveCount(0);
  await dialog.getByRole('button', { name: 'New conversation', exact: true }).click();
  await pushFakeAI(page.request, [{ text: ['No context answer.'] }]);
  await sendAssistant(page, 'No context');
  await expect(dialog).toContainText('No context answer.');
  requests = await fakeRequests(page.request);
  system = String(requests.at(-1)?.body.system ?? '');
  expect(system).not.toContain('Current context:');
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  await page.goto('/docs/' + doc.id);
  await expect(page.getByRole('heading', { name: 'Context doc', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  await expect(dialog).toBeVisible();
  await expect(chip(page)).toHaveAttribute('title', 'Context: Context doc');
  await pushFakeAI(page.request, [{ text: ['Doc context answer.'] }]);
  await sendAssistant(page, 'Summarize');
  await expect(dialog).toContainText('Doc context answer.');
  requests = await fakeRequests(page.request);
  system = String(requests.at(-1)?.body.system ?? '');
  expect(system).toContain('Context doc');
});

test('streamed answer shows a tool step and its link navigates in the app', async ({ page }) => {
  const p = await newProject(page.request);
  const first = await p.create('Tool answer issue');
  const second = await p.create('Linked issue');
  await enableAssistant(page.request, [
    { calls: [{ id: 'read-1', name: 'get_issue', arguments: { issue: first.key } }] },
    { text: [`Read it. See [${second.key}](/issue/${second.key}).`] }
  ]);
  await page.goto('/p/' + p.key + '/board?issue=' + first.key);
  await expect(page.locator('[data-issue-panel]')).toContainText(first.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'What is this issue?');
  await expect(dialog).toContainText('Read it.');
  await expect(dialog).toContainText('Get an issue');
  const link = dialog.getByRole('link', { name: second.key, exact: true });
  await expect(link).toBeVisible();
  await link.click();
  await expect(page).toHaveURL(new RegExp('/issue/' + second.key + '$'));
  await expect(page.getByRole('article', { name: 'Issue' })).toContainText(second.title);
});

test('Stop keeps the partial answer', async ({ page }) => {
  await enableAssistant(page.request, [
    { delayMs: 400, text: ['Partial start ', 'more text ', 'later words ', 'final words'] }
  ]);
  await page.goto('/p/WR/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Write slowly');
  await expect(dialog).toContainText('Partial start');
  await dialog.getByRole('button', { name: 'Stop', exact: true }).click();
  await expect(dialog.getByRole('button', { name: 'Stop', exact: true })).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Send', exact: true })).toBeVisible();
  await expect(dialog).toContainText('Partial start');
  await expect
    .poll(async () => {
      const listResponse = await page.request.get('/api/v1/assistant/conversations?limit=5');
      const list = await listResponse.json();
      const item = list.items.find((entry: { title: string }) => entry.title === 'Write slowly');
      if (!item) return '';
      const conversation = await page.request.get('/api/v1/assistant/conversations/' + item.id);
      const data = await conversation.json();
      const last = data.messages.at(-1);
      return last?.role === 'assistant' ? last.text : '';
    })
    .toContain('Partial start');
});

test('a provider error offers Retry and continues without resending', async ({ page }) => {
  await enableAssistant(page.request, [{ status: 500 }, { text: ['Recovered answer.'] }]);
  await page.goto('/p/WR/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Please answer');
  await expect(dialog.getByRole('alert')).toContainText(
    'The AI provider is unavailable. Try again shortly.'
  );
  await dialog.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(dialog).toContainText('Recovered answer.');
  await expect(dialog.getByText('Please answer', { exact: true })).toHaveCount(1);
});

test('history opens and deletes a conversation', async ({ page }) => {
  await enableAssistant(page.request, [{ text: ['History answer.'] }]);
  await page.goto('/p/WR/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  const question = 'History question ' + randomUUID().slice(0, 8);
  await sendAssistant(page, question);
  await expect(dialog).toContainText('History answer.');
  await dialog.getByRole('button', { name: 'History', exact: true }).click();
  const history = dialog.getByRole('region', { name: 'Conversation history', exact: true });
  await expect(history).toBeVisible();
  const listResponse = await page.request.get('/api/v1/assistant/conversations?limit=5');
  const list = await listResponse.json();
  const item = list.items.find((entry: { title: string }) => entry.title === question);
  expect(item).toBeTruthy();
  const remove = history.getByRole('button', {
    name: 'Delete conversation ' + question,
    exact: true
  });
  await expect(remove).toBeVisible();
  await remove.click();
  const confirm = history.getByRole('group', {
    name: 'Delete conversation ' + question,
    exact: true
  });
  await expect(confirm).toBeVisible();
  await expect(confirm.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await confirm.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(
    history.getByRole('button', { name: 'Delete conversation ' + question, exact: true })
  ).toHaveCount(0);
  await expect(history).not.toContainText(question);
  expect((await page.request.get('/api/v1/assistant/conversations/' + item.id)).status()).toBe(404);
});

test('reload restores a conversation with several tool steps exactly as shown', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Reload issue');
  await enableAssistant(page.request, [
    {
      calls: [
        { id: 'step-1', name: 'get_issue', arguments: { issue: issue.key } },
        {
          id: 'step-2',
          name: 'get_issue_activity',
          arguments: { kind: 'comments', issue: issue.key }
        }
      ]
    },
    {
      calls: [
        {
          id: 'step-3',
          name: 'get_issue_activity',
          arguments: { kind: 'worklogs', issue: issue.key }
        }
      ]
    },
    { text: ['Final multi-step answer.'] }
  ]);
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  await expect(page.locator('[data-issue-panel]')).toContainText(issue.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Check all steps');
  await expect(dialog).toContainText('Final multi-step answer.');
  const before = await conversationText(page);
  await page.reload();
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('Final multi-step answer.');
  const after = await conversationText(page);
  expect(after).toBe(before);
});

test('reload keeps the issue behind the assistant and Back returns to it', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Behind issue');
  await enableAssistant(page.request, [{ text: ['Remembered answer.'] }]);
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  const issuePanel = page.locator('[data-issue-panel]');
  await expect(issuePanel).toContainText(issue.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Remember this');
  await expect(dialog).toContainText('Remembered answer.');
  await expect(
    dialog.getByRole('link', { name: 'Back to issue ' + issue.key, exact: true })
  ).toBeVisible();
  await page.reload();
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('Remembered answer.');
  await expect(
    dialog.getByRole('link', { name: 'Back to issue ' + issue.key, exact: true })
  ).toBeVisible();
  await expect(issuePanel).not.toBeVisible();
  await dialog.getByRole('link', { name: 'Back to issue ' + issue.key, exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(issuePanel).toContainText(issue.title);
});

test('approving a proposed edit saves only after approval and updates the issue behind', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Before approval');
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'edit-1',
          name: 'update_issue',
          arguments: {
            issue: issue.key,
            changes: [{ field: 'title', expected: 'Before approval', value: 'After approval' }]
          }
        }
      ]
    },
    { text: ['The edit was saved.'] }
  ]);
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  const issuePanel = page.locator('[data-issue-panel]');
  await expect(issuePanel).toContainText(issue.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Rename it');
  const card = dialog.getByRole('article', {
    name: 'Proposed action: Edit an issue',
    exact: true
  });
  await expect(card).toBeVisible();
  await expect(card).toContainText('Before approval');
  await expect(card).toContainText('After approval');
  expect((await p.get(1)).title).toBe('Before approval');
  await card.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(card).toContainText('Done');
  await expect.poll(async () => (await p.get(1)).title).toBe('After approval');
  await expect(dialog).toContainText('The edit was saved.');
  await dialog.getByRole('link', { name: 'Back to issue ' + issue.key, exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(issuePanel).toContainText('After approval');
});

test('rejecting a proposed change leaves the data unchanged', async ({ page }) => {
  const p = await newProject(page.request);
  const title = 'Rejected issue ' + randomUUID().slice(0, 8);
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'create-reject',
          name: 'create_issue',
          arguments: { project: p.key, title, columnId: p.options.columns[0].id }
        }
      ]
    },
    { text: ['Not created.'] }
  ]);
  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Create it');
  const card = dialog.getByRole('article', {
    name: 'Proposed action: Create or copy an issue',
    exact: true
  });
  await expect(card).toContainText(title);
  await card.getByRole('button', { name: 'Reject', exact: true }).click();
  await expect(card).toContainText('Rejected');
  await expect(dialog).toContainText('Not created.');
  const hits = await (
    await page.request.get('/api/v1/search?q=' + encodeURIComponent(title))
  ).json();
  expect(Array.isArray(hits) ? hits.length : 0).toBe(0);
});

test('a high-risk delete needs the second step with Cancel focused and Enter never approves', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Delete target');
  await enableAssistant(page.request, [
    { calls: [{ id: 'delete-1', name: 'delete_issue', arguments: { issueId: issue.id } }] },
    { text: ['Deleted.'] }
  ]);
  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Delete this issue');
  const card = dialog.getByRole('article', {
    name: 'Proposed action: Delete an issue',
    exact: true
  });
  await expect(card).toBeVisible();
  await expect(card).toContainText('Needs confirmation');
  await expect(card.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();

  const input = composer(page);
  await input.fill('Do not approve');
  await input.press('Enter');
  await expect(card.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();
  await expect(input).toHaveValue('Do not approve');
  expect((await page.request.get('/api/v1' + p.route + '/issues/' + issue.number)).status()).toBe(
    200
  );
  await input.fill('');

  await card.getByRole('button', { name: 'Approve', exact: true }).click();
  const confirm = card.getByRole('group', {
    name: 'Confirm high impact action',
    exact: true
  });
  await expect(confirm).toBeVisible();
  await expect(confirm).toContainText('Delete ' + issue.key + '?');
  await expect(confirm.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await confirm.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(confirm).toHaveCount(0);
  await expect(card.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();
  await card.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(confirm).toBeVisible();
  await confirm.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(card).toContainText('Done');
  await expect
    .poll(async () =>
      (await page.request.get('/api/v1' + p.route + '/issues/' + issue.number)).status()
    )
    .toBe(404);
  await expect(dialog).toContainText('Deleted.');
});

test('two proposed actions are decided one by one and then the model continues', async ({
  page
}) => {
  const p = await newProject(page.request);
  const firstTitle = 'First proposed action ' + randomUUID().slice(0, 6);
  const secondTitle = 'Second proposed action ' + randomUUID().slice(0, 6);
  const columnId = p.options.columns[0].id;
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'create-a',
          name: 'create_issue',
          arguments: { project: p.key, title: firstTitle, columnId }
        },
        {
          id: 'create-b',
          name: 'create_issue',
          arguments: { project: p.key, title: secondTitle, columnId }
        }
      ]
    },
    { text: ['Both actions handled.'] }
  ]);
  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('a');
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Create both');
  const articles = dialog.getByRole('article', {
    name: 'Proposed action: Create or copy an issue',
    exact: true
  });
  const first = articles.filter({ hasText: firstTitle });
  const second = articles.filter({ hasText: secondTitle });
  await expect(first).toBeVisible();
  await expect(second).toBeVisible();
  const searchCount = async (title: string) => {
    const response = await page.request.get('/api/v1/search?q=' + encodeURIComponent(title));
    const hits = await response.json();
    return Array.isArray(hits) ? hits.length : 0;
  };
  await first.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(first).toContainText('Done');
  await expect(second.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();
  await expect.poll(() => searchCount(firstTitle)).toBe(1);
  expect(await searchCount(secondTitle)).toBe(0);
  await second.getByRole('button', { name: 'Reject', exact: true }).click();
  await expect(second).toContainText('Rejected');
  await expect(dialog).toContainText('Both actions handled.');
  expect(await searchCount(secondTitle)).toBe(0);
  const requests = await fakeRequests(page.request);
  const last = String(requests.at(-1)?.rawBody ?? '');
  expect(last).toContain('The change was saved.');
  expect(last).toContain('The user rejected this change.');
});

test('a stale proposed edit fails with a clear message', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Original title');
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'stale-edit',
          name: 'update_issue',
          arguments: {
            issue: issue.key,
            changes: [{ field: 'title', expected: 'Original title', value: 'Assistant title' }]
          }
        }
      ]
    },
    { text: ['I will read it again.'] }
  ]);
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  await expect(page.locator('[data-issue-panel]')).toContainText(issue.title);
  await page.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await sendAssistant(page, 'Rename to assistant title');
  const card = dialog.getByRole('article', {
    name: 'Proposed action: Edit an issue',
    exact: true
  });
  await expect(card).toContainText('Assistant title');
  await write<Issue>(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'title', expected: 'Original title', value: 'Concurrent title' }]
  });
  await card.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(card).toContainText('Failed');
  await expect(card).toContainText('Read the latest state again and propose a new change.');
  await expect.poll(async () => (await p.get(1)).title).toBe('Concurrent title');
  await expect(dialog).toContainText('I will read it again.');
});

test('an unsaved issue draft survives opening and closing the assistant', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Draft issue');
  await enableAssistant(page.request);
  await page.goto('/p/' + p.key + '/board?issue=' + issue.key);
  const panel = page.locator('[data-issue-panel]');
  await expect(panel).toContainText(issue.title);
  await panel.getByRole('button', { name: 'Edit description', exact: true }).click();
  const editor = panel.getByRole('textbox', { name: 'Description', exact: true });
  await expect(editor).toHaveText('');
  await editor.focus();
  await page.keyboard.insertText('Unsaved description draft');
  await expect(editor).toHaveText('Unsaved description draft');
  await panel.getByRole('button', { name: 'Ask assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await dialog.getByRole('link', { name: 'Back to issue ' + issue.key, exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(panel.getByRole('textbox', { name: 'Description', exact: true })).toContainText(
    'Unsaved description draft'
  );
  expect((await p.get(1)).description).toBe('');
});

test("another user cannot open or decide someone else's conversation", async ({
  page,
  browser
}) => {
  const options = await read<IssueOptions>(page.request, '/projects/WR/issue-options');
  const title = 'Private action ' + randomUUID().slice(0, 8);
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'private-action',
          name: 'create_issue',
          arguments: { project: 'WR', title, columnId: options.columns[0].id }
        }
      ]
    }
  ]);
  const memberContext = await browser.newContext({
    baseURL: process.env.STILL_TEST_URL,
    storageState: { cookies: [], origins: [] },
    reducedMotion: 'reduce'
  });
  const member = await memberContext.newPage();
  const memberErrors = collectConsoleErrors(member);
  const otherContext = await browser.newContext({
    baseURL: process.env.STILL_TEST_URL,
    storageState: { cookies: [], origins: [] },
    reducedMotion: 'reduce'
  });
  const other = await otherContext.newPage();
  try {
    await loginAPI(member.request, 'member');
    await member.goto('/p/WR/board');
    await expect(member.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
    await member
      .getByRole('complementary', { name: 'Sidebar' })
      .getByRole('button', { name: 'Assistant', exact: true })
      .click();
    const dialog = assistantDialog(member);
    await expect(dialog).toBeVisible();
    await sendAssistant(member, 'Propose a private change');
    const card = dialog.getByRole('article', {
      name: 'Proposed action: Create or copy an issue',
      exact: true
    });
    await expect(card).toContainText(title);
    const list = await (await member.request.get('/api/v1/assistant/conversations?limit=5')).json();
    const item = list.items.find(
      (entry: { title: string }) => entry.title === 'Propose a private change'
    );
    expect(item).toBeTruthy();
    const conv = await (
      await member.request.get('/api/v1/assistant/conversations/' + item.id)
    ).json();
    const actionId = conv.actions[0].id;
    const origin = process.env.STILL_TEST_URL!;

    expect((await page.request.get('/api/v1/assistant/conversations/' + item.id)).status()).toBe(
      404
    );
    expect(
      (
        await page.request.post('/api/v1/assistant/actions/' + actionId + '/decision', {
          headers: { Origin: origin },
          data: { decision: 'approve' }
        })
      ).status()
    ).toBe(404);
    expect(
      (
        await page.request.fetch('/api/v1/assistant/conversations/' + item.id, {
          method: 'DELETE',
          headers: { Origin: origin, 'Idempotency-Key': 'delete-other-' + actionId },
          data: {}
        })
      ).status()
    ).toBe(404);

    await loginAPI(other.request, 'other');
    expect((await other.request.get('/api/v1/assistant/conversations/' + item.id)).status()).toBe(
      404
    );
    expect(
      (
        await other.request.post('/api/v1/assistant/actions/' + actionId + '/decision', {
          headers: { Origin: origin },
          data: { decision: 'approve' }
        })
      ).status()
    ).toBe(404);

    const owner = await member.request.get('/api/v1/assistant/conversations/' + item.id);
    expect(owner.status()).toBe(200);
    expect((await owner.json()).actions[0].status).toBe('pending');
    expect(
      (
        await member.request.post('/api/v1/assistant/actions/' + actionId + '/decision', {
          headers: { Origin: origin },
          data: { decision: 'reject' }
        })
      ).status()
    ).toBe(200);
    const hits = await (
      await page.request.get('/api/v1/search?q=' + encodeURIComponent(title))
    ).json();
    expect(Array.isArray(hits) ? hits.length : 0).toBe(0);
    expect(memberErrors).toEqual([]);
  } finally {
    await memberContext.close();
    await otherContext.close();
  }
});

test('at 390px the assistant opens, chats, approves, closes and does not scroll sideways', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Phone issue');
  await enableAssistant(page.request, [
    {
      calls: [
        {
          id: 'phone-edit',
          name: 'update_issue',
          arguments: {
            issue: issue.key,
            changes: [{ field: 'title', expected: 'Phone issue', value: 'Phone title saved' }]
          }
        }
      ]
    },
    { text: ['Phone edit done.'] }
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/p/' + p.key + '/board');
  await expect(page.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.getByRole('button', { name: 'Toggle sidebar', exact: true }).click();
  const navigation = page.getByRole('dialog', { name: 'Navigation', exact: true });
  await expect(navigation).toBeVisible();
  await navigation.getByRole('button', { name: 'Assistant', exact: true }).click();
  const dialog = assistantDialog(page);
  await expect(dialog).toBeVisible();
  await expect(navigation).toBeHidden();
  const noSideScroll = async () => {
    const size = await page.evaluate(() => ({
      width: document.documentElement.scrollWidth,
      client: document.documentElement.clientWidth
    }));
    expect(size.width).toBeLessThanOrEqual(size.client);
  };
  await noSideScroll();
  await sendAssistant(page, 'Rename from phone');
  const card = dialog.getByRole('article', {
    name: 'Proposed action: Edit an issue',
    exact: true
  });
  await expect(card).toContainText('Phone title saved');
  await card.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(card).toContainText('Done');
  await expect(dialog).toContainText('Phone edit done.');
  await noSideScroll();
  await dialog.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(dialog).toBeHidden();
  await noSideScroll();
  await expect.poll(async () => (await p.get(1)).title).toBe('Phone title saved');
});
