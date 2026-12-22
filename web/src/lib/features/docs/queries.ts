import { createInfiniteQuery } from '@tanstack/svelte-query';
import {
  ApiError,
  getDocs,
  type DocPage,
  type DocSummary,
  type Project,
  type RichText
} from '$lib/api/client';
import { useSession } from '$lib/state/session';
import { useCollaborationWrite } from '../issues/write';

export function useDirectory(project: Project, search = () => '') {
  const session = useSession();
  return createInfiniteQuery<DocPage>(() => {
    const q = search();
    return {
      queryKey: [...session.scope, 'docTree', project.id, 'directory', q],
      initialPageParam: 1,
      queryFn: ({ pageParam, signal }) =>
        getDocs(
          project.key,
          new URLSearchParams({ page: String(pageParam), limit: '100', q }),
          signal
        ),
      getNextPageParam: (last: DocPage) => (last.page < last.pageCount ? last.page + 1 : undefined)
    };
  });
}

// Access denials reset the entire project in the shared mutation handler.
export function needsRefresh(error: unknown) {
  return error instanceof ApiError && error.status === 409;
}

export function usePageWrite(projectId: string, action: 'new' | 'edit', id: string) {
  return useCollaborationWrite<{ title: string; body: RichText; version: number }, DocSummary>(
    projectId,
    'docs',
    action,
    id
  );
}
