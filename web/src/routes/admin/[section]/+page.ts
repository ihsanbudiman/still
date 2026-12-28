import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';

const sections = [
  'general',
  'people',
  'roles',
  'projects',
  'fields',
  'security',
  'audit',
  'operations',
  'ai',
  'tokens',
  'github',
  'agents'
] as const;

export const load: PageLoad = ({ params }) => {
  const section = sections.find((s) => s === params.section);
  if (!section) error(404, 'Workspace settings page not found');
  return { section };
};
