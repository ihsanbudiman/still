// Session changes are sent concurrently so the server still decides which
// operation wins. A verifier waits for cookie delivery across this origin,
// then releases the lock before doing any network read.
const lockName = 'still.account-change';
const localChanges = new Set<AbortSignal>();

export class PendingAccountChange extends Error {
  constructor() {
    super('An account change is still pending. Check your session again.');
  }
}

export async function sendAccountChange(send: () => Promise<Response>, signal?: AbortSignal) {
  const locks = globalThis.navigator?.locks;
  if (locks) return locks.request(lockName, { mode: 'shared', signal }, send);

  // No Web Locks (e.g. a non-browser client). Same-tab work can still wait.
  const done = new AbortController();
  localChanges.add(done.signal);
  try {
    return await send();
  } finally {
    localChanges.delete(done.signal);
    done.abort();
  }
}

export async function waitForAccountChanges(signal: AbortSignal) {
  signal.throwIfAborted();
  const locks = globalThis.navigator?.locks;
  if (locks) {
    await locks.request(lockName, { mode: 'exclusive', signal }, () => {});
    return;
  }
  while (localChanges.size) {
    const settled = AbortSignal.any([signal, ...localChanges]);
    await new Promise<void>((resolve) => {
      settled.addEventListener('abort', () => resolve(), { once: true });
    });
    signal.throwIfAborted();
  }
}
