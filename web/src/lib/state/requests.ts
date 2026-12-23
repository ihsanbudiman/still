import { ApiError, PreviousSessionError } from '$lib/api/client';

export function unauthorized(error: unknown) {
  return error instanceof ApiError && error.status === 401;
}

export function failure(error: unknown) {
  if (error instanceof PreviousSessionError) return error.message;
  return error instanceof ApiError
    ? error.body.message
    : 'Could not reach Still. Check your connection and try again.';
}

export function retryable(error: unknown) {
  return !(error instanceof ApiError) || error.status >= 500 || [408, 429].includes(error.status);
}

export function newRetryKey() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0')
  ).join('');
}

// One instance per form or move. Retain only the last attempted request, never
// a global body-to-key map: creating two identical issues can be intentional.
export function retryKeys() {
  let previous = '';
  let key = '';
  return (target: string, body: object) => {
    const request = JSON.stringify([target, body]);
    if (previous !== request) {
      key = newRetryKey();
      previous = request;
    }
    return key;
  };
}
