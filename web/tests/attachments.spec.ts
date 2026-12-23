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
  expect((await upload({ ...image, buffer: Buffer.from('no image') }, randomUUID())).status()).toBe(
    400
  );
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
