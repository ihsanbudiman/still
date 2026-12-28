import type { components } from '$lib/api/schema';

export type ProjectAgentSettings = components['schemas']['ProjectAgentSettings'];
export type ProjectAgentRepository = components['schemas']['ProjectAgentRepository'];
export type UpdateProjectAgentsInput = components['schemas']['UpdateProjectAgentsInput'];
export type ProjectAgentAutoPickup = components['schemas']['ProjectAgentAutoPickup'];
export type ProjectAgentAutoPickupInput = components['schemas']['ProjectAgentAutoPickupInput'];
export type AutoPickupBlockerMode = components['schemas']['AutoPickupBlockerMode'];

export const INSTRUCTIONS_LIMIT = 10_000;
export const NOTES_LIMIT = 500;
/** The server does not start an agent on more repositories than this. */
export const REPOSITORY_LIMIT = 8;
/** Auto-pickup waits while this many sessions in the project are unfinished. */
export const CONCURRENT_CHOICES = [1, 2, 3, 4, 5];
/** Automatic review rounds before stopping the rework loop. */
export const REVIEW_ROUND_CHOICES = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
export const DEFAULT_MAX_REVIEW_ROUNDS = 3;

export const BLOCKER_MODES: Record<AutoPickupBlockerMode, { label: string; hint: string }> = {
  done_column: {
    label: 'In a done column (recommended)',
    hint: 'The next agent starts from the base branch, with the merged work of the blockers.'
  },
  session_done: {
    label: 'Agent session is done',
    hint: 'The next agent can start before people review the blocker. It then builds on the unmerged branch, and its pull request targets that branch.'
  }
};

/** What the person typed. A repository that is not in notes keeps its saved text. */
export type Draft = {
  instructions: string;
  notes: Record<string, string>;
  autoPickup: ProjectAgentAutoPickupInput;
};
/** What the draft started from. */
export type Saved = Pick<Draft, 'instructions' | 'autoPickup'>;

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

/** Only what people choose, without who saved it and when. */
export function autoPickupInput(value: ProjectAgentAutoPickupInput): ProjectAgentAutoPickupInput {
  return {
    enabled: value.enabled,
    agentId: value.agentId ?? null,
    columnId: value.columnId ?? null,
    inProgressColumnId: value.inProgressColumnId ?? null,
    reviewColumnId: value.reviewColumnId ?? null,
    doneColumnId: value.doneColumnId ?? null,
    reviewerAgentId: value.reviewerAgentId ?? null,
    maxConcurrent: value.maxConcurrent,
    blockerMode: value.blockerMode,
    maxReviewRounds: value.maxReviewRounds ?? DEFAULT_MAX_REVIEW_ROUNDS,
    mergeOnApprove: value.mergeOnApprove ?? false
  };
}

export function autoPickupEqual(a: ProjectAgentAutoPickupInput, b: ProjectAgentAutoPickupInput) {
  const na = autoPickupInput(a);
  const nb = autoPickupInput(b);
  return (
    na.enabled === nb.enabled &&
    na.agentId === nb.agentId &&
    na.columnId === nb.columnId &&
    na.inProgressColumnId === nb.inProgressColumnId &&
    na.reviewColumnId === nb.reviewColumnId &&
    na.doneColumnId === nb.doneColumnId &&
    na.reviewerAgentId === nb.reviewerAgentId &&
    na.maxConcurrent === nb.maxConcurrent &&
    na.blockerMode === nb.blockerMode &&
    na.maxReviewRounds === nb.maxReviewRounds &&
    na.mergeOnApprove === nb.mergeOnApprove
  );
}

/** Agents never start on issues that are already done. */
export function eligiblePickupColumns(columns: ProjectAgentSettings['columns']) {
  return columns.filter((column) => column.category !== 'done');
}

export function eligibleDoneColumns(columns: ProjectAgentSettings['columns']) {
  return columns.filter((column) => column.category === 'done');
}

/** Suggest standard workflow columns when enabling reviewer automation. */
export function suggestReviewColumns(
  columns: ProjectAgentSettings['columns'],
  current: ProjectAgentAutoPickupInput
): Partial<ProjectAgentAutoPickupInput> {
  const open = eligiblePickupColumns(columns);
  const done = eligibleDoneColumns(columns);
  const patch: Partial<ProjectAgentAutoPickupInput> = {};

  const pickByName = (
    list: ProjectAgentSettings['columns'],
    re: RegExp,
    exclude: (string | null | undefined)[]
  ) => list.find((c) => !exclude.includes(c.id) && re.test(c.name))?.id ?? null;

  let inProgress = current.inProgressColumnId ?? null;
  if (!inProgress) {
    inProgress =
      pickByName(open, /in\s*progress|doing|working/i, [
        current.columnId,
        current.reviewColumnId
      ]) ??
      open.find(
        (c) =>
          c.category === 'active' && c.id !== current.columnId && c.id !== current.reviewColumnId
      )?.id ??
      null;
    if (inProgress) patch.inProgressColumnId = inProgress;
  }

  let review = current.reviewColumnId ?? null;
  if (!review) {
    review =
      pickByName(open, /review|qa|verify/i, [current.columnId, inProgress]) ??
      open.find((c) => c.category === 'active' && c.id !== current.columnId && c.id !== inProgress)
        ?.id ??
      null;
    if (review) patch.reviewColumnId = review;
  }

  if (!current.doneColumnId && done.length) {
    patch.doneColumnId = done[0].id;
  }

  return patch;
}

export function autoPickupProblem(
  value: ProjectAgentAutoPickupInput,
  { agents, columns }: Pick<ProjectAgentSettings, 'agents' | 'columns'>
) {
  const open = eligiblePickupColumns(columns);
  const done = eligibleDoneColumns(columns);
  if (value.enabled && !value.agentId) return 'Choose an agent for auto-pickup.';
  if (value.agentId && !agents.some((agent) => agent.id === value.agentId))
    return 'The auto-pickup agent may not work in this project. Choose another one.';
  if (value.enabled && !value.columnId) return 'Choose a column for auto-pickup.';
  if (value.columnId && !open.some((c) => c.id === value.columnId))
    return 'The auto-pickup column is not available. Choose another one.';
  if (value.inProgressColumnId && !open.some((c) => c.id === value.inProgressColumnId))
    return 'The in-progress column is not available. Choose another one.';
  if (value.reviewColumnId && !open.some((c) => c.id === value.reviewColumnId))
    return 'The review column is not available. Choose another one.';
  if (value.reviewColumnId && value.columnId && value.reviewColumnId === value.columnId)
    return 'Choose a different column for review than the pickup column.';
  if (
    value.reviewColumnId &&
    value.inProgressColumnId &&
    value.reviewColumnId === value.inProgressColumnId
  )
    return 'Choose a different column for review than the in-progress column.';
  if (value.doneColumnId && !done.some((c) => c.id === value.doneColumnId))
    return 'Choose a done column of this project.';
  if (value.reviewerAgentId && !agents.some((agent) => agent.id === value.reviewerAgentId))
    return 'The reviewer agent may not work in this project. Choose another one.';
  if (
    value.reviewerAgentId &&
    (!value.inProgressColumnId || !value.reviewColumnId || !value.doneColumnId)
  )
    return 'Choose in-progress, review, and done columns to enable automatic code review.';
  return '';
}

export function edited(draft: Draft, saved: Saved, repositories: ProjectAgentRepository[]) {
  return (
    draft.instructions.trim() !== saved.instructions ||
    editedNotes(draft, repositories).length > 0 ||
    !autoPickupEqual(draft.autoPickup, saved.autoPickup)
  );
}

export function draftProblem(
  draft: Draft,
  settings: Pick<ProjectAgentSettings, 'repositories' | 'agents' | 'columns' | 'autoPickup'>
) {
  const { repositories } = settings;
  if (characters(draft.instructions.trim()) > INSTRUCTIONS_LIMIT)
    return 'Keep the project instructions within 10,000 characters.';
  const long = editedNotes(draft, repositories).find((n) => characters(n.notes) > NOTES_LIMIT);
  if (long) {
    const name = repositories.find((r) => r.id === long.id)?.fullName;
    return `Keep the description of ${name} within 500 characters.`;
  }
  // It is not sent when nobody changed it, so it cannot be in the way either.
  return autoPickupEqual(draft.autoPickup, settings.autoPickup)
    ? ''
    : autoPickupProblem(draft.autoPickup, settings);
}

/**
 * Only edited descriptions are sent, and auto-pickup only when it changed. The
 * server keeps the others. Whoever sends auto-pickup becomes the person that its
 * sessions are recorded under, which editing the instructions must not do.
 */
export function updateInput(
  draft: Draft,
  settings: ProjectAgentSettings,
  expectedVersion: number
): UpdateProjectAgentsInput {
  return {
    instructions: draft.instructions.trim(),
    repositories: editedNotes(draft, settings.repositories),
    ...(autoPickupEqual(draft.autoPickup, settings.autoPickup)
      ? {}
      : { autoPickup: autoPickupInput(draft.autoPickup) }),
    expectedVersion
  };
}

/** Where agents find the repository. Empty if they do not get it. */
export function folderLabel(repo: ProjectAgentRepository) {
  if (!repo.dirName) return '';
  return repo.dirName === '.' ? 'Project root' : repo.dirName + '/';
}
