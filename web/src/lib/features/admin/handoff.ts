import type { DirectoryEntry, HandoffInput } from '$lib/api/client';

type Recipient = Omit<HandoffInput, 'tokenDigest'>;

export function recipient(
  entry: DirectoryEntry | undefined,
  email: string,
  role: string
): Recipient {
  if (!entry) return { kind: 'invite', email: email.trim().toLowerCase(), role };
  const { id, kind, userId } = entry;
  if (kind === 'joinRequest')
    return { kind: 'invite', email: entry.email, role: 'viewer', requestId: id };
  if (kind === 'invite')
    return { kind: 'invite', email: entry.email, role: entry.role, replacesId: id };
  if (!userId || (kind === 'member' && !entry.active)) throw new Error('Choose an active account.');
  const reset = { kind: 'reset', email: entry.email, role: '', userId };
  if (kind === 'member') return reset;
  if (kind === 'resetRequest') return { ...reset, requestId: id };
  if (kind === 'reset') return { ...reset, replacesId: id };
  throw new Error('Unknown directory entry.');
}

// Only input crosses the network. Hash the printable token (not its random
// bytes) to match redemption. Keep the link out of navigation and query state.
export async function prepareHandoff(target: Recipient, origin: string) {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  const token = btoa(String.fromCharCode(...bytes))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '');
  const hash = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token));
  const tokenDigest = Array.from(new Uint8Array(hash), (b) => b.toString(16).padStart(2, '0')).join(
    ''
  );
  const input: HandoffInput = { ...target, tokenDigest };
  return { input, link: origin + '/' + target.kind + '#' + token };
}
