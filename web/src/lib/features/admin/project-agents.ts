import type { components } from '$lib/api/schema';

export type ProjectAgentSettings = components['schemas']['ProjectAgentSettings'];
export type ProjectAgentRepository = components['schemas']['ProjectAgentRepository'];
export type UpdateProjectAgentsInput = components['schemas']['UpdateProjectAgentsInput'];

export const INSTRUCTIONS_LIMIT = 10_000;
export const NOTES_LIMIT = 500;
/** The server does not start an agent on more repositories than this. */
export const REPOSITORY_LIMIT = 8;

/** What the person typed. A repository that is not in notes keeps its saved text. */
export type Draft = { instructions: string; notes: Record<string, string> };

// Same as the server: characters, not UTF-16 units, and notes on one line.
export const characters = (text: string) => Array.from(text).length;
export const oneLine = (text: string) => text.trim().split(/\s+/).join(' ');

/** Empty until the text comes close to its limit. */
export function remaining(text: string, limit: number) {
  const left = limit - characters(text.trim());
  if (left > limit / 10) return '';
  const count = Math.abs(left).toLocaleString('en');
  const unit = Math.abs(left) === 1 ? 'character' : 'characters';
  return left < 0 ? `${count} ${unit} over the limit` : `${count} ${unit} left`;
}

export function editedNotes(draft: Draft, repositories: ProjectAgentRepository[]) {
  return repositories.flatMap(({ id, notes }) =>
    draft.notes[id] !== undefined && oneLine(draft.notes[id]) !== notes
      ? [{ id, notes: oneLine(draft.notes[id]) }]
      : []
  );
}

/** saved is the instructions text that the draft started from. */
export function edited(draft: Draft, saved: string, repositories: ProjectAgentRepository[]) {
  return draft.instructions.trim() !== saved || editedNotes(draft, repositories).length > 0;
}

export function draftProblem(draft: Draft, repositories: ProjectAgentRepository[]) {
  if (characters(draft.instructions.trim()) > INSTRUCTIONS_LIMIT)
    return 'Keep the project instructions within 10,000 characters.';
  const long = editedNotes(draft, repositories).find((n) => characters(n.notes) > NOTES_LIMIT);
  if (!long) return '';
  const name = repositories.find((r) => r.id === long.id)?.fullName;
  return `Keep the description of ${name} within 500 characters.`;
}

/** Only edited descriptions are sent. The server keeps the others. */
export function updateInput(
  draft: Draft,
  settings: ProjectAgentSettings,
  expectedVersion: number
): UpdateProjectAgentsInput {
  return {
    instructions: draft.instructions.trim(),
    repositories: editedNotes(draft, settings.repositories),
    expectedVersion
  };
}

/** Where agents find the repository. Empty if they do not get it. */
export function folderLabel(repo: ProjectAgentRepository) {
  if (!repo.dirName) return '';
  return repo.dirName === '.' ? 'Project root' : repo.dirName + '/';
}
