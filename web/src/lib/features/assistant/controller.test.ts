import { beforeEach, expect, it, vi } from 'vitest';
import { AssistantController } from './controller.svelte';

const values = new Map<string, string>();

beforeEach(() => {
  values.clear();
  vi.stubGlobal('sessionStorage', {
    get length() {
      return values.size;
    },
    key: (index: number) => [...values.keys()][index] ?? null,
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => void values.set(key, value),
    removeItem: (key: string) => void values.delete(key)
  });
});

const issue = { id: 'i1', key: 'WAR-12', title: 'Fix login', inPanel: true };

it('keeps the assistant in front of the same issue after a reload', () => {
  const before = new AssistantController('w.u.s');
  before.setIssue(issue);
  before.openPanel();
  expect([...values.values()].join()).not.toContain('Fix login');

  const after = new AssistantController('w.u.s');
  expect(after.open).toBe(true);
  expect(after.replacedIssueKey).toBe('WAR-12');
  expect(after.hiddenIssueKey).toBeUndefined();
  after.setIssue(issue);
  expect(after.hiddenIssueKey).toBe('WAR-12');
  after.clearIssue('i1');
  expect(after.hiddenIssueKey).toBeUndefined();
});

it('forgets the issue when the panel closes or another person signs in', () => {
  const first = new AssistantController('w.u.s');
  first.setIssue(issue);
  first.openPanel();
  first.closePanel();
  expect(new AssistantController('w.u.s').replacedIssueKey).toBeUndefined();
  first.openPanel();
  expect(new AssistantController('w.other.s').replacedIssueKey).toBeUndefined();
  expect(values.has('still.assistant.w.u.s')).toBe(false);
});
