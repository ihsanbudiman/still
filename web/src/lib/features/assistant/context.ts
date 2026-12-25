import type { ContextRef } from './types';

export type ProjectInfo = { id: string; key: string; name: string };
export type IssueInfo = { id: string; key: string; title: string; inPanel: boolean };
export type DocInfo = { id: string; title: string };

export type ContextInput = {
  project?: ProjectInfo;
  issue?: IssueInfo;
  doc?: DocInfo;
};

export type ResolvedContext = {
  kind: ContextRef['kind'];
  ref: ContextRef;
  label: string;
  pageKey: string;
};

/**
 * The open issue or doc is the context; otherwise the current project is.
 * Dismissal is keyed by the entity on that page, so it stays removed there
 * without hiding the context on a different issue, doc or project.
 */
export function resolveContext(
  input: ContextInput,
  dismissed?: ReadonlySet<string>
): ResolvedContext | undefined {
  let resolved: ResolvedContext | undefined;
  if (input.issue) {
    resolved = {
      kind: 'issue',
      ref: { kind: 'issue', id: input.issue.id },
      label: input.issue.title ? `${input.issue.key} ${input.issue.title}` : input.issue.key,
      pageKey: `issue:${input.issue.id}`
    };
  } else if (input.doc) {
    resolved = {
      kind: 'doc',
      ref: { kind: 'doc', id: input.doc.id },
      label: input.doc.title || 'Untitled page',
      pageKey: `doc:${input.doc.id}`
    };
  } else if (input.project) {
    resolved = {
      kind: 'project',
      ref: { kind: 'project', id: input.project.id },
      label: input.project.name || input.project.key,
      pageKey: `project:${input.project.id}`
    };
  }
  if (!resolved) return undefined;
  if (dismissed?.has(resolved.pageKey)) return undefined;
  return resolved;
}
