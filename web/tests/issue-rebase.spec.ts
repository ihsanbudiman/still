import type { Locator } from '@playwright/test';
import type { Label } from '../src/lib/api/client';
import { test, expect } from './fixtures';
import { body, newProject, write } from './issue-fixtures';
import { choose, expectValue } from './board-fixtures';

// Copy from outside ProseMirror so the browser supplies plain text or external HTML,
// not the editor's internal slice metadata. Exercise the actual paste shortcut.
async function replaceByPaste(editor: Locator, value: string, rich = false) {
  const source = await editor.page().evaluateHandle(
    ({ value, rich }) => {
      const element = document.createElement(rich ? 'div' : 'textarea');
      if (element instanceof HTMLTextAreaElement) element.value = value;
      else {
        element.contentEditable = 'true';
        element.innerHTML = value;
      }
      document.body.append(element);
      return element;
    },
    { value, rich }
  );
  await source.press('ControlOrMeta+a');
  await source.press('ControlOrMeta+c');
  await source.evaluate((element) => element.remove());
  await editor.press('ControlOrMeta+a');
  await editor.press('ControlOrMeta+v');
}

test('pasting over selected description text preserves plain text and safe rich formatting', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Clipboard', { body: body('Old notes') });
  await page.goto('/issue/' + issue.key);
  await page.getByRole('button', { name: 'Edit description' }).click();
  const editor = page.getByRole('textbox', { name: 'Description' });
  await expect(editor).toHaveText('Old notes');
  await replaceByPaste(
    editor,
    '<img alt="" src="data:image/gif;base64,R0lGODlhAQABAAD/ACwAAAAAAQABAAACADs=">',
    true
  );
  await expect(editor).toHaveText('Old notes');
  await replaceByPaste(editor, 'Plain replacement');
  await expect(editor).toHaveText('Plain replacement');
  await replaceByPaste(
    editor,
    '<p>Read <strong>this</strong></p><h2>Checklist</h2>' +
      '<ol start="0"><li><a href="https://example.test/path" target="unsafe" class="external">Guide</a></li>' +
      '<li><a href="mailto:team@example.test">Contact</a></li></ol>',
    true
  );
  await expect(editor.locator('strong')).toHaveText('this');
  await expect(editor.locator('h2')).toHaveText('Checklist');
  await expect(editor.locator('ol li')).toHaveText(['Guide', 'Contact']);
  await expect(editor.getByRole('link')).toHaveAttribute('href', 'https://example.test/path');
  await page.getByRole('button', { name: 'Save description' }).click();
  await expect(editor).toHaveCount(0);
  const saved = await p.get(1);
  expect(saved.description).toBe('Read this\nChecklist\nGuide\nContact');
  expect(JSON.stringify(saved.body)).not.toMatch(/mailto:|unsafe|external|"start":0/);
});

test('conflict reapply keeps concurrent labels and a reverted priority until an explicit reapply', async ({
  page
}) => {
  const p = await newProject(page.request);
  const label = (name: string) =>
    write<Label>(page.request, 'POST', p.route + '/labels', { name }, 201);
  const a = await label('Alpha');
  const b = await label('Bravo');
  const c = await label('Charlie');
  const issue = await p.create('Concurrent edits', {
    points: 1,
    priority: 'medium',
    labelIds: [a.id]
  });
  await page.goto('/issue/' + issue.key);
  const detail = page.getByRole('article', { name: 'Issue' });
  const button = (name: string) => detail.getByRole('button', { name, exact: true });
  const priority = detail.getByRole('combobox', { name: 'Priority' });
  const points = detail.getByLabel('Points', { exact: true });
  const path = '**/api/v1/issues/' + issue.id;
  const sent = Promise.withResolvers<void>();
  const hold = Promise.withResolvers<void>();
  await page.route(path, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    sent.resolve();
    await hold.promise;
    await route.continue();
  });
  await detail.getByRole('button', { name: /^Edit labels/ }).click();
  await points.fill('2');
  await sent.promise;
  // These edits wait behind the save that is about to conflict.
  await button(b.name).click();
  await choose(priority, 'high');
  await choose(priority, 'medium');
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [
      { field: 'points', expected: 1, value: 3 },
      { field: 'priority', expected: 'medium', value: 'low' }
    ],
    addLabelIds: [c.id]
  });
  hold.resolve();
  await expect(detail).toContainText('points: 3');
  expect((await p.get(1)).points).toBe(3);
  const updated = page.waitForResponse(
    (response) =>
      response.request().method() === 'PATCH' && response.url().endsWith('/issues/' + issue.id)
  );
  await button('Reapply my draft').click();
  await expectValue(priority, 'low');
  await expect(points).toHaveValue('2');
  for (const item of [a, b, c])
    await expect(button(item.name)).toHaveAttribute('aria-pressed', 'true');
  expect((await updated).status()).toBe(200);
  await expect(button('Reapply my draft')).toHaveCount(0);
  const saved = await p.get(1);
  expect(saved).toMatchObject({ points: 2, priority: 'low' });
  expect(saved.labels.map((item) => item.id).sort()).toEqual([a.id, b.id, c.id].sort());
});
