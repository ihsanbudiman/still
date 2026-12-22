import { ChartGantt, ChartLine, LayoutList, List, SquareKanban } from '@lucide/svelte';

export const views = [
  { id: 'board', name: 'Board', icon: SquareKanban },
  { id: 'backlog', name: 'Backlog', icon: LayoutList },
  { id: 'issues', name: 'All issues', icon: List },
  { id: 'timeline', name: 'Timeline', icon: ChartGantt },
  { id: 'burndown', name: 'Burndown', icon: ChartLine }
] as const;
export type View = (typeof views)[number]['id'];
export const viewPath = (view: View) => '/p/WR/' + view;
export const myWork = viewPath('board') + '?assignee=me&status=open&sprint=all';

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
