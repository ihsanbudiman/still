// The bootstrap script scrubs private fragments before SvelteKit reads the URL.
type HandoffWindow = Window & { stillHandoff?: { path: string; token: string } };

export function takeHandoff(kind: 'invite' | 'reset' | 'join') {
  const boot = window as HandoffWindow;
  const value = boot.stillHandoff;
  delete boot.stillHandoff;
  if (kind === 'join' || !value || value.path.replace(/\/$/, '') !== '/' + kind) return;
  return value.token;
}
