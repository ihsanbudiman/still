import { read, write } from './issue-fixtures';
import type { Sample } from './board-fixtures';
import type { APIRequestContext } from '@playwright/test';
import type { IssueOptions, Sprint, SprintFields } from '../src/lib/api/client';

export function schedule(name: string, overrides: Partial<SprintFields> = {}): SprintFields {
  const today = new Date();
  const end = new Date(today);
  end.setUTCDate(end.getUTCDate() + 13);
  return {
    name,
    goal: 'Ship the first slice',
    startDate: today.toISOString().slice(0, 10),
    endDate: end.toISOString().slice(0, 10),
    timezone: 'UTC',
    nonWorkingDays: [6, 7],
    ...overrides
  };
}

export const createSprint = (
  request: APIRequestContext,
  p: Sample,
  name: string,
  overrides?: Partial<SprintFields>
) => write<Sprint>(request, 'POST', p.route + '/sprints', schedule(name, overrides), 201);

export async function activate(request: APIRequestContext, p: Sample, sprint: Sprint) {
  const { project } = await read<IssueOptions>(request, p.route + '/issue-options');
  const { name, goal, startDate, endDate, timezone, nonWorkingDays } = sprint;
  return write<Sprint>(request, 'POST', '/sprints/' + sprint.id + '/start', {
    name,
    goal,
    startDate,
    endDate,
    timezone,
    nonWorkingDays,
    expectedVersion: sprint.version,
    expectedProjectRevision: project.revision
  });
}
export async function finish(
  request: APIRequestContext,
  p: Sample,
  sprint: Sprint,
  carryToSprintId: string | null = null
) {
  const { project } = await read<IssueOptions>(request, p.route + '/issue-options');
  return write<Sprint>(request, 'POST', '/sprints/' + sprint.id + '/complete', {
    expectedVersion: sprint.version,
    expectedProjectRevision: project.revision,
    carryToSprintId
  });
}
