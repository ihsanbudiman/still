import { useQueryClient, type QueryClient } from '@tanstack/svelte-query';
import { tick } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';
import { ApiError, type AdminProjects, type Project } from '$lib/api/client';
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
      const ordinary = [...scope, 'projects'];
      const admin = [...scope, 'admin', 'projects'];
      const directories = [ordinary, admin].map((queryKey) => ({ queryKey, exact: true }));
      await Promise.all(directories.map((key) => client.cancelQueries(key)));
      // The response may arrive after Back has mounted either directory.
      // Remove the denied entry before a failed refresh can retain it.
      client.setQueryData<Project[]>(ordinary, (projects) =>
        projects?.some((p) => p.id === projectId)
          ? projects.filter((p) => p.id !== projectId)
          : undefined
      );
      client.setQueryData<AdminProjects>(admin, (data) =>
        data?.items.some(({ project }) => project.id === projectId)
          ? { ...data, items: data.items.filter(({ project }) => project.id !== projectId) }
          : undefined
      );
      await Promise.all(directories.map((key) => client.invalidateQueries(key)));
    } finally {
      pending.delete(projectId);
    }
  };
}
