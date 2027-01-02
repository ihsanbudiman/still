import { error } from '@sveltejs/kit';
import { views } from '$lib/state/navigation';
import type { PageLoad } from './$types';

export const load: PageLoad = ({ params }) => {
  if (params.view === 'docs')
    return { view: 'docs' as const, projectKey: params.key.toUpperCase() };
  if (params.view === 'agents')
    return { view: 'agents' as const, projectKey: params.key.toUpperCase() };
  const view = views.find(({ id }) => id === (params.view ?? 'board'));
  if (!view) error(404, 'Project or view not found');
  return { view: view.id, projectKey: params.key.toUpperCase() };
};
