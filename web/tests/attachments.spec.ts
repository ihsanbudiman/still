import { randomUUID } from 'node:crypto';
import {
  test,
  expect,
  sharedProject,
  createPage,
  textbox,
  link,
  article,
  loseFirstReceipt
} from './collaboration-fixtures';
import { button } from './board-fixtures';
import { newProject, read, write, body } from './issue-fixtures';
import type { Attachment, AttachmentPage, DocDetail } from '../src/lib/api/client';

const png = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
  'base64'
);
const note = {
  name: 'Minutes.txt',
  mimeType: 'text/plain',
  buffer: Buffer.from('Project minutes — synthetic.')
};
const image = { name: 'blueprint.png', mimeType: 'image/png', buffer: png };
const origin = () => process.env.STILL_TEST_URL!;

test('Private RustFS round-trip, byte-specific retries, download policy and target access', async ({
  page,
  viewer,
  browser
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Project-only work');
  const path = '/api/v1/issues/' + issue.id + '/attachments';
  const key = randomUUID();
  const upload = (file: typeof note, k: string = key) =>
    page.request.post(path, {
      headers: { Origin: origin(), 'Idempotency-Key': k },
      multipart: { file }
    });
  const first = await upload(note);
  expect(first.status()).toBe(201);
  const saved: Attachment = await first.json();
  expect(saved).toMatchObject({
    image: false,
    mediaType: 'text/plain',
    name: note.name,
    size: note.buffer.length
  });
  expect(Object.keys(saved).sort()).toEqual([
    'author',
    'createdAt',
    'id',
    'image',
    'mediaType',
    'name',
    'size'
  ]);
  const replay = await upload(note);
  expect(replay.status()).toBe(201);
  expect(await replay.json()).toEqual(saved);
  expect((await upload({ ...note, buffer: Buffer.from('Unrelated changes') })).status()).toBe(409);
  const fake = await upload({ ...image, buffer: Buffer.from('no image') }, randomUUID());
  expect(fake.status()).toBe(201);
  const fakeSaved: Attachment = await fake.json();
  expect(fakeSaved).toMatchObject({ image: false, mediaType: 'application/octet-stream' });
  const fakeContent = await page.request.get(
    '/api/v1/attachments/' + fakeSaved.id + '/content?inline=true'
  );
  expect(fakeContent.status()).toBe(200);
  expect(fakeContent.headers()['content-disposition']).toMatch(/^attachment;/);
  expect(fakeContent.headers()['x-content-type-options']).toBe('nosniff');
  expect(fakeContent.headers()['content-security-policy']).toContain("default-src 'none'");
  const arbitrary = {
    name: 'export.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from('a,b\n1,2\n')
  };
  const csvRes = await upload(arbitrary, randomUUID());
  expect(csvRes.status()).toBe(201);
  expect(await csvRes.json()).toMatchObject({
    name: 'export.csv',
    image: false,
    mediaType: 'application/octet-stream'
  });
  const url = '/api/v1/attachments/' + saved.id + '/content?inline=true';
  const content = await page.request.get(url);
  expect(content.status()).toBe(200);
  expect(await content.body()).toEqual(note.buffer);
  expect(content.headers()['content-disposition']).toMatch(/^attachment;/);
  expect(content.headers()['cache-control']).toContain('no-store');
  expect(content.headers()['x-content-type-options']).toBe('nosniff');
  expect(content.headers()['content-security-policy']).toContain("default-src 'none'");
  const denied = await viewer.request.get(url);
  expect(denied.status()).toBe(404);
  expect(await denied.text()).not.toContain(note.name);
  const noLogin = await browser.newContext({
    baseURL: origin(),
    storageState: { cookies: [], origins: [] }
  });
  try {
    expect((await noLogin.request.get('/api/v1/me')).status()).toBe(401);
    expect((await noLogin.request.get(url)).status()).toBe(401);
  } finally {
    await noLogin.close();
  }
  await write(page.request, 'DELETE', '/attachments/' + saved.id, {});
  expect((await page.request.get(url)).status()).toBe(404);
  expect((await upload(note)).status()).toBe(404);
});

test('Attachment picker validates input and recovers a lost response without a duplicate', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const issue = await p.create('Attach floor plan');
  const path = '/issue/' + issue.key;
  const api = '/issues/' + issue.id + '/attachments';
  await page.goto(path);
  const files = page.getByRole('region', { name: 'Attachments' });
  const picker = files.getByLabel('Choose attachment');
  const lost = await loseFirstReceipt(page, api);
  await picker.setInputFiles({
    name: 'empty.txt',
    mimeType: 'text/plain',
    buffer: Buffer.alloc(0)
  });
  await expect(files.getByRole('alert')).toContainText('not empty');
  await picker.setInputFiles(image);
  await lost.committed();
  await button(files, 'Retry upload').click();
  const download = link(files, 'Download ' + image.name);
  await expect(download).toBeVisible();
  lost.check();
  const list = await read<AttachmentPage>(page.request, api);
  expect(list.total).toBe(1);
  const endpoint = '/api/v1/attachments/' + list.items[0].id + '/content';
  await expect(download).toHaveAttribute('href', endpoint);
  const fetched = await viewer.request.get(endpoint + '?inline=true');
  expect(await fetched.body()).toEqual(png);
  expect(fetched.headers()['content-disposition']).toMatch(/^inline;/);
  await button(files, 'Preview ' + image.name).click();
  await expect
    .poll(() =>
      files
        .getByRole('img', { name: image.name })
        .evaluate((img: HTMLImageElement) => img.naturalWidth)
    )
    .toBe(1);
  await viewer.goto(path);
  await expect(link(viewer, 'Download ' + image.name)).toBeVisible();
  await expect(button(viewer, 'Attach a file')).toHaveCount(0);
  await expect(button(viewer, 'Remove ' + image.name)).toHaveCount(0);
  await button(files, 'Remove ' + image.name).click();
  await button(page, 'Cancel').click();
  await expect(download).toBeVisible();
  await button(files, 'Remove ' + image.name).click();
  await button(page, 'Remove file').click();
  await expect(download).toHaveCount(0);
  expect((await viewer.request.get(endpoint)).status()).toBe(404);
});

test('Pasted images persist as private references and survive in a previous version', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const doc = await createPage(page, p, 'Photo notes', 'Plan');
  const path = '/docs/' + doc.id;
  await page.goto(path);
  await button(page, 'Edit page').click();
  const input = textbox(page, 'Page body');
  await input.press('End');
  await input.evaluate(
    (el, bytes) => {
      const event = new ClipboardEvent('paste', {
        clipboardData: new DataTransfer(),
        bubbles: true,
        cancelable: true
      });
      const image = new File([new Uint8Array(bytes)], 'paste.png', { type: 'image/png' });
      event.clipboardData!.items.add(image);
      el.dispatchEvent(event);
    },
    [...png]
  );
  await expect(input.getByRole('img', { name: 'Attached image' })).toHaveAttribute(
    'src',
    /^\/api\/v1\/attachments\/.+\/content\?inline=true$/
  );
  await button(page, 'Save page').click();
  await expect(article(page).getByRole('img')).toHaveCount(1);
  const saved = await read<DocDetail>(page.request, path);
  const raw = JSON.stringify(saved.body);
  expect(raw).toContain('privateImage');
  expect(raw).not.toMatch(/data:|base64|blob:|https?:|src/);
  expect(saved.page.version).toBe(2);
  await write(page.request, 'PUT', path, {
    title: doc.title,
    body: body('No image now'),
    expectedVersion: 2
  });
  await page.reload();
  await expect(article(page)).toHaveText('No image now');
  await button(page, 'Remove paste.png').click();
  await button(page, 'Remove file').click();
  await expect(page.getByRole('alert')).toContainText('still referenced');
  await viewer.goto(path);
  await button(viewer, 'Versions').click();
  await viewer.getByRole('button', { name: /^Version 2\b/ }).click();
  const preview = viewer.getByRole('article', { name: 'Version content' });
  await expect(preview.getByRole('img')).toHaveCount(1);
  await expect
    .poll(() => preview.getByRole('img').evaluate((img: HTMLImageElement) => img.naturalWidth))
    .toBe(1);
  await expect(button(viewer, 'Restore version')).toHaveCount(0);
});

async function dropFile(
  target: import('@playwright/test').Locator,
  file: { name: string; mimeType: string; buffer: Buffer },
  coords?: { x: number; y: number }
) {
  return target.evaluate(
    async (el, { name, mimeType, bytes, coords }) => {
      const data = new DataTransfer();
      data.items.add(new File([new Uint8Array(bytes)], name, { type: mimeType }));
      const init: DragEventInit = {
        bubbles: true,
        cancelable: true,
        dataTransfer: data,
        clientX: coords?.x ?? 0,
        clientY: coords?.y ?? 0
      };
      const enter = new DragEvent('dragenter', init);
      el.dispatchEvent(enter);
      const over = new DragEvent('dragover', init);
      el.dispatchEvent(over);
      await new Promise(requestAnimationFrame);
      const editor = el.closest('[data-rich-editor]');
      const dragging = editor?.getAttribute('data-dragging') === 'true';
      const drop = new DragEvent('drop', init);
      el.dispatchEvent(drop);
      return {
        enterPrevented: enter.defaultPrevented,
        overPrevented: over.defaultPrevented,
        dropPrevented: drop.defaultPrevented,
        dragging
      };
    },
    { name: file.name, mimeType: file.mimeType, bytes: [...file.buffer], coords }
  );
}

test('Drag and drop inserts images and arbitrary files inline between text across description, comment and docs', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const issue = await p.create('Drop files here');
  const issuePath = '/issue/' + issue.key;
  await page.goto(issuePath);

  // Issue description: drop CSV and PNG between paragraphs so text / file / text is preserved.
  await button(page, 'Edit description').click();
  const description = textbox(page, 'Description');
  await description.fill('First');
  await description.press('Enter');
  await description.press('Enter');
  await description.pressSequentially('Second');
  const middle = await description.locator('p').nth(1).boundingBox();
  expect(middle).not.toBeNull();
  const csv = {
    name: 'desc-data.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from('a,b\n1,2\n')
  };
  const descDrop = await dropFile(description, csv, {
    x: middle!.x + 4,
    y: middle!.y + middle!.height / 2
  });
  expect(descDrop).toEqual({
    enterPrevented: true,
    overPrevented: true,
    dropPrevented: true,
    dragging: true
  });
  await expect(description.locator('p').nth(0)).toHaveText('First');
  await expect(description.locator('p').nth(1).locator('a.file-chip')).toContainText(
    'desc-data.csv'
  );
  await expect(description.locator('p').nth(2)).toHaveText('Second');

  await dropFile(
    description,
    { ...image, name: 'desc.png' },
    { x: middle!.x + 4, y: middle!.y + middle!.height / 2 }
  );
  await expect(description.getByRole('img', { name: 'Attached image' })).toHaveAttribute(
    'src',
    /^\/api\/v1\/attachments\/.+\/content\?inline=true$/
  );
  await button(page, 'Save description').click();
  await expect(page.locator('.description a.file-chip')).toContainText('desc-data.csv');
  await expect(page.locator('.description img.private-image')).toHaveCount(1);
  const files = page.getByRole('region', { name: 'Attachments' });
  await expect(link(files, 'Download desc.png')).toBeVisible();
  await expect(link(files, 'Download desc-data.csv')).toBeVisible();

  // Reload to confirm the inline file chip resolves from server metadata.
  await page.reload();
  await expect(page.locator('.description a.file-chip')).toContainText('desc-data.csv');
  await expect(page.locator('.description img.private-image')).toHaveCount(1);

  // Issue comment composer: drop TXT inline between text lines, then post.
  const comment = textbox(page, 'Comment');
  await comment.click();
  await comment.fill('Before');
  await comment.press('Enter');
  await comment.press('Enter');
  await comment.pressSequentially('After');
  const commentMiddle = await comment.locator('p').nth(1).boundingBox();
  expect(commentMiddle).not.toBeNull();
  const commentDrop = await dropFile(
    comment,
    { ...note, name: 'comment-note.txt' },
    { x: commentMiddle!.x + 4, y: commentMiddle!.y + commentMiddle!.height / 2 }
  );
  expect(commentDrop.dropPrevented).toBe(true);
  expect(commentDrop.dragging).toBe(true);
  await expect(comment.locator('p').nth(1).locator('a.file-chip')).toContainText(
    'comment-note.txt'
  );
  await button(page, 'Post comment').click();
  const postedComment = page.getByRole('group', { name: /Comment by/ });
  await expect(postedComment.locator('p').nth(0)).toHaveText('Before');
  await expect(postedComment.locator('p').nth(1).locator('a.file-chip')).toContainText(
    'comment-note.txt'
  );
  await expect(postedComment.locator('p').nth(2)).toHaveText('After');
  await expect(link(files, 'Download comment-note.txt')).toBeVisible();

  // Docs page editor: drop PNG (empty MIME type) and TXT inline between text lines.
  const doc = await createPage(page, p, 'Drop notes', 'Intro');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Edit page').click();
  const docBody = textbox(page, 'Page body');
  await docBody.fill('Intro');
  await docBody.press('Enter');
  await docBody.press('Enter');
  await docBody.pressSequentially('Outro');
  const docMiddle = await docBody.locator('p').nth(1).boundingBox();
  expect(docMiddle).not.toBeNull();
  const docDrop = await dropFile(
    docBody,
    { ...note, name: 'doc-note.txt' },
    { x: docMiddle!.x + 4, y: docMiddle!.y + docMiddle!.height / 2 }
  );
  expect(docDrop).toEqual({
    enterPrevented: true,
    overPrevented: true,
    dropPrevented: true,
    dragging: true
  });
  await expect(docBody.locator('p').nth(1).locator('a.file-chip')).toContainText('doc-note.txt');
  await dropFile(
    docBody,
    { ...image, name: 'doc.png', mimeType: '' },
    { x: docMiddle!.x + 4, y: docMiddle!.y + docMiddle!.height / 2 }
  );
  await expect(docBody.getByRole('img', { name: 'Attached image' })).toHaveAttribute(
    'src',
    /^\/api\/v1\/attachments\/.+\/content\?inline=true$/
  );
  await button(page, 'Save page').click();
  await expect(article(page).locator('p').nth(0)).toHaveText('Intro');
  await expect(article(page).locator('a.file-chip')).toContainText('doc-note.txt');
  await expect(article(page).getByRole('img')).toHaveCount(1);
  await expect(article(page).locator('p').nth(2)).toHaveText('Outro');
  const docFiles = page.getByRole('region', { name: 'Attachments' });
  await expect(link(docFiles, 'Download doc.png')).toBeVisible();
  await expect(link(docFiles, 'Download doc-note.txt')).toBeVisible();

  // Inline file references also protect the attachment from accidental deletion.
  await button(docFiles, 'Remove doc-note.txt').click();
  await button(page, 'Remove file').click();
  await expect(page.getByRole('alert')).toContainText('still referenced');

  // Unsaved target (Create issue dialog): refuse upload cleanly with guidance.
  await page.goto('/p/' + p.key + '/board');
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog');
  const createDrop = await dropFile(textbox(dialog, 'Description'), {
    ...image,
    name: 'unsaved.png'
  });
  expect(createDrop.dropPrevented).toBe(true);
  expect(createDrop.dragging).toBe(false);
  await expect(dialog.getByRole('alert')).toContainText('Save the page or issue before attaching');
});
