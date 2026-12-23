import { describe, expect, it } from 'vitest';
import type { Project, ProjectGrant } from '$lib/api/client';
import {
  eligibleLead,
  leadLabels,
  personLabels,
  requiredGrant,
  unchangedSettings
} from './project';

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
  it('retains edits across issue creation but never across changed project settings or access', () => {
    const original = { project, people: [grant] };
    const next = { project: { ...project, revision: 4 }, people: [{ ...grant }] };
    expect(unchangedSettings(original, next)).toBe(true);
    for (const patch of [
      { revision: 1 },
      { name: 'Other' },
      { visibility: 'workspace' as const },
      { lead: grant.person },
      { color: '#123456' },
      { id: 'another' }
    ]) {
      expect(unchangedSettings(original, { ...next, project: { ...next.project, ...patch } })).toBe(
        false
      );
    }
    for (const people of [
      [],
      [{ ...grant, granted: true }],
      [{ ...grant, role: 'admin' }],
      [{ ...grant, person: project.lead }]
    ])
      expect(unchangedSettings(original, { ...next, people })).toBe(false);
  });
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
  it('shows a plain lead name unless two names look the same in a selector', () => {
    const people = [
      { name: 'Alana', id: 'abcdefgh-1' },
      { name: 'Alex Kim', id: 'abcdefgh-2' },
      { name: 'Alex   KIM', id: '12345678-3' }
    ];
    expect(people.map(leadLabels(people))).toEqual([
      'Alana',
      'Alex Kim · abcdefgh-2',
      'Alex   KIM · 12345678'
    ]);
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
