import type { Person, Project, ProjectGrant, ProjectSettings } from '$lib/api/client';

export const visibilities = [
  { value: 'workspace', label: 'Workspace' },
  { value: 'private', label: 'Private' }
];

// Creating an issue advances the same revision used by project settings.
// Only carry an unfinished form forward when its settings and access are unchanged.
export function unchangedSettings(original: ProjectSettings, next: ProjectSettings) {
  const a = original.project;
  const b = next.project;
  if (
    a.id !== b.id ||
    a.key !== b.key ||
    a.defaultBoardId !== b.defaultBoardId ||
    a.name !== b.name ||
    a.color !== b.color ||
    a.visibility !== b.visibility ||
    a.lead.id !== b.lead.id ||
    b.revision < a.revision ||
    original.people.length !== next.people.length
  )
    return false;
  const grants = new Map(next.people.map((entry) => [entry.person.id, entry]));
  return original.people.every(({ person, role, granted }) => {
    const other = grants.get(person.id);
    return other?.person.name === person.name && other.role === role && other.granted === granted;
  });
}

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

// Native select options collapse whitespace. Keep an account reference when
// the project lead would otherwise be indistinguishable from another person.
export function leadLabels(people: Person[]) {
  const key = (name: string) => name.normalize('NFKC').trim().replace(/\s+/g, ' ').toLowerCase();
  const labels = personLabels(people);
  const names = new Map<string, number>();
  for (const { name } of people) names.set(key(name), (names.get(key(name)) ?? 0) + 1);
  return (person: Person) => (names.get(key(person.name)) === 1 ? person.name : labels(person));
}
