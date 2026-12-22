// Only synthetic identities from ci/seed.sh. Keep the cookie and test
// authenticator seed in the runner's private scratch directory, not its logs.
import assert from 'node:assert/strict';
import { createHash, createHmac, randomBytes, randomUUID } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { setTimeout as delay } from 'node:timers/promises';

const [phase, scratch] = process.argv.slice(2);
const { STILL_TEST_URL: base, STILL_E2E_PASSWORD: password } = process.env;
if (base !== 'http://127.0.0.1:18793' || !password || !scratch || !['freeze', 'later', 'recovery'].includes(phase)) {
  throw new Error('Use sh ci/restore.sh on an isolated stack.');
}
const { issue, path, original, content } = JSON.parse(await readFile(`${scratch}/attachment.json`, 'utf8'));
const stateFile = `${scratch}/proof.json`;
const frozen = 'Committed before the restore point';
const member = { email: 'member@still.test', password };
const admin = { email: 'admin@still.test', password };
let cookie;

async function api(path, status = 200, data, method = data ? 'POST' : 'GET') {
  const headers = { Origin: base };
  if (cookie) headers.Cookie = cookie;
  if (data) headers['Idempotency-Key'] = randomUUID();
  const multipart = data instanceof FormData;
  if (data && !multipart) headers['Content-Type'] = 'application/json';
  const response = await fetch(base + '/api/v1' + path, {
    method, headers, body: multipart ? data : JSON.stringify(data),
    redirect: 'error', signal: AbortSignal.timeout(20000)
  });
  assert.equal(response.status, status, `${method} ${path} returned ${response.status}`);
  if (response.headers.has('set-cookie')) cookie = response.headers.get('set-cookie').split(';')[0];
  if (response.headers.get('content-type')?.includes('application/json')) return response.json();
  return Buffer.from(await response.arrayBuffer());
}

// Still's enrollment uses an unpadded Base32 seed, 30s steps and six digits.
function code(secret, step) {
  const bits = [...secret].map(c => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('');
  const key = Buffer.from(bits.match(/.{8}/g).map(b => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(step));
  const mac = createHmac('sha1', key).update(counter).digest();
  const value = mac.readUInt32BE(mac[19] & 15) & 0x7fffffff;
  return String(value % 1000000).padStart(6, '0');
}

async function edit(expected, value) {
  await api('/issues/' + issue, 200, { changes: [{ field: 'title', expected, value }] }, 'PATCH');
  assert.equal((await api('/projects/FS/issues/1')).title, value);
}

const historyPath = `/issues/${issue}/history`;
const savedBody = {
  type: 'doc',
  content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Stored by WAL' }] }]
};
async function saveDescription(expectedBodyVersion, body) {
  await api(`/issues/${issue}/body`, 200, { expectedBodyVersion, body }, 'PUT');
}
if (phase === 'freeze') {
  await api('/auth/login', 200, member);
  const { secret } = await api('/me/security/setup', 200, { password });
  const step = Math.floor(Date.now() / 30000);
  await api('/me/security/confirm', 200, { password, code: code(secret, step) });
  cookie = undefined;
  await api('/auth/login', 202, member); // leave a pending challenge for revocation
  const me = await api('/auth/login', 200, admin);
  assert.equal(me.role, 'admin');
  await api('/admin/handoffs', 201, {
    kind: 'invite', role: 'viewer', email: 'invite@still.test',
    tokenDigest: createHash('sha256').update(randomBytes(32)).digest('hex')
  });
  await saveDescription(1, savedBody);
  await edit('Original issue', frozen);
  const history = await api(historyPath);
  assert.ok(history.items.some(row => row.changes.some(c => c.field === 'Title' && c.after === frozen)));
  if (!cookie) throw new Error('Missing pre-restore session.');
  await writeFile(stateFile, JSON.stringify({ cookie, me, history, secret, step }), { flag: 'wx', mode: 0o600 });
} else {
  const proof = JSON.parse(await readFile(stateFile, 'utf8'));
  cookie = proof.cookie;
  if (phase === 'later') {
    await edit(frozen, 'Committed AFTER the restore point');
    await saveDescription(2, { type: 'doc', content: [{ type: 'paragraph' }] });
  } else {
    await api('/me', 401);
    cookie = undefined;
    await api('/auth/login', 200, admin);
    const { sessionTag, ...restoredIdentity } = await api('/me');
    const { sessionTag: originalTag, ...originalIdentity } = proof.me;
    assert.ok(sessionTag && originalTag && sessionTag !== originalTag);
    assert.deepEqual(restoredIdentity, originalIdentity);
    const restored = await api('/projects/FS/issues/1');
    assert.equal(restored.title, frozen);
    assert.equal(restored.bodyVersion, 2);
    assert.equal(restored.description, 'Stored by WAL');
    assert.deepEqual(restored.body, savedBody);
    assert.deepEqual(await api(historyPath), proof.history);
    assert.deepEqual((await api(path)).items, [original]);
    assert.deepEqual(await api(content), await readFile(`${scratch}/blob`));
    await edit(frozen, 'Written on the recovered timeline');
    await saveDescription(2, { type: 'doc', content: [{ type: 'paragraph' }] });
    const data = new FormData();
    const bytes = Buffer.from('New private file after recovery.');
    data.append('file', new Blob([bytes], { type: 'text/plain' }), 'after.txt');
    const upload = await api(path, 201, data);
    assert.deepEqual(await api(`/attachments/${upload.id}/content`), bytes);

    // Authenticate with the enrolled factor, not a recovery code or a reused step.
    cookie = undefined;
    const { challenge } = await api('/auth/login', 202, member);
    const next = (proof.step + 1) * 30000 - Date.now();
    if (next > 0) await delay(next);
    await api('/auth/challenge', 200, { challenge, code: code(proof.secret, Math.floor(Date.now() / 30000)) });
    assert.equal((await api('/me')).role, 'member');
  }
}
console.log(`Restore API ${phase} passed.`);
