import { describe, expect, it } from 'vitest';
import type { Project, ProjectGrant } from '$lib/api/client';
import { eligibleLead, personLabels, requiredGrant } from './project';

const project: Project = {
  id: 'project',
  name: 'Release',
  key: 'RL',
  color: '#465bc9',
  lead: { id: 'lead', name: 'Lead' },
  visibility: 'private',
  defaultBoardId: 'board',
  revision: 3
};
const grant: ProjectGrant = {
  person: { id: 'person', name: 'Person' },
  role: 'viewer',
  granted: false
};

describe('project administration', () => {
  it('disambiguates names even when account IDs share a short prefix', () => {
    const people = [
      { name: 'Kai', id: 'abcdefgh-1' },
      { name: 'KAI', id: 'abcdefgh-2' },
      { name: 'Kai', id: '12345678-3' },
      { name: 'Dana', id: '12345679-4' }
    ];
    expect(people.map(personLabels(people))).toEqual([
      'Kai · abcdefgh-1',
      'KAI · abcdefgh-2',
      'Kai · 12345678',
      'Dana · 12345679'
    ]);
  });
  it('marks names that collapse to the same visible whitespace', () => {
    const people = [
      { name: 'Alex Kim', id: '12345678-1' },
      { name: 'Alex   Kim', id: '23456789-2' },
      { name: 'ALEX\tKim', id: '34567890-3' }
    ];
    const labels = personLabels(people);
    for (const person of people) expect(labels(person)).toContain(' · ' + person.id.slice(0, 8));
  });
  it('requires current private project access for a new lead, independent of workspace role', () => {
    expect(eligibleLead(project, { ...grant, role: 'admin' })).toBe(false);
    expect(eligibleLead(project, { ...grant, granted: true })).toBe(true);
    expect(eligibleLead({ ...project, visibility: 'workspace' }, grant)).toBe(true);
  });
  it('protects the lead and acting administrator grants only for private projects', () => {
    for (const person of ['lead', 'actor']) {
      expect(requiredGrant(project, person, 'actor')).toBe(true);
      expect(requiredGrant({ ...project, visibility: 'workspace' }, person, 'actor')).toBe(false);
    }
    expect(requiredGrant(project, 'other', 'actor')).toBe(false);
  });
});
