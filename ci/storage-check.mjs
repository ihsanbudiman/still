import { randomUUID } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

const { STILL_TEST_URL: base, STILL_E2E_PASSWORD: password } = process.env;
const [phase, file] = process.argv.slice(2);
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(base) || !password || !file ||
    !['warm', 'outage', 'recovery'].includes(phase)) {
  throw new Error('Use make test-dependencies on an isolated stack.');
}

let cookie;
async function api(path, expected, data, key = randomUUID(), method = data ? 'POST' : 'GET') {
  const headers = { Origin: base };
  if (cookie) headers.Cookie = cookie;
  if (data) headers['Idempotency-Key'] = key;
  const multipart = data instanceof FormData;
  if (data && !multipart) headers['Content-Type'] = 'application/json';
  const response = await fetch(base + '/api/v1' + path, {
    method, headers, body: multipart ? data : JSON.stringify(data),
    redirect: 'error', signal: AbortSignal.timeout(20000)
  });
  assert.equal(response.status, expected, method + ' ' + path + ' returned ' + response.status);
  if (!cookie) {
    cookie = response.headers.get('set-cookie')?.split(';')[0];
    if (!cookie) throw new Error('The test session was not established.');
  }
  if (response.headers.get('content-type')?.includes('application/json')) return response.json();
  return response.text();
}

const owner = await api('/auth/login', 200, { email: 'admin@still.test', password });
const project = '/projects/FS';
const sample = 'A private synthetic attachment.';
function upload(path, key, status) {
  const data = new FormData();
  data.append('file', new Blob([sample], { type: 'text/plain' }), 'sample.txt');
  return api(path, status, data, key);
}
if (phase === 'warm') {
  await api('/projects', 201, { key: 'FS', name: 'Storage test', visibility: 'private', leadId: owner.user.id });
  const { columns } = await api(project + '/issue-options', 200);
  const issue = await api(project + '/issues', 201, { title: 'Original issue', columnId: columns[0].id });
  const path = '/issues/' + issue.id + '/attachments';
  const key = randomUUID();
  const original = await upload(path, key, 201);
  const content = '/attachments/' + original.id + '/content';
  assert.equal(await api(content, 200), sample);
  await writeFile(file, JSON.stringify({ key, issue: issue.id, path, original, content, retry: randomUUID() }),
    { flag: 'wx', mode: 0o600 });
} else {
  const { key, issue, path, original, content, retry } = JSON.parse(await readFile(file, 'utf8'));
  if (phase === 'outage') {
    assert.equal((await api(content, 503)).code, 'storage_unavailable');
    assert.deepEqual(await upload(path, key, 201), original);
    assert.equal((await upload(path, retry, 503)).code, 'storage_unavailable');
    await api('/issues/' + issue, 200, {
      changes: [{ field: 'title', expected: 'Original issue', value: 'Edited during outage' }]
    }, randomUUID(), 'PATCH');
    assert.equal((await api(path, 200)).total, 1);
  } else {
    assert.equal((await api(project + '/issues/1', 200)).title, 'Edited during outage');
    assert.equal(await api(content, 200), sample);
    const recovered = await upload(path, retry, 201);
    assert.deepEqual(await upload(path, retry, 201), recovered);
    assert.equal((await api(path, 200)).total, 2);
    const target = '/attachments/' + recovered.id;
    await api(target, 200, {}, randomUUID(), 'DELETE');
    await api(target + '/content', 404);
    assert.equal((await api(path, 200)).total, 1);
  }
}
console.log('Private storage ' + phase + ' passed.');
