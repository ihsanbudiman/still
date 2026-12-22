import type { Page, TestInfo } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import { activate, createSprint } from './sprint-fixtures';

export function date(offset: number) {
  const day = new Date();
  day.setUTCDate(day.getUTCDate() + offset);
  return day.toISOString().slice(0, 10);
}

export async function reportSample(page: Page) {
  const p = await newProject(page.request);
  const first = await createSprint(page.request, p, 'Sprint 24', {
    startDate: date(-4),
    endDate: date(9)
  });
  const next = await createSprint(page.request, p, 'Sprint 25', {
    startDate: date(10),
    endDate: date(23)
  });
  const epic = await p.create('Returns and exchanges', { type: 'epic' });
  const issue = await p.create('Show a refund estimate before confirmation', {
    type: 'story',
    sprintId: first.id,
    parentId: epic.id,
    startDate: date(-4),
    dueDate: date(0),
    assigneeId: p.me.user.id,
    points: 5
  });
  const sub = await p.create('Check refund rounding', { type: 'subtask', parentId: issue.id });
  const bug = await p.create('Exempt canceled orders from the service fee', {
    type: 'bug',
    parentId: epic.id,
    points: 3,
    sprintId: first.id,
    dueDate: date(-1),
    columnId: p.options.columns[1].id
  });
  const task = await p.create('Send exchange receipt', {
    type: 'task',
    sprintId: first.id,
    startDate: date(3)
  });
  const undated = await p.create('Preview adjustments on the order page', {
    type: 'task',
    sprintId: next.id
  });
  const active = await activate(page.request, p, first);
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [
      { field: 'points', expected: 5, value: 8 },
      { field: 'columnId', expected: p.options.columns[0].id, value: p.options.columns[3].id }
    ]
  });
  return { p, active, next, epic, issue, sub, bug, task, undated, base: '/p/' + p.key + '/' };
}

export async function auditReport(page: Page, info: TestInfo, name: string, width: number) {
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
    width + 1
  );
  await page.screenshot({
    path: info.outputPath(name + '.png'),
    animations: 'disabled',
    fullPage: true
  });
  const audit = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(
    audit.violations.map((v) => [v.id, v.nodes.map((n) => [n.target, n.failureSummary])])
  ).toEqual([]);
}
