// The isolated runner calls this before, during and after stopping Valkey.
// Each invocation signs in separately. Only synthetic report data is saved.
import { randomUUID } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { isDeepStrictEqual } from 'node:util';

const { STILL_TEST_URL: base, STILL_E2E_PASSWORD: password } = process.env;
const [phase, file] = process.argv.slice(2);
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(base) || !password || !file ||
    !['warm', 'outage', 'recovery'].includes(phase)) {
  throw new Error('Use make test-cache on the isolated stack.');
}
let cookie;
async function api(path, data, method = data ? 'POST' : 'GET') {
  const headers = { Origin: base };
  if (cookie) headers.Cookie = cookie;
  if (data) {
    headers['Content-Type'] = 'application/json';
    headers['Idempotency-Key'] = randomUUID();
  }
  const response = await fetch(base + '/api/v1' + path, {
    method, headers, body: data ? JSON.stringify(data) : undefined,
    redirect: 'error', signal: AbortSignal.timeout(5000)
  });
  if (!response.ok) throw new Error(method + ' ' + path + ' returned ' + response.status);
  if (!cookie) {
    cookie = response.headers.get('set-cookie')?.split(';')[0];
    if (!cookie) throw new Error('The test session was not established.');
  }
  return response.json();
}

const owner = await api('/auth/login', { email: 'admin@still.test', password });
const directory = '/projects/VC/issue-options';
const report = async (id) => [
  await api(directory),
  await api('/sprints/' + id + '/burndown?unit=points'),
  await api('/sprints/' + id + '/burndown?unit=issues')
];

let expected, id;
if (phase === 'warm') {
  await api('/projects', { key: 'VC', name: 'Valkey rehearsal', visibility: 'private', leadId: owner.user.id });
  const { columns } = await api(directory);
  const date = new Date().toISOString().slice(0, 10);
  const fields = { name: 'Test sprint', goal: '', timezone: 'UTC', nonWorkingDays: [], startDate: date, endDate: date };
  const sprint = await api('/projects/VC/sprints', fields);
  id = sprint.id;
  const card = await api('/projects/VC/issues', { title: 'Sample', columnId: columns[0].id, points: 3, sprintId: id });
  const active = await api('/sprints/' + id + '/start', {
    ...fields, expectedVersion: sprint.version, expectedProjectRevision: (await api(directory)).project.revision
  });
  const before = await report(id);
  if (before[1].totals.remaining !== 3 || before[2].totals.remaining !== 1) throw new Error('Incorrect baseline.');
  await api('/issues/' + card.id, { changes: [{ field: 'points', expected: 3, value: 5 }] }, 'PATCH');
  const changed = await report(id);
  if (changed[1].totals.remaining !== 5 || changed[1].totals.scopeChange !== 2 ||
      changed[2].totals.remaining !== 1 || changed[2].events.length !== 1) {
    throw new Error('The old report outlived its project revision.');
  }
  await api('/sprints/' + id + '/complete', {
    expectedVersion: active.version, expectedProjectRevision: changed[0].project.revision, carryToSprintId: null
  });
  expected = await report(id);
  if (expected[1].sprint.state !== 'completed' || expected[1].totals.remaining !== 5 ||
      expected[2].totals.remaining !== 1) throw new Error('The completed report changed during carry.');
  await writeFile(file, JSON.stringify({ id, expected }), { flag: 'wx', mode: 0o600 });
} else {
  ({ id, expected } = JSON.parse(await readFile(file, 'utf8')));
}
for (let attempt = 0; attempt < 2; attempt++) {
  if (!isDeepStrictEqual(await report(id), expected)) {
    throw new Error('Configuration or report differed during ' + phase);
  }
}
console.log('Valkey ' + phase + ' passed for configuration and both report units.');
