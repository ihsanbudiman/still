import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';

const sections = ['general', 'board', 'github', 'agents', 'access', 'data'] as const;

export const load: PageLoad = ({ params }) => {
  const section = sections.find((s) => s === params.section);
  if (!section || !/^[a-z][a-z0-9]{1,9}$/i.test(params.key))
    error(404, 'Project settings page not found');
  return { section, projectKey: params.key.toUpperCase() };
};
