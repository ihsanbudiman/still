import { error } from '@sveltejs/kit';
import { validBoardId } from '$lib/state/navigation';
import type { PageLoad } from './$types';

export const load: PageLoad = ({ params }) => {
  if (!validBoardId(params.boardId)) error(404, 'Board not found');
  return { projectKey: params.key.toUpperCase(), boardId: params.boardId.toLowerCase() };
};
