import {
  test,
  expect,
  sharedProject,
  createPage,
  textbox,
  link,
  loseFirstReceipt
} from './collaboration-fixtures';
import { read, newProject } from './issue-fixtures';
import { button, card, choose, combo, dateControl, pickDate } from './board-fixtures';
import { auditReport } from './reports-fixtures';
import type { CommentPage, WorklogPage } from '../src/lib/api/client';

test('A mention reaches a watcher once, opens the exact thread and stays on its issue', async ({
  page,
  viewer
}, info) => {
  const p = await sharedProject(page, viewer);
  const first = await p.create('Review the floor plan');
  const second = await p.create('Unrelated task');
  const path = '/issue/' + first.key;
  await viewer.goto(path);
  await viewer.getByRole('button', { name: /^Watch,/ }).click();
  await expect(viewer.getByRole('button', { name: /^Unwatch,/ })).toBeEnabled();
  await expect(button(viewer, 'Link issue')).toHaveCount(0);
  await page.goto(path);
  await expect(page.getByRole('button', { name: /^Unwatch,/ })).toBeVisible();
  const input = textbox(page, 'Comment');
  await input.fill('Please check with ');
  await input.press('End');
  await button(page, 'Mention someone').click();
  await button(page, p.viewer.name).click();
  await expect(input).toContainText('@' + p.viewer.name);
  const receipt = await loseFirstReceipt(page, '/issues/' + first.id + '/comments');
  await button(page, 'Post comment').click();
  await receipt.committed();
  await button(page, 'Post comment').click();
  const root = page.getByRole('group', { name: 'Comment by ' + p.me.user.name });
  await expect(root).toContainText('@' + p.viewer.name);
  receipt.check();
  const comments = await read<CommentPage>(page.request, '/issues/' + first.id + '/comments');
  expect(comments.total).toBe(1);
  const id = comments.items[0].id;
  await viewer.goto('/p/' + p.key + '/board');
  const inbox = viewer.getByRole('link', { name: /^Inbox \d+ unread$/ });
  await expect(inbox).toBeVisible();
  await inbox.click();
  const list = viewer.getByRole('list', { name: 'Notifications' });
  const notification = list.getByRole('listitem').filter({ hasText: first.key });
  await expect(notification).toHaveCount(1);
  await expect(notification).toContainText('mentioned you');
  await button(notification, 'Mark as read').click();
  await button(notification, 'Mark as unread').click();
  await button(viewer, 'Unread').click();
  await expect(notification).toHaveCount(1);
  await button(notification, 'Dismiss').click();
  await expect(notification).toHaveCount(0);
  await button(viewer, 'Undo').click();
  await expect(notification).toHaveCount(1);
  await viewer.setViewportSize({ width: 390, height: 850 });
  await auditReport(viewer, info, 'inbox', 390);
  await notification.getByRole('link').click();
  await expect(viewer).toHaveURL(new RegExp('/issue/' + first.key + '\\?comment=' + id));
  const thread = viewer.locator('#comment-' + id);
  await expect(thread).toBeFocused();
  await expect(button(thread, 'Delete comment')).toHaveCount(0);
  await button(thread, 'Add reaction').click();
  await button(thread, '👍').click();
  await expect(thread.getByRole('button', { name: /👍\s*1/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  );
  await button(thread, 'Reply').click();
  await textbox(viewer, 'Reply').fill('Reviewed on mobile');
  await button(viewer, 'Post reply').click();
  await expect(viewer.getByText('Reviewed on mobile', { exact: true })).toBeVisible();
  await button(viewer, 'Close').click();
  await expect(viewer).toHaveURL('/p/' + p.key + '/board');
  await card(viewer, second.key).click();
  await expect(textbox(viewer, 'Comment')).toBeEditable();
  await expect(viewer.getByText('Reviewed on mobile', { exact: true })).toHaveCount(0);
  expect(new URL(viewer.url()).searchParams.has('comment')).toBe(false);
  await page.reload();
  await button(page, 'Show 1 reply').click();
  const reply = page.getByRole('group', { name: 'Reply by ' + p.viewer.name });
  await expect(reply).toContainText('Reviewed on mobile');
  await button(root, 'Delete comment').click();
  await button(root, 'Confirm delete').click();
  await expect(page.getByText('Comment deleted.', { exact: true })).toBeVisible();
  await expect(reply).toContainText('Reviewed on mobile');
  await button(reply, 'Delete comment').click();
  await button(reply, 'Confirm delete').click();
  await expect(page.getByText('Comment deleted.', { exact: true })).toHaveCount(0);
});

test('A lost worklog response is retryable without double counting, with an independent estimate', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const issue = await p.create('Estimate a layout', { points: 3 });
  const resource = '/issues/' + issue.id + '/worklogs';
  const path = '/issue/' + issue.key;
  await page.goto(path);
  await page.getByRole('tab', { name: 'Time', exact: true }).click();
  await button(page, 'Edit estimate').click();
  await textbox(page, 'Estimate').fill('1d');
  await button(page, 'Save estimate').click();
  await button(page, 'Log time').click();
  await textbox(page, 'Duration').fill('0.001');
  await expect(button(page, 'Save time')).toBeDisabled();
  await textbox(page, 'Duration').fill('2h 30m');
  await pickDate(dateControl(page, 'Date'), '2026-10-07');
  await textbox(page, 'Note').fill('Reviewed the layout');
  const receipt = await loseFirstReceipt(page, resource);
  await button(page, 'Save time').click();
  await receipt.committed();
  await button(page, 'Save time').click();
  await expect(page.getByText('Reviewed the layout', { exact: true })).toBeVisible();
  receipt.check();
  const data = await read<WorklogPage>(viewer.request, resource);
  expect(data).toMatchObject({ total: 1, totalMinutes: 150, estimateMinutes: 480 });
  expect(data.items[0].workedOn).toBe('2026-10-07');
  expect((await p.get(1)).points).toBe(3);
  await viewer.goto(path);
  await viewer.getByRole('tab', { name: 'Time', exact: true }).click();
  await expect(viewer.getByText('Reviewed the layout', { exact: true })).toBeVisible();
  for (const name of ['Edit estimate', 'Log time', 'Edit time', 'Delete time'])
    await expect(button(viewer, name)).toHaveCount(0);
  await button(page, 'Edit time').click();
  await textbox(page, 'Duration').fill('15m');
  await button(page, 'Save time').click();
  await expect(page.getByText(/15m logged/)).toBeVisible();
  await button(page, 'Delete time').click();
  await button(page, 'Confirm delete').click();
  await expect(page.getByText(/0m logged/)).toBeVisible();
  expect((await read<WorklogPage>(page.request, resource)).total).toBe(0);
});

test('Directional issue and page links are reversible from either side', async ({ page }) => {
  const p = await newProject(page.request);
  const first = await p.create('Request');
  const second = await p.create('Delivery');
  const doc = await createPage(page, p, 'Pricing decisions', 'Decision log');
  await page.goto('/issue/' + first.key);
  await button(page, 'Link issue').click();
  await choose(combo(page, 'Relationship'), { label: 'Blocks' });
  await textbox(page, 'Search issues').fill(second.key);
  await page.getByRole('button', { name: new RegExp(second.key + '.*Delivery') }).click();
  await button(page, 'Add link').click();
  await expect(button(page, 'Remove link to ' + second.key)).toBeVisible();
  const relation = combo(page, 'Relationship to ' + second.key);
  await choose(relation, { label: 'Causes' });
  await expect(page.getByText('Relationship changed.')).toBeVisible();
  await expect(relation).toHaveText('Causes');
  await page.getByRole('region', { name: 'Issue details' }).screenshot({
    path: test.info().outputPath('relationship.png')
  });
  // A refused change goes back to what is saved.
  await page.route('**/api/v1/issue-links/*', (route) =>
    route.fulfill({
      status: 409,
      json: { code: 'duplicate_link', message: 'These issues already have that relationship.' }
    })
  );
  await choose(relation, { label: 'Relates to' });
  await expect(page.getByRole('alert')).toContainText('already have that relationship');
  await expect(relation).toHaveText('Causes');
  await page.unroute('**/api/v1/issue-links/*');
  await page.reload();
  await choose(relation, { label: 'Blocks' });
  await expect(page.getByText('Relationship changed.')).toBeVisible();
  await expect(relation).toHaveText('Blocks');
  await button(page, 'Link page').click();
  await textbox(page, 'Search pages').fill('Pricing');
  await button(page, doc.title).click();
  await button(page, 'Add link').click();
  await expect(button(page, 'Remove manual link to ' + doc.title)).toBeVisible();
  await link(page, doc.title + ' Linked').click();
  await expect(page).toHaveURL('/docs/' + doc.id);
  await expect(page.getByRole('link', { name: new RegExp(first.key) })).toBeVisible();
  await page.goto('/issue/' + second.key);
  await expect(combo(page, 'Relationship to ' + first.key)).toHaveText('Is blocked by');
  await button(page, 'Remove link to ' + first.key).click();
  await expect(button(page, 'Remove link to ' + first.key)).toHaveCount(0);
  await page.goto('/issue/' + first.key);
  await expect(button(page, 'Remove link to ' + second.key)).toHaveCount(0);
  await button(page, 'Remove manual link to ' + doc.title).click();
  await expect(link(page, doc.title + ' Linked')).toHaveCount(0);
});

test('A denial on an open issue clears sensitive details even if the project recheck is offline', async ({
  page
}) => {
  const p = await newProject(page.request);
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  const issue = await p.create('Private unreleased specification');
  await page.goto('/issue/' + issue.key);
  await expect(page.getByRole('button', { name: /^Unwatch,/ })).toBeVisible();
  await expect(page.getByRole('article', { name: 'Issue', exact: true })).toContainText(
    issue.title
  );
  await page.route('**/api/v1/**', async (r) => {
    const url = new URL(r.request().url());
    if (url.pathname.endsWith('/me')) return r.continue();
    if (r.request().method() === 'GET')
      return r.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } });
    return r.fulfill({ status: 404, json: { code: 'not_found', message: 'Hidden' } });
  });
  await page.getByRole('button', { name: /^Unwatch,/ }).click();
  await expect(page.locator('body')).not.toContainText(issue.title);
  await expect(page.getByRole('alert').first()).toBeVisible();
  await page.unroute('**/api/v1/**');
  await button(page, 'Retry').first().click();
  await expect(page.getByRole('article', { name: 'Issue', exact: true })).toContainText(
    issue.title
  );
  expect(errors).toEqual([]);
});
