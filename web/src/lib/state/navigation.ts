import { ChartGantt, LayoutList, List, SquareKanban } from '@lucide/svelte';
import BurndownIcon from '$lib/components/BurndownIcon.svelte';

export const views = [
  { id: 'board', name: 'Board', icon: SquareKanban },
  { id: 'backlog', name: 'Backlog', icon: LayoutList },
  { id: 'issues', name: 'All issues', icon: List },
  { id: 'timeline', name: 'Timeline', icon: ChartGantt },
  { id: 'burndown', name: 'Burndown', icon: BurndownIcon }
] as const;
export type View = (typeof views)[number]['id'] | 'docs' | 'agents' | 'inbox';
// Everyone on a project has at least one settings page.
export const settingsPath = (key: string, permissions: string[]) =>
  '/p/' + key + '/settings/' + (permissions.includes('project.manage') ? 'general' : 'agents');
export const viewPath = (key: string, view: View) =>
  view === 'inbox' ? '/inbox' : '/p/' + key + '/' + view;
export const validBoardId = (id: string) =>
  /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id);
export function boardPath(key: string, defaultId: string, id: string) {
  const base = viewPath(key, 'board');
  return id === defaultId ? base : base + '/' + encodeURIComponent(id);
}
export const myWork = (key: string) =>
  viewPath(key, 'board') + '?assignee=me&status=open&sprint=all';

export function parseIssueKey(value?: string | null) {
  const key = value?.toUpperCase();
  const parts = key?.match(/^([A-Z][A-Z0-9]{1,9})-([1-9]\d*)$/);
  if (!key || !parts || !Number.isSafeInteger(Number(parts[2]))) return;
  return { project: parts[1], number: Number(parts[2]), key };
}

// Allow only known application destinations, never an absolute/network URL.
export function returnPath(value: string | null) {
  if (!value || value.includes('#') || /[\r\n\t]/.test(value)) return '/';
  const path = value.split('?', 1)[0];
  const named = path.match(/^\/p\/[a-z][a-z0-9]{1,9}\/board\/([^/]+)$/i);
  if (
    (named && validBoardId(named[1])) ||
    path === '/' ||
    path === '/inbox' ||
    path === '/account' ||
    /^\/admin\/(general|people|roles|projects|fields|security|ai|tokens|github|agents|audit|operations)$/.test(
      path
    ) ||
    /^\/p\/[a-z][a-z0-9]{1,9}\/settings\/(general|board|github|agents|access|data)$/i.test(path) ||
    (path.startsWith('/docs/') && validBoardId(path.slice(6))) ||
    /^\/p\/[a-z][a-z0-9]{1,9}(?:\/(?:board|backlog|issues|timeline|burndown|docs|agents))?$/i.test(
      path
    ) ||
    /^\/issue\/[a-z][a-z0-9]{1,9}-[1-9]\d*$/i.test(path)
  )
    return value;
  return '/';
}

// Shallow page state is cleared on reload. Only traverse back when the entry
// immediately below the panel is the exact same filtered board.
export function previousPageMatches(url: URL): boolean {
  const { navigation } = window as Window & {
    navigation?: {
      currentEntry?: { index: number };
      entries(): { url?: string | null }[];
    };
  };
  const index = navigation?.currentEntry?.index ?? -1;
  return index > 0 && navigation?.entries()[index - 1]?.url === url.href;
}
