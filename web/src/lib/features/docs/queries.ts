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
import { useWrite } from '../issues/write';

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

// A failed write can be the first sign that access was revoked, the parent
// was removed, or another author published a change.
export function needsRefresh(error: unknown) {
  return error instanceof ApiError && [403, 404, 409, 410].includes(error.status);
}

export function usePageWrite(projectId: string, action: 'new' | 'edit', id: string) {
  return useWrite<{ title: string; body: RichText; version: number }, DocSummary>(
    projectId,
    'docs',
    action,
    id
  );
}
