import {
  completeSprint,
  createSprint,
  deleteSprint,
  startSprint,
  updateSprint,
  type Sprint,
  type SprintFields
} from '$lib/api/client';
import type { Group } from './planning';

export const titles = {
  create: 'Create sprint',
  edit: 'Edit sprint',
  start: 'Start sprint',
  complete: 'Complete sprint',
  delete: 'Delete sprint'
};
export type Action = keyof typeof titles;

export type Proposal = {
  action: Action;
  original?: Sprint;
  revision: number;
  fields: SprintFields;
  carryToSprintId: string | null;
  impact: { count: number; done: number; points: number };
};

export function today(timeZone: string, now = new Date()) {
  return new Intl.DateTimeFormat('sv-SE', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    timeZone
  }).format(now);
}

export function endOfWeeks(start: string, weeks: number) {
  const date = new Date(start + 'T00:00:00Z');
  date.setUTCDate(date.getUTCDate() + weeks * 7 - 1);
  return date.toISOString().slice(0, 10);
}

export function proposal(action: Action, revision: number, group?: Group): Proposal {
  const original = group?.sprint;
  const timezone = original?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  const fields: SprintFields = {
    name: original?.name ?? '',
    goal: original?.goal ?? '',
    startDate: original?.startDate ?? null,
    endDate: original?.endDate ?? null,
    timezone,
    nonWorkingDays: original?.nonWorkingDays ?? [6, 7]
  };
  if (action === 'start' && !fields.startDate) {
    fields.startDate = today(timezone);
    fields.endDate = endOfWeeks(fields.startDate, 2);
  }
  return {
    action,
    original,
    revision,
    fields,
    carryToSprintId: null,
    impact: { count: group?.cards.length ?? 0, done: group?.done ?? 0, points: group?.points ?? 0 }
  };
}

// Only carry intentional changes across an explicit review. Keep concurrent
// changes to untouched fields and respect newly frozen calendar settings.
export function review(previous: Proposal, revision: number, group: Group, effective: boolean) {
  const next = proposal(previous.action, revision, group);
  const original = previous.original!;
  const fields = next.fields;
  for (const key of Object.keys(fields) as (keyof SprintFields)[]) {
    if (
      group.sprint?.state === 'active' &&
      (key === 'timezone' || key === 'nonWorkingDays' || (effective && key === 'startDate'))
    )
      continue;
    if (JSON.stringify(previous.fields[key]) !== JSON.stringify(original[key]))
      Object.assign(fields, { [key]: previous.fields[key] });
  }
  next.carryToSprintId = previous.carryToSprintId;
  return next;
}

export function problems(form: Proposal, sprints: Sprint[], effective: boolean) {
  const { action, fields, original, carryToSprintId } = form;
  if (action === 'delete') return '';
  if (action === 'complete') {
    if (!effective) return 'The scheduled sprint has not started yet.';
    return carryToSprintId &&
      !sprints.some((s) => s.state === 'planned' && s.id === carryToSprintId)
      ? 'Destination is unavailable. Choose a planned sprint or Backlog.'
      : '';
  }
  if (action === 'start') {
    if (!form.impact.count) return 'Add an issue before starting this sprint.';
    if (sprints.some((s) => s.state === 'active')) return 'Complete the active sprint first.';
  }
  const { startDate, endDate } = fields;
  if (
    !!startDate !== !!endDate ||
    ((!startDate || !endDate) && (action === 'start' || original?.state === 'active'))
  )
    return 'Choose both start and end dates.';
  if (startDate && endDate && startDate > endDate)
    return 'End date cannot be before the start date.';
  try {
    const local = today(fields.timezone.trim());
    if (
      original?.state === 'active' &&
      startDate &&
      startDate !== original.startDate &&
      (effective || startDate <= local)
    )
      return 'An active sprint can only be rescheduled before it starts, to a future date.';
  } catch {
    return 'Enter an IANA timezone such as Europe/Paris.';
  }
  return '';
}

// Build the exact wire payload once, including explicit nulls. The draft
// fingerprints this command, not any fresh directory values on a retry.
export function command(form: Proposal) {
  const { action, original, fields } = form;
  const data = {
    ...fields,
    name: fields.name.trim(),
    goal: fields.goal.trim(),
    timezone: fields.timezone.trim()
  };
  if (action === 'create') return { action, data } as const;
  const { id, version: expectedVersion } = original!;
  const expectedProjectRevision = form.revision;
  switch (action) {
    case 'edit':
      return { action, id, data: { ...data, expectedVersion } } as const;
    case 'start':
      return { action, id, data: { ...data, expectedVersion, expectedProjectRevision } } as const;
    case 'complete':
      return {
        action,
        id,
        data: { expectedVersion, expectedProjectRevision, carryToSprintId: form.carryToSprintId }
      } as const;
    case 'delete':
      return { action, id, data: { expectedVersion, expectedProjectRevision } } as const;
  }
}

export function send(key: string, request: ReturnType<typeof command>, token: string) {
  switch (request.action) {
    case 'create':
      return createSprint(key, request.data, token);
    case 'edit':
      return updateSprint(key, request.id, request.data, token);
    case 'start':
      return startSprint(request.id, request.data, token);
    case 'complete':
      return completeSprint(request.id, request.data, token);
    case 'delete':
      return deleteSprint(key, request.id, request.data, token);
  }
}
