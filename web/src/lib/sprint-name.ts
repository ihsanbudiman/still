import type { IssueOptions } from './api/client';

// Escape the display prefix itself so a legal user name can never equal
// the label generated for a different sprint or a built-in destination.
export function sprintLabel(name: string) {
  const reserved = /^(?:backlog|current\s+sprint|all\s+work|unavailable(?:\s+sprint)?)$/i;
  return reserved.test(name) || /^sprint\s+“| · (?:Completed|Inherited)$/i.test(name)
    ? 'Sprint “' + name + '”'
    : name;
}

export function membershipLabel(sprints: IssueOptions['sprints'], id: string | null | undefined) {
  if (id === undefined) return 'From parent';
  if (id === null) return 'Backlog';
  const sprint = sprints.find((item) => item.id === id);
  if (!sprint) return 'Unavailable sprint';
  return sprintLabel(sprint.name) + (sprint.state === 'completed' ? ' · Completed' : '');
}
