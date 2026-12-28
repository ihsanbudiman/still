import { createContext } from 'svelte';
import type { Deletions } from './deletions.svelte';
import type { ProjectMoves } from '$lib/features/board/move-state.svelte';
import type { Me, Project } from '$lib/api/client';

export const [useSession, provideSession] = createContext<{
  readonly me: Me;
  readonly scope: readonly string[];
  readonly signingOut: boolean;
  readonly verified: boolean;
  /** The page is hidden until this tab's identity is confirmed. */
  readonly concealed: boolean;
  readonly verificationFailed: boolean;
  movesFor: (projectId: string) => ProjectMoves;
  deletionsFor: (projectId: string) => Deletions;
  signOut: () => Promise<void>;
  signedIn: (me: Me) => void;
  refresh: () => Promise<void>;
  /** Rechecks identity after this page's own save, without hiding the page. */
  reload: () => Promise<void>;
  expire: (sessionTag: Me['sessionTag']) => void;
}>();

// Calendar and workspace name changes can refresh without dropping open drafts.
// Any authority change requires a fresh client and cleared private state.
export function sameAuthority(a: Me, b: Me) {
  return (
    a.workspace.id === b.workspace.id &&
    a.user.id === b.user.id &&
    a.role === b.role &&
    a.permissions.length === b.permissions.length &&
    a.permissions.every((permission) => b.permissions.includes(permission))
  );
}

export function scopeFor(me: Me) {
  return [me.workspace.id, me.user.id] as const;
}

export function lastProject(scope: readonly string[], projects: Project[]) {
  try {
    const id = localStorage.getItem('still.project.' + scope.join('.'));
    return projects.find((project) => project.id === id) ?? projects[0];
  } catch {
    return projects[0];
  }
}

export function remember(scope: readonly string[], project: Project) {
  try {
    localStorage.setItem('still.project.' + scope.join('.'), project.id);
  } catch {
    // Board navigation is still available without persistent storage.
  }
}
