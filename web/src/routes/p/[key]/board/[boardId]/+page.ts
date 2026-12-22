import type { PageLoad } from './$types';

export const load: PageLoad = ({ params }) => {
  return { projectKey: params.key.toUpperCase(), boardId: params.boardId.toLowerCase() };
};
