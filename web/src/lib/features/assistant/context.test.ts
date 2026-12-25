import { describe, expect, it } from 'vitest';
import { resolveContext } from './context';

const project = { id: 'p1', key: 'WAR', name: 'War Room' };
const issue = { id: 'i1', key: 'WAR-12', title: 'Fix login', inPanel: true };
const doc = { id: 'd1', title: 'Runbook' };

describe('resolveContext', () => {
  it('prefers the open issue, then the doc, then the project', () => {
    expect(resolveContext({ project, issue, doc })).toEqual({
      kind: 'issue',
      ref: { kind: 'issue', id: 'i1' },
      label: 'WAR-12 Fix login',
      pageKey: 'issue:i1'
    });
    expect(resolveContext({ project, doc })).toEqual({
      kind: 'doc',
      ref: { kind: 'doc', id: 'd1' },
      label: 'Runbook',
      pageKey: 'doc:d1'
    });
    expect(resolveContext({ project })).toEqual({
      kind: 'project',
      ref: { kind: 'project', id: 'p1' },
      label: 'War Room',
      pageKey: 'project:p1'
    });
    expect(resolveContext({})).toBeUndefined();
  });

  it('keeps a removed context hidden for that entity without hiding another page', () => {
    const dismissed = new Set(['issue:i1']);
    expect(resolveContext({ project, issue }, dismissed)).toBeUndefined();
    expect(resolveContext({ project, doc }, dismissed)?.kind).toBe('doc');
    expect(resolveContext({ project }, dismissed)?.kind).toBe('project');
  });

  it('uses a readable fallback for an empty doc title', () => {
    expect(resolveContext({ doc: { id: 'd2', title: '' } })?.label).toBe('Untitled page');
  });
});
