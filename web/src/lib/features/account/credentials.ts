import { ApiError, type Me } from '$lib/api/client';
import { failure } from '$lib/state/requests';

// Match Go's rune count and UTF-8 byte limit. Do not trim or normalize the
// password sent to the server, including leading and trailing whitespace.
export function passwordProblem(password: string, confirmation: string) {
  if (!password.trim() || Array.from(password).length < 12)
    return 'Use at least 12 characters, not just spaces.';
  if (new TextEncoder().encode(password).length > 1024)
    return 'Use a shorter password (at most 1024 bytes).';
  return password === confirmation ? '' : 'The new passwords do not match.';
}

// A canonical unpadded base64url encoding of 32 bytes has two zero pad bits.
export function validHandoff(token: string) {
  return /^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(token);
}

export function proofLifetime(expiresAt: string, now = Date.now()) {
  const remaining = Date.parse(expiresAt) - now;
  return remaining > 0 ? Math.min(remaining, 5 * 60_000) : 0;
}

// A rotation can keep the same user and permissions but invalidate the entire kit.
export function sameSession(owner: Me, tag: string | undefined, current: Me) {
  return (
    !!tag &&
    tag === current.sessionTag &&
    owner.user.id === current.user.id &&
    owner.workspace.id === current.workspace.id
  );
}

export function inForeground() {
  return document.visibilityState === 'visible' && document.hasFocus();
}

// Always notify, even for consecutive focus events: a cookie may have changed
// without an intervening blur (e.g. a restored page or another window).
export function watchForeground(change: (active: boolean) => void) {
  const check = () => change(inForeground());
  const hide = () => change(false);
  window.addEventListener('blur', hide);
  window.addEventListener('pagehide', hide);
  window.addEventListener('focus', check);
  window.addEventListener('pageshow', check);
  document.addEventListener('visibilitychange', check);
  check();
  return () => {
    window.removeEventListener('blur', hide);
    window.removeEventListener('pagehide', hide);
    window.removeEventListener('focus', check);
    window.removeEventListener('pageshow', check);
    document.removeEventListener('visibilitychange', check);
  };
}

export function credentialFailure(error: unknown) {
  if (error instanceof ApiError && error.status === 429)
    return 'Too many attempts. Wait a minute and try again.';
  return failure(error);
}

// Leave secrets in uncontrolled inputs only until submission, never in a
// store or a mutation cache. Clear unfinished entries on navigation too.
export function clearSecrets(form: HTMLFormElement) {
  for (const input of form.querySelectorAll<HTMLInputElement>(
    'input[type=password], input[name=code]'
  ))
    input.value = '';
}

export function privateForm(form: HTMLFormElement) {
  const clear = () => clearSecrets(form);
  window.addEventListener('pagehide', clear);
  return () => {
    window.removeEventListener('pagehide', clear);
    clear();
  };
}
