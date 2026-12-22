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
