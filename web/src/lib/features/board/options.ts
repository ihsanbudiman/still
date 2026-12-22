import type { IssueType, Priority } from '$lib/api/client';

export const types: IssueType[] = ['task', 'story', 'bug'];
export const allTypes: IssueType[] = [...types, 'epic', 'subtask'];
export const priorities: Priority[] = ['lowest', 'low', 'medium', 'high', 'highest'];

export function label(value: string) {
  if (value === 'subtask') return 'Sub-task';
  return value[0].toUpperCase() + value.slice(1);
}
