import { error } from '@sveltejs/kit';
import { views } from '$lib/state/navigation';
import type { PageLoad } from './$types';

export const load: PageLoad = ({ params }) => {
  const view = views.find(({ id }) => id === (params.view ?? 'board'));
  if (!view) error(404, 'Project or view not found');
  return { view: view.id, projectKey: params.key.toUpperCase() };
};
