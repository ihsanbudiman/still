import type { Person, Project, ProjectGrant } from '$lib/api/client';

// Lead eligibility uses the existing ACL, even in the same edit that would
// open a private project to the workspace.
export function eligibleLead(project: Project, grant: ProjectGrant) {
  return project.visibility === 'workspace' || grant.granted;
}

export function requiredGrant(project: Project, personId: string, actorId: string) {
  return project.visibility === 'private' && (personId === actorId || personId === project.lead.id);
}

// Use the same reference beside the email in People and in permission
// controls. A short prefix collision requires the full account ID.
export function personLabels(people: Person[]) {
  const prefixes = new Map<string, number>();
  for (const { id } of people) {
    const prefix = id.slice(0, 8);
    prefixes.set(prefix, (prefixes.get(prefix) ?? 0) + 1);
  }
  return ({ name, id }: Person) => {
    const prefix = id.slice(0, 8);
    return name + ' · ' + (prefixes.get(prefix) === 1 ? prefix : id);
  };
}
