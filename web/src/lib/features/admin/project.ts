import type { Project, ProjectGrant } from '$lib/api/client';

// Lead eligibility uses the existing ACL, even in the same edit that would
// open a private project to the workspace.
export function eligibleLead(project: Project, grant: ProjectGrant) {
  return project.visibility === 'workspace' || grant.granted;
}

export function requiredGrant(project: Project, personId: string, actorId: string) {
  return project.visibility === 'private' && (personId === actorId || personId === project.lead.id);
}

export function personLabels(grants: ProjectGrant[]) {
  const counts = new Map<string, number>();
  for (const { person } of grants) counts.set(person.name, (counts.get(person.name) ?? 0) + 1);
  return ({ person }: ProjectGrant) =>
    counts.get(person.name) === 1 ? person.name : person.name + ' · ' + person.id.slice(0, 8);
}
