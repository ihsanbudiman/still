import { describe, expect, it } from 'vitest';
import {
  draftProblem,
  edited,
  editedNotes,
  folderLabel,
  INSTRUCTIONS_LIMIT,
  NOTES_LIMIT,
  oneLine,
  remaining,
  updateInput,
  type ProjectAgentRepository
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
    expect(edited({ instructions: ' Test. \n', notes: {} }, 'Test.', repositories)).toBe(false);
    expect(edited({ instructions: 'Test!', notes: {} }, 'Test.', repositories)).toBe(true);
    const same = { instructions: '', notes: { api: ' The   API. ', web: '' } };
    expect(edited(same, '', repositories)).toBe(false);
    expect(edited({ instructions: '', notes: { api: '' } }, '', repositories)).toBe(true);
    // A repository that is no longer linked has nothing to save.
    expect(edited({ instructions: '', notes: { gone: 'x' } }, '', repositories)).toBe(false);
  });

  it('sends the edited descriptions on one line and leaves the others out', () => {
    const settings = {
      instructions: 'Old',
      version: 3,
      githubConnected: true,
      repositories: [repo('api', { notes: 'The API.' }), repo('web')]
    };
    const draft = { instructions: ' New\n\nlines ', notes: { web: ' The\n web  app ' } };
    expect(updateInput(draft, settings, 3)).toEqual({
      instructions: 'New\n\nlines',
      repositories: [{ id: 'web', notes: 'The web app' }],
      expectedVersion: 3
    });
    expect(oneLine('  ')).toBe('');
    expect(editedNotes({ instructions: '', notes: {} }, settings.repositories)).toEqual([]);
  });

  it('names the text that is too long', () => {
    const repositories = [repo('api')];
    const fits = { instructions: 'x'.repeat(10_000), notes: { api: 'x'.repeat(500) } };
    expect(draftProblem(fits, repositories)).toBe('');
    expect(draftProblem({ ...fits, instructions: 'x'.repeat(10_001) }, repositories)).toContain(
      '10,000'
    );
    expect(draftProblem({ ...fits, notes: { api: 'x'.repeat(501) } }, repositories)).toBe(
      'Keep the description of acme/api within 500 characters.'
    );
  });

  it('shows where agents find a repository', () => {
    expect(folderLabel(repo('api'))).toBe('api/');
    expect(folderLabel(repo('api', { dirName: '.' }))).toBe('Project root');
    expect(folderLabel(repo('api', { dirName: '', available: false }))).toBe('');
  });
});
