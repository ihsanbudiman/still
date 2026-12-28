import { describe, expect, it } from 'vitest';
import {
  autoPickupEqual,
  autoPickupProblem,
  draftProblem,
  edited,
  editedNotes,
  eligibleDoneColumns,
  eligiblePickupColumns,
  folderLabel,
  INSTRUCTIONS_LIMIT,
  NOTES_LIMIT,
  oneLine,
  remaining,
  suggestReviewColumns,
  updateInput,
  type ProjectAgentAutoPickup,
  type ProjectAgentAutoPickupInput,
  type ProjectAgentRepository,
  type ProjectAgentSettings
} from './project-agents';

const repo = (id: string, extra: Partial<ProjectAgentRepository> = {}): ProjectAgentRepository => ({
  id,
  fullName: 'acme/' + id,
  baseBranch: 'main',
  notes: '',
  dirName: id,
  available: true,
  ...extra
});

const off: ProjectAgentAutoPickup = {
  enabled: false,
  agentId: null,
  columnId: null,
  inProgressColumnId: null,
  reviewColumnId: null,
  doneColumnId: null,
  reviewerAgentId: null,
  maxConcurrent: 1,
  blockerMode: 'done_column',
  maxReviewRounds: 3,
  mergeOnApprove: false
};
const on: ProjectAgentAutoPickup = {
  ...off,
  enabled: true,
  agentId: 'calvin',
  columnId: 'todo'
};

const column = (id: string, category: ProjectAgentSettings['columns'][number]['category']) => ({
  id,
  name: id,
  category,
  color: '#808080',
  position: 0,
  wipLimit: null
});

const settingsWith = (extra: Partial<ProjectAgentSettings> = {}): ProjectAgentSettings => ({
  instructions: 'Old',
  version: 3,
  githubConnected: true,
  repositories: [],
  available: true,
  agents: [{ id: 'calvin', name: 'Calvin', avatarColor: '#808080', paused: false }],
  columns: [column('todo', 'todo'), column('doing', 'active'), column('done', 'done')],
  autoPickup: off,
  ...extra
});

describe('project agent settings', () => {
  it('counts only close to the limit, in characters rather than UTF-16 units', () => {
    expect(remaining('x'.repeat(449), NOTES_LIMIT)).toBe('');
    expect(remaining('x'.repeat(450), NOTES_LIMIT)).toBe('50 characters left');
    expect(remaining('x'.repeat(499) + '  ', NOTES_LIMIT)).toBe('1 character left');
    expect(remaining('🙂'.repeat(500), NOTES_LIMIT)).toBe('0 characters left');
    expect(remaining('x'.repeat(INSTRUCTIONS_LIMIT + 1500), INSTRUCTIONS_LIMIT)).toBe(
      '1,500 characters over the limit'
    );
  });

  it('notices only edits that would change what is saved', () => {
    const repositories = [repo('api', { notes: 'The API.' }), repo('web')];
    const changed = (
      instructions: string,
      notes: Record<string, string>,
      saved = '',
      autoPickup = off
    ) =>
      edited(
        { instructions, notes, autoPickup },
        { instructions: saved, autoPickup: off },
        repositories
      );
    expect(changed(' Test. \n', {}, 'Test.')).toBe(false);
    expect(changed('Test!', {}, 'Test.')).toBe(true);
    expect(changed('', { api: ' The   API. ', web: '' })).toBe(false);
    expect(changed('', { api: '' })).toBe(true);
    // A repository that is no longer linked has nothing to save.
    expect(changed('', { gone: 'x' })).toBe(false);
    expect(changed('', {}, '', { ...off })).toBe(false);
    expect(changed('', {}, '', { ...off, maxConcurrent: 2 })).toBe(true);
  });

  it('sends the edited descriptions on one line and leaves the others out', () => {
    const settings = settingsWith({
      repositories: [repo('api', { notes: 'The API.' }), repo('web')]
    });
    const draft = {
      instructions: ' New\n\nlines ',
      notes: { web: ' The\n web  app ' },
      autoPickup: { ...off }
    };
    expect(updateInput(draft, settings, 3)).toEqual({
      instructions: 'New\n\nlines',
      repositories: [{ id: 'web', notes: 'The web app' }],
      expectedVersion: 3
    });
    expect(oneLine('  ')).toBe('');
    expect(editedNotes({ ...draft, notes: {} }, settings.repositories)).toEqual([]);
  });

  it('names the text that is too long', () => {
    const settings = settingsWith({ repositories: [repo('api')] });
    const fits = {
      instructions: 'x'.repeat(10_000),
      notes: { api: 'x'.repeat(500) },
      autoPickup: off
    };
    expect(draftProblem(fits, settings)).toBe('');
    expect(draftProblem({ ...fits, instructions: 'x'.repeat(10_001) }, settings)).toContain(
      '10,000'
    );
    expect(draftProblem({ ...fits, notes: { api: 'x'.repeat(501) } }, settings)).toBe(
      'Keep the description of acme/api within 500 characters.'
    );
  });

  it('compares only what people choose for auto-pickup', () => {
    const saved = {
      ...on,
      enabledBy: { id: 'u1', name: 'Rani Putri' },
      updatedAt: '2026-12-20T08:00:00Z'
    };
    expect(autoPickupEqual(saved, on)).toBe(true);
    const changes: Partial<ProjectAgentAutoPickupInput>[] = [
      { enabled: false },
      { agentId: 'susie' },
      { columnId: null },
      { inProgressColumnId: 'doing' },
      { reviewColumnId: 'review' },
      { doneColumnId: 'done' },
      { reviewerAgentId: 'calvin' },
      { maxConcurrent: 5 },
      { blockerMode: 'session_done' },
      { maxReviewRounds: 5 },
      { mergeOnApprove: true }
    ];
    for (const change of changes) expect(autoPickupEqual(saved, { ...on, ...change })).toBe(false);
  });

  it('offers every column that does not mean done and separate done columns', () => {
    expect(eligiblePickupColumns(settingsWith().columns).map((c) => c.id)).toEqual([
      'todo',
      'doing'
    ]);
    expect(eligibleDoneColumns(settingsWith().columns).map((c) => c.id)).toEqual(['done']);
  });

  it('suggests standard workflow columns and validates reviewer requirements', () => {
    const columns = [
      { ...column('todo', 'todo'), name: 'To do' },
      { ...column('prog', 'active'), name: 'In progress' },
      { ...column('rev', 'active'), name: 'In review' },
      { ...column('done', 'done'), name: 'Done' }
    ];
    const settings = settingsWith({ columns });
    expect(suggestReviewColumns(columns, on)).toEqual({
      inProgressColumnId: 'prog',
      reviewColumnId: 'rev',
      doneColumnId: 'done'
    });
    expect(autoPickupProblem({ ...on, reviewerAgentId: 'calvin' }, settings)).toContain(
      'in-progress, review, and done columns'
    );
    expect(
      autoPickupProblem(
        {
          ...on,
          inProgressColumnId: 'prog',
          reviewColumnId: 'prog',
          doneColumnId: 'done',
          reviewerAgentId: 'calvin'
        },
        settings
      )
    ).toContain('different column for review');
    expect(
      autoPickupProblem(
        {
          ...on,
          inProgressColumnId: 'prog',
          reviewColumnId: 'rev',
          doneColumnId: 'done',
          reviewerAgentId: 'calvin'
        },
        settings
      )
    ).toBe('');
  });

  it('names what auto-pickup still needs', () => {
    const settings = settingsWith();
    expect(autoPickupProblem(off, settings)).toBe('');
    expect(autoPickupProblem(on, settings)).toBe('');
    expect(autoPickupProblem({ ...on, agentId: null }, settings)).toContain('Choose an agent');
    expect(autoPickupProblem({ ...on, columnId: null }, settings)).toContain('Choose a column');
    expect(autoPickupProblem({ ...on, agentId: 'gone' }, settings)).toContain('may not work');
    expect(autoPickupProblem({ ...on, columnId: 'done' }, settings)).toContain('not available');
    // The server checks the choices of a disabled one too.
    expect(autoPickupProblem({ ...off, columnId: 'gone' }, settings)).toContain('not available');
  });

  it('sends auto-pickup only when it changed, without who saved it', () => {
    const autoPickup = { ...on, enabledBy: { id: 'u1', name: 'Rani Putri' } };
    const settings = settingsWith({ autoPickup });
    const draft = { instructions: 'Old', notes: {}, autoPickup: on };
    expect(updateInput(draft, settings, 3)).not.toHaveProperty('autoPickup');
    expect(
      updateInput({ ...draft, autoPickup: { ...autoPickup, maxConcurrent: 2 } }, settings, 3)
    ).toEqual({
      instructions: 'Old',
      repositories: [],
      autoPickup: { ...on, maxConcurrent: 2 },
      expectedVersion: 3
    });
  });

  it('lets people save instructions next to an auto-pickup that no longer works', () => {
    const settings = settingsWith({ agents: [], autoPickup: on });
    const draft = { instructions: 'New', notes: {}, autoPickup: on };
    expect(draftProblem(draft, settings)).toBe('');
    expect(draftProblem({ ...draft, autoPickup: { ...on, maxConcurrent: 2 } }, settings)).toContain(
      'may not work'
    );
  });

  it('shows where agents find a repository', () => {
    expect(folderLabel(repo('api'))).toBe('api/');
    expect(folderLabel(repo('api', { dirName: '.' }))).toBe('Project root');
    expect(folderLabel(repo('api', { dirName: '', available: false }))).toBe('');
  });
});
