import { describe, expect, it } from 'vitest';
import type { AssistantAction } from './types';
import { parseValue, stepName, valueText } from './change-values';
import {
  actionOutcome,
  approveBlocked,
  confirmQuestion,
  isDecidedStatus,
  isShortened,
  outcomeTarget,
  presentChanges,
  riskLabel,
  SHORTENED_LIMIT,
  shortenedFields,
  shortenedText
} from './action-card';

function action(overrides: Partial<AssistantAction> = {}): AssistantAction {
  return {
    id: 'a1',
    tool: 'update_issue',
    title: 'Edit an issue',
    risk: 'write',
    status: 'pending',
    summary: 'Change the title of WAR-12',
    changes: [{ label: 'Title', before: 'Old', after: 'New' }],
    createdAt: '2026-01-01T00:00:00Z',
    ...overrides
  };
}

describe('assistant approval card state', () => {
  it('shortens long values and blocks high risk approval until all are shown', () => {
    const long = 'x'.repeat(SHORTENED_LIMIT + 1);
    expect(isShortened('x'.repeat(SHORTENED_LIMIT))).toBe(false);
    expect(isShortened(long)).toBe(true);
    expect(shortenedText(long)).toHaveLength(SHORTENED_LIMIT);

    const high = action({
      risk: 'high',
      changes: [
        { label: 'Title', before: 'Old', after: 'New' },
        { label: 'Description', before: long, after: 'short' },
        { label: 'Comment', after: long }
      ]
    });
    expect(shortenedFields(high.changes)).toEqual(['1:before', '2:after']);
    expect(approveBlocked(high, new Set())).toBe(true);
    expect(approveBlocked(high, new Set(['1:before']))).toBe(true);
    expect(approveBlocked(high, new Set(['1:before', '2:after']))).toBe(false);
    expect(approveBlocked(action({ risk: 'write', changes: high.changes }), new Set())).toBe(false);
  });

  it('labels risk and asks an explicit question for destructive actions', () => {
    expect(riskLabel({ risk: 'high' })).toBe('Needs confirmation');
    expect(riskLabel({ risk: 'write' })).toBe('Needs approval');
    expect(
      confirmQuestion({
        title: 'Delete an issue',
        summary: 'Delete WAR-12 Fix login and its comments'
      })
    ).toBe('Delete WAR-12?');
    expect(confirmQuestion({ title: 'Delete a page', summary: 'Delete the page' })).toBe(
      'Delete a page?'
    );
  });

  it('describes done, partial, failed and rejected outcomes', () => {
    expect(isDecidedStatus('pending')).toBe(false);
    expect(isDecidedStatus('partial')).toBe(true);
    const done = actionOutcome(
      action({
        status: 'done',
        result: { message: 'Updated', partial: false, completed: ['Title'], notRun: [] }
      })
    );
    expect(done).toMatchObject({
      state: 'done',
      title: 'Done',
      message: 'Updated',
      completed: ['Title'],
      notRun: []
    });
    const partial = actionOutcome(
      action({
        status: 'partial',
        result: {
          message: 'Some changes failed',
          partial: true,
          completed: ['Title'],
          notRun: ['Description']
        }
      })
    );
    expect(partial).toMatchObject({
      state: 'partial',
      title: 'Partly done',
      partial: true,
      completed: ['Title'],
      notRun: ['Description']
    });
    expect(actionOutcome(action({ status: 'failed' })).title).toBe('Failed');
    expect(actionOutcome(action({ status: 'rejected' })).message).toBe('Nothing was changed.');
  });

  it('reads real delete arguments without repeating the target or losing a value', () => {
    const shown = presentChanges(
      action({
        title: 'Delete an issue',
        summary: 'Delete an issue: WAR-12 — Fix login',
        risk: 'high',
        changes: [
          { label: 'Issue', after: 'WAR-12 — Fix login (WAR-12)' },
          { label: 'Children', after: 'true' },
          { label: 'Expected version', after: '3' }
        ]
      })
    );
    expect(shown).toMatchObject({
      target: 'WAR-12 — Fix login',
      removal: false,
      rows: [{ label: 'Children', after: { kind: 'text', text: 'Yes' } }],
      references: [{ label: 'Expected version', value: '3' }]
    });
  });

  it('shows names first and keeps every ID reachable', () => {
    const ana = '11111111-1111-4111-8111-111111111111';
    const bug = '22222222-2222-4222-8222-222222222222';
    const shown = presentChanges(
      action({
        changes: [
          { label: 'Assignee', before: 'null', after: `Ana (${ana})` },
          { label: 'Add labels', after: JSON.stringify([`Bug (${bug})`, 'Web']) }
        ]
      })
    );
    expect(shown.rows.map((row) => valueText(row.after!))).toEqual(['Ana', 'Bug, Web']);
    expect(shown.rows[0].before).toEqual({ kind: 'none' });
    expect(shown.references).toEqual([
      { label: 'Assignee', name: 'Ana', value: ana },
      { label: 'Add labels', name: 'Bug', value: bug }
    ]);
  });

  it('never reinterprets text that someone typed', () => {
    for (const raw of ['null', 'true', '["a"]', 'Plan (11111111-1111-4111-8111-111111111111)'])
      expect(parseValue('Title', raw)).toEqual({ kind: 'text', text: raw });
    const edit = parseValue('Changes', '[{"field":"title","expected":"true","value":"null"}]');
    expect(valueText(edit)).toBe('Title: true → null');
    expect(valueText(parseValue('Due date', '2027-01-08'))).toBe('8 Jan 2027');
    expect(parseValue('Filters', '{broken')).toEqual({ kind: 'text', text: '{broken' });
  });

  it('blocks approval on long lists and says removed only once', () => {
    const many = JSON.stringify(Array.from({ length: 40 }, (_, i) => `WAR-${i} — An issue`));
    const bulk = action({ risk: 'high', changes: [{ label: 'Issues', after: many }] });
    expect(shortenedFields(bulk.changes)).toEqual(['0:after']);
    expect(presentChanges(bulk).rows[0].long).toEqual(['0:after']);
    expect(approveBlocked(bulk, new Set())).toBe(true);
    expect(
      presentChanges(
        action({
          title: 'Delete an issue',
          changes: [{ label: 'Issue', before: 'WAR-12', after: 'Removed' }]
        })
      )
    ).toMatchObject({ removal: true, rows: [{ before: { text: 'WAR-12' } }] });
    // An edit may really set a value to this word.
    expect(
      presentChanges(action({ changes: [{ label: 'Status', before: 'Open', after: 'Removed' }] }))
    ).toMatchObject({ removal: false, rows: [{ after: { text: 'Removed' } }] });
  });

  it('names a created item, so that several outcomes can be told apart', () => {
    const created = action({
      title: 'Create an issue',
      summary: 'Create an issue: War Room (WAR)',
      changes: [{ label: 'Title', after: 'Fix login' }]
    });
    expect(outcomeTarget(created)).toBe('Fix login');
    expect(outcomeTarget(action({ summary: 'Edit an issue: WAR-12' }))).toBe('WAR-12');
  });

  it('turns operation names in results into words', () => {
    expect(stepName('saveBody')).toBe('Description');
    expect(stepName('moveIssue')).toBe('Move issue');
    expect(stepName('Delete 3 linked comments')).toBe('Delete 3 linked comments');
  });
});
