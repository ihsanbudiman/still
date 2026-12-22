import { useQueryClient, type QueryClient } from '@tanstack/svelte-query';
import { tick } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';
import { ApiError, type Project } from '$lib/api/client';
import { useSession } from './session';

// A missing target and a project denial can both return 404. Hide that
// project's workspace while we recheck, without discarding session drafts.
const rechecking = new WeakMap<QueryClient, SvelteSet<string>>();

export function useProjectRechecks() {
  const client = useQueryClient();
  let projects = rechecking.get(client);
  if (!projects) {
    projects = new SvelteSet<string>();
    rechecking.set(client, projects);
  }
  return projects;
}

export function useProjectDenial(projectId: string) {
  const client = useQueryClient();
  const scope = [...useSession().scope];
  const pending = useProjectRechecks();
  return async (error: unknown) => {
    if (
      !projectId ||
      !(error instanceof ApiError) ||
      ![403, 404, 410].includes(error.status) ||
      pending.has(projectId)
    )
      return;
    pending.add(projectId);
    try {
      // Let children unsubscribe before retiring their parent snapshots.
      // A synchronous reset lets active observers read torn-down props.
      await tick();
      client.removeQueries({
        queryKey: scope,
        predicate: ({ queryKey }) => queryKey[scope.length + 1] === projectId
      });
      const queryKey = [...scope, 'projects'];
      await client.cancelQueries({ queryKey });
      // A transient refetch keeps previous data. First retire only the
      // denied project, so it cannot reappear from a stale directory.
      client.setQueryData<Project[]>(queryKey, (projects) =>
        projects?.some((p) => p.id === projectId)
          ? projects.filter((p) => p.id !== projectId)
          : undefined
      );
      await client.invalidateQueries({ queryKey });
    } finally {
      pending.delete(projectId);
    }
  };
}
