import {
  test,
  expect,
  sharedProject,
  createPage,
  link,
  textbox,
  article,
  textSelection
} from './collaboration-fixtures';
import { read, newProject, body, write } from './issue-fixtures';
import { button, choose, combo, item } from './board-fixtures';
import { auditReport } from './reports-fixtures';
import type { DocDetail, CommentPage } from '../src/lib/api/client';

test('Create a page, save a revision, restore and manage its children', async ({ page }, info) => {
  const p = await newProject(page.request);
  await page.setViewportSize({ width: 1440, height: 910 });
  await page.goto('/p/' + p.key + '/board');
  await link(page, 'Docs').click();
  await button(page, 'New page').click();
  const template = (name: string) =>
    page.getByRole('dialog').getByRole('button', { name: new RegExp('^' + name + ' ') });
  for (const name of ['Meeting notes', 'Product requirements', 'Decision', 'Retrospective']) {
    await expect(template(name)).toBeVisible();
  }
  await template('Blank page').click();
  await textbox(page, 'Page title').fill('Routing proposal');
  await textbox(page, 'Page body').fill('Routes go through the gateway.');
  await button(page, 'Save page').click();
  await expect(page).toHaveURL(/\/docs\/[0-9a-f-]+$/);
  const path = new URL(page.url()).pathname;
  await expect(article(page)).toHaveText('Routes go through the gateway.');
  await button(page, 'Edit page').click();
  await textbox(page, 'Page body').fill('Simplify the routing rules.');
  await textbox(page, 'Page body').press('Control+s');
  await expect(article(page)).toHaveText('Simplify the routing rules.');
  await button(page, 'Versions').click();
  const preview = page.getByRole('article', { name: 'Version content' });
  await expect(preview).toHaveText('Simplify the routing rules.');
  await page.getByRole('button', { name: /^Version 1\b/ }).click();
  await expect(preview).toHaveText('Routes go through the gateway.');
  await button(page, 'Restore version').click();
  await expect(article(page)).toHaveText('Routes go through the gateway.');
  const detail = await read<DocDetail>(page.request, path);
  expect(detail.page.version).toBe(3);
  await auditReport(page, info, 'docs', 1440);
  await button(page, 'Add child page').click();
  await template('Meeting notes').click();
  await textbox(page, 'Page title').fill('Routemap');
  await button(page, 'Save page').click();
  await expect(page.getByRole('heading', { name: 'Routemap', exact: true })).toBeVisible();
  await expect(link(page, 'Parent page')).toHaveAttribute('href', path);
  await button(page, 'Page actions').click();
  await item(page, 'Move page').click();
  await choose(combo(page, 'Parent page'), { label: 'Top level' });
  await button(page, 'Move').click();
  await expect(link(page, 'Parent page')).toHaveCount(0);
  await button(page, 'Page actions').click();
  await item(page, 'Duplicate').click();
  await expect(page.getByRole('heading', { name: 'Routemap (copy)', exact: true })).toBeVisible();
  const dup = new URL(page.url()).pathname;
  await button(page, 'Page actions').click();
  await item(page, 'Delete page').click();
  await button(page, 'Confirm deletion').click();
  await expect(page.getByRole('heading', { name: 'Pages', exact: true })).toBeVisible();
  const directory = page.getByRole('navigation', { name: 'Project pages', exact: true });
  const routemap = directory.getByRole('link', { name: /^Routemap\b/ });
  await expect(routemap).toHaveCount(1);
  await page.getByRole('searchbox', { name: 'Search pages' }).fill('gateway');
  await expect(routemap).toHaveCount(0);
  await expect(directory.getByRole('link', { name: /^Routing proposal\b/ })).toHaveAttribute(
    'href',
    path
  );
  await page.goto(dup);
  await expect(page.getByRole('alert')).toContainText('Page not found');
});

test('Viewer comments preserve an unsaved editor and Unicode highlights reattach after save', async ({
  page,
  viewer
}, info) => {
  const p = await sharedProject(page, viewer);
  const text = '🪶 Guide to café seating';
  const doc = await createPage(page, p, 'Inclusive design', text);
  const path = '/docs/' + doc.id;
  const before = await read<DocDetail>(viewer.request, path);
  await page.goto(path);
  await button(page, 'Edit page').click();
  await textbox(page, 'Page body').fill('Local ' + text);
  await viewer.setViewportSize({ width: 390, height: 844 });
  await viewer.emulateMedia({ colorScheme: 'dark' });
  await viewer.goto(path);
  await expect(article(viewer)).toHaveText(text);
  await expect(button(viewer, 'Edit page')).toHaveCount(0);
  await expect(button(viewer, 'Attach a file')).toHaveCount(0);
  const details = button(viewer, 'Page details');
  await expect(details).toHaveAttribute('aria-expanded', 'false');
  await details.press('Enter');
  await expect(button(viewer, 'Go to discussion')).toBeVisible();
  await details.press('Enter');
  await expect(button(viewer, 'Go to discussion')).toBeHidden();
  const comment = button(viewer, 'Comment on selection');
  await expect(comment).toBeHidden();
  await textSelection(viewer, 'café');
  await expect(comment).toBeVisible();
  const line = await viewer.evaluate(
    () => getSelection()!.getRangeAt(0).getBoundingClientRect().bottom
  );
  const below = (await comment.boundingBox())!.y - line;
  expect(below).toBeGreaterThan(0);
  expect(below).toBeLessThan(24);
  await viewer.screenshot({ path: info.outputPath('selection.png') });
  const attachments = viewer.getByText('Attachments', { exact: true });
  const top = (await attachments.boundingBox())!.y;
  await comment.click();
  const input = textbox(viewer, 'Inline comment');
  await expect(input).toBeFocused();
  const mark = article(viewer).locator('[data-thread]');
  await expect(mark).toHaveText('café');
  // The comment box opens under the marked text without moving the page.
  const [marked, field] = [(await mark.boundingBox())!, (await input.boundingBox())!];
  expect(field.y - marked.y - marked.height).toBeGreaterThan(0);
  expect(field.y - marked.y - marked.height).toBeLessThan(80);
  expect((await attachments.boundingBox())!.y).toBe(top);
  await viewer.screenshot({ path: info.outputPath('composer.png') });
  await button(viewer, 'Discard comment').click();
  await expect(mark).toHaveCount(0);
  await textSelection(viewer, 'café');
  await viewer.keyboard.press('Control+Alt+m');
  await input.fill('Confirm the accent.');
  await viewer.setViewportSize({ width: 1280, height: 720 });
  await viewer.screenshot({ path: info.outputPath('composer-wide.png') });
  await viewer.setViewportSize({ width: 390, height: 844 });
  await button(viewer, 'Post inline comment').click();
  await expect(viewer.getByText('Confirm the accent.', { exact: true })).toBeVisible();
  await expect(article(viewer).locator('[data-thread]')).toHaveText('café');
  await auditReport(viewer, info, 'viewer-inline', 390);
  expect(await read<DocDetail>(viewer.request, path)).toEqual(before);
  await expect(textbox(page, 'Page body')).toHaveText('Local ' + text);
  await button(page, 'Save page').click();
  await expect(article(page)).toHaveText('Local ' + text);
  await expect(article(page).locator('[data-thread]')).toHaveText('café');
  const comments = await read<CommentPage>(viewer.request, path + '/comments');
  expect(comments.items).toHaveLength(1);
  expect(comments.items[0].anchor).toMatchObject({
    sourceVersion: 1,
    quote: 'café',
    start: 11,
    end: 15,
    currentStart: 17,
    currentEnd: 21
  });
  await button(page, 'Resolve thread').click();
  await expect(button(page, 'Reopen thread')).toBeVisible();
  await button(page, 'Reopen thread').click();
  await expect(button(page, 'Resolve thread')).toBeVisible();
  await viewer.reload();
  await expect(article(viewer).locator('[data-thread]')).toHaveText('café');
  expect((await read<DocDetail>(page.request, path)).page.version).toBe(2);
});

test('Selected page text becomes an issue that quotes and links the page', async ({
  page,
  viewer
}, info) => {
  const p = await sharedProject(page, viewer);
  const doc = await createPage(page, p, 'Release notes', 'Fix the login loop before launch');
  const path = '/docs/' + doc.id;
  await viewer.goto(path);
  await textSelection(viewer, 'login loop');
  await expect(button(viewer, 'Comment on selection')).toBeVisible();
  await expect(button(viewer, 'Create issue')).toHaveCount(0);
  await page.goto(path);
  await textSelection(page, 'Fix the login loop');
  await expect(button(page, 'Comment on selection')).toBeVisible();
  // The project header has its own button for a blank issue.
  const create = page.locator('[popover]').getByRole('button', { name: 'Create issue' });
  await page.screenshot({ path: info.outputPath('selection-actions.png') });
  await create.click();
  const dialog = page.getByRole('dialog');
  await expect(textbox(dialog, 'Issue title')).toHaveValue('Fix the login loop');
  await expect(textbox(dialog, 'Description').locator('blockquote')).toHaveText(
    'Fix the login loop'
  );
  await expect(create).toHaveCount(0);
  await page.screenshot({ path: info.outputPath('issue-from-text.png') });
  await button(dialog, 'Create issue').click();
  await expect(page).toHaveURL(new RegExp(path + '\\?issue=' + p.key + '-1$'));
  const issue = page.getByRole('dialog');
  await expect(issue.getByRole('link', { name: 'Release notes', exact: true })).toHaveAttribute(
    'href',
    new URL(path, page.url()).href
  );
  expect((await read<DocDetail>(page.request, path)).page.version).toBe(1);
});

test('A competing save keeps the local page draft separate from the latest version', async ({
  page
}) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Current draft', 'Before');
  const path = '/docs/' + doc.id;
  await page.goto(path);
  await button(page, 'Edit page').click();
  await textbox(page, 'Page body').fill('Unpublished draft');
  await write(page.request, 'PUT', path, {
    title: doc.title,
    expectedVersion: 1,
    body: body('Changed elsewhere')
  });
  await button(page, 'Save page').click();
  await expect(textbox(page, 'Page body')).toHaveText('Unpublished draft');
  await expect(page.getByRole('article', { name: 'Current page' })).toHaveText('Changed elsewhere');
  expect((await read<DocDetail>(page.request, path)).page.version).toBe(2);
  await button(page, 'Discard draft').click();
  await expect(article(page)).toHaveText('Changed elsewhere');
});

test('A page in the sidebar opens a menu on right-click that adds a child page', async ({
  page,
  viewer
}, info) => {
  const p = await sharedProject(page, viewer);
  const doc = await createPage(page, p, 'Handbook', 'Start here');
  const sidebar = (scope: typeof page) => scope.getByRole('navigation', { name: 'Docs sidebar' });
  await page.goto('/docs/' + doc.id);
  await link(sidebar(page), 'Handbook').click({ button: 'right' });
  await expect(item(page, 'Open in new tab')).toBeVisible();
  await page.screenshot({ path: info.outputPath('sidebar-menu.png') });
  await item(page, 'Add child page').click();
  const dialog = page.getByRole('dialog', { name: 'Add child page' });
  await expect(dialog).toContainText('Under Handbook');
  await dialog.getByRole('button', { name: /^Blank page / }).click();
  await textbox(dialog, 'Page title').fill('Holidays');
  await button(dialog, 'Save page').click();
  await expect(page.getByRole('heading', { name: 'Holidays', exact: true })).toBeVisible();
  const child = await read<DocDetail>(page.request, new URL(page.url()).pathname);
  expect(child.page.parentId).toBe(doc.id);
  await expect(link(sidebar(page), 'Holidays')).toBeVisible();
  // The same menu has a button, and the top "New page" still has no parent.
  await sidebar(page).getByText('Handbook', { exact: true }).hover();
  await button(page, 'Actions for Handbook').click();
  await expect(item(page, 'Add child page')).toBeVisible();
  await page.screenshot({ path: info.outputPath('sidebar-button.png') });
  await page.keyboard.press('Escape');
  await button(page, 'Create a page').click();
  await expect(page.getByRole('dialog', { name: 'New page' })).toBeVisible();
  await viewer.goto('/docs/' + doc.id);
  await expect(link(sidebar(viewer), 'Handbook')).toBeVisible();
  // Child pages stay closed until asked for, or until one of them is open.
  await expect(link(sidebar(viewer), 'Holidays')).toHaveCount(0);
  await button(viewer, 'Expand Handbook').click();
  await expect(link(sidebar(viewer), 'Holidays')).toBeVisible();
  await expect(button(viewer, 'Actions for Handbook')).toHaveCount(0);
});
