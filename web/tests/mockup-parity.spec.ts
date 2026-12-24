import { readFile } from 'node:fs/promises';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import type { Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { boardURL, button, card, choose, combo } from './board-fixtures';
import { createPage, textbox } from './collaboration-fixtures';
import { newProject, read } from './issue-fixtures';
import type { ProjectSettings } from '../src/lib/api/client';
import { auditReport } from './reports-fixtures';

const reference = pathToFileURL(resolve('..', 'mockups/list-view.html')).href;

async function openReference(page: Page) {
  await page.route(/^https?:/, (route) => route.abort());
  await page.goto(reference);
  const geist = await readFile(
    'node_modules/@fontsource-variable/geist/files/geist-latin-wght-normal.woff2'
  );
  await page.addStyleTag({
    content:
      "@font-face{font-family:'Geist';font-weight:100 900;src:url(data:font/woff2;base64," +
      geist.toString('base64') +
      ')} *{animation:none!important;transition:none!important}'
  });
  await page.evaluate(() => document.fonts.ready);
}

async function borderless(control: Locator) {
  await expect(control).toBeFocused();
  await expect(control).toHaveCSS('outline-width', '0px');
  await expect(control).toHaveCSS('box-shadow', 'none');
  await expect(control).toHaveCSS('border-top-width', '0px');
}

async function keyboardMark(control: Locator) {
  await expect(control).toBeFocused();
  await expect(control).toHaveCSS('outline-style', 'solid');
  await expect(control).toHaveCSS('outline-width', '2px');
}

async function framedTitle(control: Locator) {
  await expect(control).toBeFocused();
  await expect(control).toHaveCSS('outline-width', '0px');
  await expect(control).toHaveCSS('box-shadow', /0px 0px 0px 1px/);
  await expect(control).not.toHaveCSS('box-shadow', /0px 0px 0px 4px/);
}

for (const [width, height, colorScheme] of [
  [1440, 900, 'light'],
  [390, 844, 'dark']
] as const) {
  test(
    'New issue matches the mockup and keeps a quiet editor at ' + width + 'px',
    async ({ page }, info) => {
      const viewport = { width, height };
      await page.setViewportSize(viewport);
      await page.emulateMedia({ colorScheme });
      const prototype = await page.context().newPage();
      await prototype.setViewportSize(viewport);
      await prototype.emulateMedia({ colorScheme });
      await openReference(prototype);
      await prototype.locator('[data-a="create"]').first().click();
      const sample = prototype.getByRole('dialog', { name: 'New issue' });
      const referenceTitleInput = textbox(sample, 'Issue title');
      await expect(referenceTitleInput).toBeFocused();
      const referenceTitleStyle = await referenceTitleInput.evaluate((el) => {
        const style = getComputedStyle(el);
        return {
          outlineWidth: style.outlineWidth,
          boxShadow: style.boxShadow,
          borderTopWidth: style.borderTopWidth
        };
      });
      expect(referenceTitleStyle).toEqual({
        outlineWidth: '0px',
        boxShadow: 'none',
        borderTopWidth: '0px'
      });
      await referenceTitleInput.press('Tab');
      const referenceTool = sample.locator('[data-x="style"]');
      await expect(referenceTool).toBeFocused();
      const referenceFocusStyle = await referenceTool.evaluate((el) => {
        const style = getComputedStyle(el);
        return { outlineStyle: style.outlineStyle, outlineWidth: style.outlineWidth };
      });
      expect(referenceFocusStyle).toEqual({ outlineStyle: 'solid', outlineWidth: '2px' });
      const referenceEditorShadow = await sample
        .locator('.ed')
        .first()
        .evaluate((el) => getComputedStyle(el).boxShadow);
      const referenceBox = await sample.boundingBox();
      const referenceTitle = await referenceTitleInput.boundingBox();
      await info.attach('Mockup', { body: await sample.screenshot(), contentType: 'image/png' });
      await prototype.close();

      await page.goto('/p/WR/board');
      await expect(button(page, 'Create')).toBeVisible();
      await page.keyboard.press('c');
      const dialog = page.getByRole('dialog', { name: 'New issue' });
      const title = textbox(dialog, 'Issue title');
      const description = textbox(dialog, 'Description');
      await expect(description).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await borderless(title);
      const appTitleStyle = await title.evaluate((el) => {
        const style = getComputedStyle(el);
        return {
          outlineWidth: style.outlineWidth,
          boxShadow: style.boxShadow,
          borderTopWidth: style.borderTopWidth
        };
      });
      expect(appTitleStyle).toEqual(referenceTitleStyle);
      const box = await dialog.boundingBox();
      const titleBox = await title.boundingBox();
      await info.attach('Application', {
        body: await dialog.screenshot(),
        contentType: 'image/png'
      });
      for (const key of ['x', 'y', 'width'] as const) {
        expect(Math.abs(box![key] - referenceBox![key]), 'dialog ' + key).toBeLessThanOrEqual(2);
        expect(Math.abs(titleBox![key] - referenceTitle![key]), 'title ' + key).toBeLessThanOrEqual(
          2
        );
      }
      // The issue editor has fewer tools than a document and may wrap one row less on mobile.
      expect(box!.height).toBeLessThanOrEqual(referenceBox!.height + 3);
      expect(box!.height).toBeGreaterThanOrEqual(referenceBox!.height - (width < 500 ? 30 : 3));
      const props = dialog.getByRole('group', { name: 'Issue properties' });
      await expect(props.locator('button')).toHaveCount(8);
      await expect(dialog.getByLabel('Points', { exact: true })).toBeHidden();
      await expect(dialog.getByRole('switch', { name: 'Create another' })).not.toBeChecked();
      await expect(button(dialog, 'Create issue')).toBeDisabled();
      await title.press('Tab');
      const style = button(dialog, 'Text style');
      await keyboardMark(style);
      const appFocusStyle = await style.evaluate((el) => {
        const computed = getComputedStyle(el);
        return { outlineStyle: computed.outlineStyle, outlineWidth: computed.outlineWidth };
      });
      expect(appFocusStyle).toEqual(referenceFocusStyle);
      await description.click();
      await borderless(description);
      await expect(dialog.locator('.editor')).toHaveCSS('box-shadow', 'none');
      expect(await dialog.locator('.editor').evaluate((el) => getComputedStyle(el).boxShadow)).toBe(
        referenceEditorShadow
      );
      await expect(dialog.locator('.formatting')).toHaveCSS('border-bottom-width', '0px');
      await expect(dialog).toBeInViewport({ ratio: 0.99 });
      const type = combo(props, 'Type');
      await expect(type).toContainText('Task');
      await type.press('Enter');
      await expect(page.getByRole('dialog', { name: 'Type', exact: true })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(type).toBeFocused();
      await expect(dialog).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
    }
  );
}

test('Advanced fields and repeated creation fit a short phone screen', async ({ page }) => {
  const project = await newProject(page.request);
  await page.setViewportSize({ width: 320, height: 480 });
  await page.goto(boardURL(project));
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  const title = textbox(dialog, 'Issue title');
  await title.fill('Review first draft');
  await button(dialog, 'More fields').click();
  const points = dialog.getByLabel('Points', { exact: true });
  await points.fill('-');
  await button(dialog, 'Fewer fields').click();
  await expect(dialog.getByRole('alert')).toContainText('Use whole points');
  await expect(button(dialog, 'Create issue')).toBeDisabled();
  if (!(await points.isVisible()))
    await dialog.getByRole('button', { name: /^More fields/ }).click();
  await points.fill('3');
  await dialog.getByLabel('Flagged', { exact: true }).check();
  const another = dialog.getByRole('switch', { name: 'Create another' });
  await expect(another).toBeInViewport({ ratio: 1 });
  await another.check();
  const submit = button(dialog, 'Create issue');
  await expect(submit).toBeInViewport({ ratio: 1 });
  expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  await submit.click();
  await expect(title).toHaveValue('');
  await expect(title).toBeFocused();
  await expect(title).toBeInViewport({ ratio: 0.99 });
  await expect(dialog.getByLabel('Points', { exact: true })).toHaveValue('3');
  await another.uncheck();
  await title.fill('Review follow-up');
  await title.press('ControlOrMeta+Enter');
  await expect(dialog).toBeHidden();
  expect(await project.get(1)).toMatchObject({
    title: 'Review first draft',
    points: 3,
    flagged: true
  });
  expect(await project.get(2)).toMatchObject({
    title: 'Review follow-up',
    points: 3,
    flagged: true
  });
});

test('Assignee counts, search results and document actions keep their visible labels readable', async ({
  page
}, info) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/p/WR/issues');
  const assignees = page.getByRole('button', { name: /^Filter by assignee/ });
  await expect(assignees).toHaveAccessibleName(/Filter by assignee.*\+\d+/);
  await auditReport(page, info, 'assignees', 1440);
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.keyboard.press('Control+k');
  const search = page.getByRole('dialog', { name: 'Search' });
  await search.getByRole('combobox').fill('WR-11');
  await expect(search.getByRole('option', { name: /WR-11/ })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await auditReport(page, info, 'search', 390);
  await page.keyboard.press('Escape');
  const project = await newProject(page.request);
  const doc = await createPage(page, project, 'Delivery notes', 'Check the address');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Versions').click();
  await expect(page.getByRole('button', { name: /^Version 1\b/ })).toBeVisible();
  await auditReport(page, info, 'versions', 390);
  await page.goto('/p/' + project.key + '/docs');
  await button(page, 'New page').click();
  await expect(page.getByRole('button', { name: /^Blank page / })).toBeVisible();
  await auditReport(page, info, 'new-page', 390);
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(page.getByRole('navigation', { name: 'Project pages' })).toBeVisible();
  await auditReport(page, info, 'directory', 1440);
});

test('Search finds current project Docs, opens a page and keeps its comment composer quiet until focused', async ({
  page
}) => {
  const project = await newProject(page.request);
  const other = await newProject(page.request);
  const doc = await createPage(page, project, 'Delivery handbook', 'Review the distillery invoice');
  await createPage(page, other, 'Other handbook', 'Review the distillery invoice');
  await page.goto(boardURL(project));
  const sidebar = page.getByRole('navigation', { name: 'Docs sidebar' });
  await expect(sidebar.getByRole('link', { name: doc.title })).toBeVisible();
  await page.keyboard.press('Control+k');
  const search = page.getByRole('dialog', { name: 'Search' });
  await expect(search.getByRole('option', { name: doc.title })).toBeVisible();
  await page.keyboard.type('distillery');
  await expect(search.getByRole('option')).toHaveCount(1);
  await expect(search.getByRole('option', { name: doc.title })).toHaveAttribute(
    'aria-selected',
    'true'
  );
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/docs/' + doc.id);
  await expect(page.getByRole('heading', { name: doc.title, level: 1 })).toBeVisible();
  const discussion = page.getByRole('region', { name: 'Discussion' });
  const comment = textbox(discussion, 'Comment');
  const bar = discussion.getByRole('group', { name: 'Text formatting' });
  await expect(comment).toBeVisible();
  await expect(bar).toBeHidden();
  await comment.click();
  await expect(bar).toBeVisible();
  await button(bar, 'More formatting').click();
  await expect(page.getByRole('menuitemcheckbox', { name: 'Underline' })).toHaveAttribute(
    'aria-checked',
    'false'
  );
  await page.keyboard.press('Escape');
  await expect(button(bar, 'More formatting')).toBeFocused();
  await comment.fill('Check the payment date.');
  await button(discussion, 'Post comment').click();
  await expect(discussion).toContainText('Check the payment date.');
  await expect(comment).toBeEmpty();
  await button(page, 'Edit page').click();
  await borderless(textbox(page, 'Page title'));
});

test('All issues leaves space for detail, keeps extra fields tucked away and restores row focus', async ({
  page
}) => {
  const project = await newProject(page.request);
  const first = await project.create('Select a warehouse');
  const second = await project.create('Select a loading bay');
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/p/' + project.key + '/issues');
  await card(page, first.key).click();
  const panel = page.getByRole('dialog', { name: first.title });
  await expect(panel).toBeVisible();
  const main = await page.locator('main').boundingBox();
  const bounds = await panel.boundingBox();
  expect(bounds!.width).toBe(470);
  expect(bounds!.x - main!.x - main!.width).toBeGreaterThanOrEqual(4);
  await expect(panel.getByLabel('Reporter', { exact: true })).toBeHidden();
  await button(panel, 'More fields').click();
  await expect(panel.getByLabel('Reporter', { exact: true })).toBeVisible();
  await button(panel, 'Edit title: ' + first.title).click();
  const title = textbox(panel, 'Issue title');
  await framedTitle(title);
  await title.fill('Keep every word of a long order in view while editing. '.repeat(3));
  await expect.poll(() => title.evaluate((el) => el.clientHeight)).toBeGreaterThan(48);
  await title.press('j');
  await expect(title).toBeFocused();
  await title.press('Escape');
  await expect(panel).toBeVisible();
  const comment = textbox(panel, 'Comment');
  await comment.click();
  await comment.pressSequentially('/');
  const suggestions = panel.getByRole('group', { name: 'Insert a block' });
  const choice = suggestions.getByRole('button').first();
  await choice.focus();
  await choice.press('j');
  await expect(panel).toBeVisible();
  await choice.press('Escape');
  await expect(suggestions).toHaveCount(0);
  await expect(comment).toBeFocused();
  await comment.fill('');
  await combo(panel, 'Priority').focus();
  await page.keyboard.press('Tab');
  await keyboardMark(combo(panel, 'Sprint'));
  await button(panel, 'Next issue').press('j');
  const next = page.getByRole('dialog', { name: second.title });
  await expect(next).toBeVisible();
  await button(next, 'Previous issue').press('k');
  await expect(panel).toBeVisible();
  await button(panel, 'Next issue').click();
  await expect(next).toBeVisible();
  await button(next, 'Close').click();
  await expect(card(page, second.key)).toBeFocused();
});

test('Settings keeps its active link visible on phones and preserves edits through Search and Create', async ({
  page
}) => {
  const project = await newProject(page.request);
  await page.setViewportSize({ width: 375, height: 720 });
  await page.goto('/admin/audit');
  const nav = page.getByRole('navigation', { name: 'Settings' });
  await expect(nav.getByRole('link', { name: 'Activity log' })).toBeInViewport({ ratio: 0.98 });
  const settings = '/p/' + project.key + '/settings/general';
  await page.goto(settings);
  const name = page.getByLabel('Project name');
  const revisedName = 'Zinc design ' + project.key;
  const restingShadow = await name.evaluate((el) => getComputedStyle(el).boxShadow);
  await name.click();
  await name.press('a');
  await expect(name).toHaveCSS('outline-width', '0px');
  await expect(name).not.toHaveCSS('box-shadow', restingShadow);
  await expect(name).toHaveCSS('box-shadow', /0px 0px 0px 1px/);
  await expect(name).toHaveCSS('box-shadow', /0px 0px 0px 4px/);
  await name.fill(revisedName);
  await name.press('ControlOrMeta+k');
  const search = page.getByRole('dialog', { name: 'Search' });
  await expect(search).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(search).toBeHidden();
  await expect(page).toHaveURL(settings);
  await expect(name).toHaveValue(revisedName);
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  await expect(dialog).toContainText(revisedName);
  await expect(page).toHaveURL(settings);
  await expect(textbox(dialog, 'Issue title')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(name).toHaveValue(revisedName);
  await button(page, 'Create').click();
  await textbox(dialog, 'Issue title').fill('Created from Settings');
  await page.route(
    '**/api/v1/projects',
    (route) =>
      route.fulfill({
        status: 503,
        json: { code: 'unavailable', message: 'Directory unavailable' }
      }),
    { times: 1 }
  );
  await button(dialog, 'Create issue').click();
  await expect(dialog).toHaveCount(0);
  const warning = page.getByRole('alert').filter({ hasText: 'Couldn’t refresh project access' });
  await expect(warning).toBeVisible();
  await expect(name).toHaveValue(revisedName);
  await button(warning, 'Refresh').click();
  await expect(warning).toHaveCount(0);
  await expect(name).toHaveValue(revisedName);
  expect(
    (await read<ProjectSettings>(page.request, project.route + '/settings')).project.name
  ).toBe(revisedName);
  await page.getByRole('link', { name: 'Open issue' }).click();
  await expect(page).toHaveURL('/issue/' + project.key + '-1');
  await expect(page.getByRole('heading', { name: 'Created from Settings' })).toBeVisible();
  await expect(dialog).toHaveCount(0);
});

for (const kind of ['release', 'label'] as const) {
  test(`Project settings can be saved after creating a ${kind} and cancelling the issue`, async ({
    page
  }) => {
    const project = await newProject(page.request);
    await page.goto('/p/' + project.key + '/settings/general');
    const name = page.getByLabel('Project name');
    const revisedName = 'Zinc review ' + project.key;
    await expect(name).toBeVisible();
    await button(page, 'Create').click();
    const dialog = page.getByRole('dialog', { name: 'New issue' });
    await button(dialog, 'More fields').click();
    if (kind === 'label') {
      await dialog.getByRole('button', { name: /^Edit labels/ }).click();
      await page.route(
        '**/api/v1' + project.route + '/settings',
        (route) =>
          route.fulfill({
            status: 503,
            json: { code: 'unavailable', message: 'Settings unavailable' }
          }),
        { times: 1 }
      );
    }
    await button(dialog, 'Create ' + kind).click();
    await textbox(dialog, 'New ' + kind).fill('Winter');
    await button(dialog, 'Create ' + kind).click();
    if (kind === 'release') await expect(combo(dialog, 'Release')).toContainText('Winter');
    else await expect(button(dialog, 'Winter')).toHaveAttribute('aria-pressed', 'true');
    await button(dialog, 'Cancel').click();
    await expect(dialog).toHaveCount(0);
    await name.fill(revisedName);
    if (kind === 'label') {
      const warning = page.getByRole('alert').filter({ hasText: 'Couldn’t refresh details' });
      await expect(warning).toBeVisible();
      await expect(name).toBeEditable();
      // Longer than the autosave delay. Nothing is saved over details that may be old.
      await page.waitForTimeout(700);
      const { project: stored } = await read<ProjectSettings>(
        page.request,
        project.route + '/settings'
      );
      expect(stored.name).not.toBe(revisedName);
      await button(warning, 'Refresh').click();
      await expect(warning).toHaveCount(0);
      await expect(name).toHaveValue(revisedName);
    }
    await expect(page.getByText('Project settings saved.', { exact: true })).toBeVisible();
    await page.reload();
    await expect(name).toHaveValue(revisedName);
  });
}

test('Creating a release supersedes an unfinished first read of project details', async ({
  page
}) => {
  const project = await newProject(page.request);
  const path = '/api/v1' + project.route + '/settings';
  const first = Promise.withResolvers<number>();
  const finish = Promise.withResolvers<void>();
  await page.route(
    '**' + path,
    async (route) => {
      const response = await route.fetch();
      first.resolve(response.status());
      await finish.promise;
      await route.fulfill({ response });
    },
    { times: 1 }
  );
  try {
    await page.goto('/p/' + project.key + '/settings/general');
    expect(await first.promise).toBe(200);
    await button(page, 'Create').click();
    const dialog = page.getByRole('dialog', { name: 'New issue' });
    await button(dialog, 'More fields').click();
    await button(dialog, 'Create release').click();
    await textbox(dialog, 'New release').fill('Summer');
    const fresh = page.waitForResponse((res) => res.url().endsWith(path) && res.status() === 200);
    await button(dialog, 'Create release').click();
    await fresh;
    await button(dialog, 'Cancel').click();
  } finally {
    finish.resolve();
  }
  await page.getByLabel('Project name').fill('Zinc review ' + project.key);
  await expect(page.getByText('Project settings saved.', { exact: true })).toBeVisible();
});

test('An unrelated project revision does not block or lose an automatic save', async ({ page }) => {
  const project = await newProject(page.request);
  await page.goto('/p/' + project.key + '/settings/general');
  const name = page.getByLabel('Project name');
  const revisedName = 'Zinc shipping ' + project.key;
  await expect(name).toBeVisible();
  await project.create('Organize delivery');
  const rejected = page.waitForResponse(
    (r) => r.request().method() === 'PATCH' && r.url().endsWith(project.route + '/settings')
  );
  await name.fill(revisedName);
  expect((await rejected).status()).toBe(409);
  await expect(page.getByText('Project settings saved.', { exact: true })).toBeVisible();
  await page.reload();
  await expect(name).toHaveValue(revisedName);
});

test('Formatting menu checkmarks expose the active styles on the selected text', async ({
  page
}) => {
  await page.goto('/p/WR/board');
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  const editor = textbox(dialog, 'Description');
  await editor.fill('Deliver tomorrow');
  await editor.press('ControlOrMeta+a');
  const more = button(dialog, 'More formatting');
  await more.click();
  const underline = page.getByRole('menuitemcheckbox', { name: 'Underline' });
  await expect(underline).not.toBeChecked();
  await underline.click();
  await expect(editor.locator('u')).toHaveText('Deliver tomorrow');
  await expect(editor).toBeFocused();
  await more.click();
  await expect(underline).toBeChecked();
  await expect(page.getByRole('menuitemcheckbox', { name: 'Strikethrough' })).not.toBeChecked();
  await expect(page.getByRole('menuitemcheckbox', { name: 'Inline code' })).not.toBeChecked();
  await underline.click();
  await expect(editor.locator('u')).toHaveCount(0);
  await expect(editor).toHaveText('Deliver tomorrow');
  await button(dialog, 'Text style').click();
  const code = page.getByRole('menuitemcheckbox', { name: 'Code block' });
  await code.click();
  await expect(editor.locator('pre')).toHaveText('Deliver tomorrow');
  await button(dialog, 'Text style · Code block').click();
  await expect(code).toBeChecked();
  await expect(page.getByRole('menuitemcheckbox', { name: 'Text', exact: true })).not.toBeChecked();
});

test('A compact board keeps the entered filter separate from both icons', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 580 });
  await page.goto('/p/WR/board');
  const filter = page.getByLabel('Filter by text or name', { exact: true });
  await filter.fill('nonexistent');
  await expect(page.getByText('No matching issues')).toBeVisible();
  await expect(button(page, 'Custom view')).toBeVisible();
  const clear = button(page, 'Clear text filter');
  const icon = filter.locator('..').locator(':scope > svg');
  const left = (await icon.boundingBox())!;
  const right = (await clear.boundingBox())!;
  expect(right.x - left.x - left.width).toBeGreaterThan(48);
  await clear.click();
  await expect(filter).toHaveValue('');
});

test('Leaving the editor dismisses suggestions and reselecting a date keeps it set', async ({
  page
}) => {
  await page.clock.setFixedTime(new Date('2026-12-01T12:00:00Z'));
  await page.goto('/p/WR/board');
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  const editor = textbox(dialog, 'Description');
  for (const [text, name] of [
    ['/', 'Insert a block'],
    ['@', 'Mention a member']
  ]) {
    await editor.fill('');
    await editor.pressSequentially(text);
    const group = dialog.getByRole('group', { name });
    await expect(group).toBeVisible();
    await textbox(dialog, 'Issue title').click();
    await expect(group).toHaveCount(0);
  }
  const day = page.locator('[data-calendar-value="2026-12-25"]');
  await button(dialog, 'Due date').click();
  await day.click();
  const trigger = button(dialog, 'Due date: 25 Dec');
  await trigger.click();
  await day.press('Enter');
  await expect(day).toHaveCount(0);
  await expect(trigger).toBeFocused();
});

test('The create shortcut also works from a property after a selection', async ({ page }) => {
  const project = await newProject(page.request);
  await page.goto(boardURL(project));
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  await textbox(dialog, 'Issue title').fill('Publish the schedule');
  const type = combo(dialog, 'Type');
  await choose(type, { label: 'Story' });
  await expect(type).toContainText('Story');
  await expect(type).toBeFocused();
  await page.keyboard.press('ControlOrMeta+Enter');
  await expect(dialog).toBeHidden();
  expect(await project.get(1)).toMatchObject({ title: 'Publish the schedule', type: 'story' });
});
