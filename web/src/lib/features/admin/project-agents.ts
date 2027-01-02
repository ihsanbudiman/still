import type { components } from '$lib/api/schema';

export type ProjectAgentSettings = components['schemas']['ProjectAgentSettings'];
export type ProjectAgentRepository = components['schemas']['ProjectAgentRepository'];
export type UpdateProjectAgentsInput = components['schemas']['UpdateProjectAgentsInput'];
export type ProjectAgentAutoPickup = components['schemas']['ProjectAgentAutoPickup'];
export type ProjectAgentAutoPickupInput = components['schemas']['ProjectAgentAutoPickupInput'];
export type AutoPickupBlockerMode = components['schemas']['AutoPickupBlockerMode'];
export type AutoPickupScopeKind = components['schemas']['AutoPickupScopeKind'];
export type AutoPickupScopeType = NonNullable<
  components['schemas']['ProjectAgentAutoPickup']['scopeType']
>;

export const INSTRUCTIONS_LIMIT = 10_000;
export const NOTES_LIMIT = 500;
export const DAILY_BUDGET_MAX_CENTS = 10_000_000;
/** The server does not start an agent on more repositories than this. */
export const REPOSITORY_LIMIT = 8;
/** Auto-pickup waits while this many sessions in the project are unfinished. */
export const CONCURRENT_CHOICES = [1, 2, 3, 4, 5];
/** Automatic review rounds before stopping the rework loop. */
export const REVIEW_ROUND_CHOICES = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
export const DEFAULT_MAX_REVIEW_ROUNDS = 3;
export const FAILURE_LIMIT_CHOICES = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
export const DEFAULT_FAILURE_LIMIT = 3;
export const PICKUP_DELAY_CHOICES = [
  { value: 0, label: 'Immediate' },
  { value: 60, label: '1 minute' },
  { value: 120, label: '2 minutes' },
  { value: 300, label: '5 minutes' },
  { value: 900, label: '15 minutes' },
  { value: 1800, label: '30 minutes' },
  { value: 3600, label: '1 hour' }
];
export const SCOPE_KINDS: { value: AutoPickupScopeKind; label: string }[] = [
  { value: 'all', label: 'All issues in column' },
  { value: 'type', label: 'Issue type' },
  { value: 'epic', label: 'Epic' },
  { value: 'assignee', label: 'Assignee' },
  { value: 'label', label: 'Label' }
];
export const SCOPE_TYPES: { value: AutoPickupScopeType; label: string }[] = [
  { value: 'story', label: 'Story' },
  { value: 'task', label: 'Task' },
  { value: 'bug', label: 'Bug' }
];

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
    mergeOnApprove: value.mergeOnApprove ?? false,
    failureLimit: value.failureLimit ?? DEFAULT_FAILURE_LIMIT,
    dailyBudgetCents: value.dailyBudgetCents ?? null,
    pickupDelaySeconds: value.pickupDelaySeconds ?? 0,
    scopeKind: value.scopeKind ?? 'all',
    scopeType: value.scopeType ?? null,
    scopeEpicId: value.scopeEpicId ?? null,
    scopeAssigneeId: value.scopeAssigneeId ?? null,
    scopeLabelId: value.scopeLabelId ?? null,
    activeSprintOnly: value.activeSprintOnly ?? false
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
    na.mergeOnApprove === nb.mergeOnApprove &&
    na.failureLimit === nb.failureLimit &&
    na.dailyBudgetCents === nb.dailyBudgetCents &&
    na.pickupDelaySeconds === nb.pickupDelaySeconds &&
    na.scopeKind === nb.scopeKind &&
    na.scopeType === nb.scopeType &&
    na.scopeEpicId === nb.scopeEpicId &&
    na.scopeAssigneeId === nb.scopeAssigneeId &&
    na.scopeLabelId === nb.scopeLabelId &&
    na.activeSprintOnly === nb.activeSprintOnly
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
  const failureLimit = value.failureLimit ?? DEFAULT_FAILURE_LIMIT;
  if (!FAILURE_LIMIT_CHOICES.includes(failureLimit))
    return 'Choose 1–10 consecutive failures before pausing.';
  const budget = value.dailyBudgetCents ?? null;
  if (
    budget !== null &&
    (!Number.isInteger(budget) || budget < 1 || budget > DAILY_BUDGET_MAX_CENTS)
  )
    return 'Choose a daily budget between 1 cent and $100,000.';
  const delay = value.pickupDelaySeconds ?? 0;
  if (!Number.isInteger(delay) || delay < 0 || delay > 86400)
    return 'Choose a pickup delay between 0 and 86,400 seconds.';
  const kind = value.scopeKind ?? 'all';
  if (!SCOPE_KINDS.some((item) => item.value === kind)) return 'Choose a valid auto-pickup scope.';
  if (kind === 'type' && !SCOPE_TYPES.some((item) => item.value === value.scopeType))
    return 'Choose story, task or bug for the auto-pickup scope.';
  if (kind === 'epic' && !value.scopeEpicId) return 'Choose an epic for the auto-pickup scope.';
  if (kind === 'assignee' && !value.scopeAssigneeId)
    return 'Choose a person for the auto-pickup scope.';
  if (kind === 'label' && !value.scopeLabelId) return 'Choose a label for the auto-pickup scope.';
  return '';
}

export function edited(
  draft: Draft,
  saved: Saved,
  repositories: ProjectAgentRepository[],
  canManageAutoPickup = true
) {
  return (
    draft.instructions.trim() !== saved.instructions ||
    editedNotes(draft, repositories).length > 0 ||
    (canManageAutoPickup && !autoPickupEqual(draft.autoPickup, saved.autoPickup))
  );
}

export function draftProblem(
  draft: Draft,
  settings: Pick<ProjectAgentSettings, 'repositories' | 'agents' | 'columns' | 'autoPickup'>,
  canManageAutoPickup = true
) {
  const { repositories } = settings;
  if (characters(draft.instructions.trim()) > INSTRUCTIONS_LIMIT)
    return 'Keep the project instructions within 10,000 characters.';
  const long = editedNotes(draft, repositories).find((n) => characters(n.notes) > NOTES_LIMIT);
  if (long) {
    const name = repositories.find((r) => r.id === long.id)?.fullName;
    return `Keep the description of ${name} within 500 characters.`;
  }
  if (!canManageAutoPickup) return '';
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
  expectedVersion: number,
  canManageAutoPickup = true
): UpdateProjectAgentsInput {
  return {
    instructions: draft.instructions.trim(),
    repositories: editedNotes(draft, settings.repositories),
    ...(canManageAutoPickup && !autoPickupEqual(draft.autoPickup, settings.autoPickup)
      ? { autoPickup: autoPickupInput(draft.autoPickup) }
      : {}),
    expectedVersion
  };
}

export function parseBudgetInput(text: string): { cents: number | null; error: string } {
  const cleaned = text.trim().replace(/[$,\s]/g, '');
  if (!cleaned) return { cents: null, error: '' };
  if (!/^\d+(?:\.\d{1,2})?$/.test(cleaned))
    return { cents: null, error: 'Enter a dollar amount like 25 or 12.50.' };
  const cents = Math.round(Number(cleaned) * 100);
  if (!Number.isFinite(cents) || cents < 1 || cents > DAILY_BUDGET_MAX_CENTS)
    return { cents: null, error: 'Choose a daily budget between $0.01 and $100,000.' };
  return { cents, error: '' };
}

export function budgetInputText(cents: number | null | undefined) {
  if (cents == null) return '';
  return (cents / 100).toFixed(2).replace(/\.00$/, '');
}

/** Query parameters for the preview endpoint from the draft auto-pickup settings. */
export function pickupPreviewQuery(value: ProjectAgentAutoPickupInput) {
  const normalized = autoPickupInput(value);
  const query = new URLSearchParams();
  query.set('enabled', String(normalized.enabled));
  query.set('blockerMode', normalized.blockerMode);
  query.set('maxConcurrent', String(normalized.maxConcurrent));
  query.set('maxReviewRounds', String(normalized.maxReviewRounds ?? DEFAULT_MAX_REVIEW_ROUNDS));
  query.set('mergeOnApprove', String(Boolean(normalized.mergeOnApprove)));
  query.set('failureLimit', String(normalized.failureLimit ?? DEFAULT_FAILURE_LIMIT));
  query.set('pickupDelaySeconds', String(normalized.pickupDelaySeconds ?? 0));
  query.set('activeSprintOnly', String(Boolean(normalized.activeSprintOnly)));
  const scopeKind = normalized.scopeKind ?? 'all';
  query.set('scopeKind', scopeKind);
  // Every nullable field is sent, with "" for cleared, so the preview never
  // falls back to a saved value the person just removed.
  const nullable = (key: string, value?: string | null) => query.set(key, value ?? '');
  nullable('agentId', normalized.agentId);
  nullable('columnId', normalized.columnId);
  nullable('inProgressColumnId', normalized.inProgressColumnId);
  nullable('reviewColumnId', normalized.reviewColumnId);
  nullable('doneColumnId', normalized.doneColumnId);
  nullable('reviewerAgentId', normalized.reviewerAgentId);
  nullable('scopeType', scopeKind === 'type' ? normalized.scopeType : null);
  nullable('scopeEpicId', scopeKind === 'epic' ? normalized.scopeEpicId : null);
  nullable('scopeAssigneeId', scopeKind === 'assignee' ? normalized.scopeAssigneeId : null);
  nullable('scopeLabelId', scopeKind === 'label' ? normalized.scopeLabelId : null);
  nullable(
    'dailyBudgetCents',
    normalized.dailyBudgetCents != null ? String(normalized.dailyBudgetCents) : null
  );
  return query;
}

/** Enabling auto-pickup or turning on auto-merge asks for a preview first. */
export function previewNeeded(
  saved: ProjectAgentAutoPickupInput,
  draft: ProjectAgentAutoPickupInput
) {
  const before = autoPickupInput(saved);
  const after = autoPickupInput(draft);
  if (!before.enabled && after.enabled) return true;
  return before.enabled && after.enabled && !before.mergeOnApprove && !!after.mergeOnApprove;
}

/** Where agents find the repository. Empty if they do not get it. */
export function folderLabel(repo: ProjectAgentRepository) {
  if (!repo.dirName) return '';
  return repo.dirName === '.' ? 'Project root' : repo.dirName + '/';
}
