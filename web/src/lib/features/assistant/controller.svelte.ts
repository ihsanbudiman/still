import { AssistantChat, type ChatTransport } from './chat.svelte';
import type { AssistantAvailability } from './types';
import {
  resolveContext,
  type DocInfo,
  type IssueInfo,
  type ProjectInfo,
  type ResolvedContext
} from './context';

type Stored = { open: boolean; conversationId?: string; issueKey?: string };

export function assistantIdentity(me: {
  workspace: { id: string };
  user: { id: string };
  sessionTag?: string;
}): string {
  return `${me.workspace.id}.${me.user.id}.${me.sessionTag ?? 'session'}`;
}

export function assistantStorageKey(identity: string): string {
  return `still.assistant.${identity}`;
}

export function clearAssistantStorage() {
  if (typeof sessionStorage === 'undefined') return;
  try {
    for (let index = sessionStorage.length - 1; index >= 0; index--) {
      const key = sessionStorage.key(index);
      if (key?.startsWith('still.assistant.')) sessionStorage.removeItem(key);
    }
  } catch {
    // A blocked session store must not prevent signing out.
  }
}

function pruneAssistantStorage(identity: string) {
  if (typeof sessionStorage === 'undefined') return;
  const keep = assistantStorageKey(identity);
  try {
    for (let index = sessionStorage.length - 1; index >= 0; index--) {
      const key = sessionStorage.key(index);
      if (key?.startsWith('still.assistant.') && key !== keep) sessionStorage.removeItem(key);
    }
  } catch {
    // Ignore storage access failures.
  }
}

function readStored(identity: string): Stored {
  if (typeof sessionStorage === 'undefined') return { open: false };
  try {
    const raw = sessionStorage.getItem(assistantStorageKey(identity));
    if (!raw) return { open: false };
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== 'object' || parsed === null) return { open: false };
    const value = parsed as Record<string, unknown>;
    if (typeof value.open !== 'boolean') return { open: false };
    if (value.conversationId !== undefined && typeof value.conversationId !== 'string')
      return { open: false };
    if (value.issueKey !== undefined && typeof value.issueKey !== 'string') return { open: false };
    return {
      open: value.open,
      ...(value.conversationId ? { conversationId: value.conversationId } : {}),
      ...(value.issueKey ? { issueKey: value.issueKey } : {})
    };
  } catch {
    return { open: false };
  }
}

function writeStored(identity: string, stored: Stored) {
  if (typeof sessionStorage === 'undefined' || !identity) return;
  try {
    sessionStorage.setItem(assistantStorageKey(identity), JSON.stringify(stored));
  } catch {
    // Keep the open panel working when storage is blocked.
  }
}

/** One panel state per tab. Only open state, conversation id and issue key are stored. */
export class AssistantController {
  readonly chat: AssistantChat;
  identity = $state('');
  open = $state(false);
  draft = $state('');
  status = $state.raw<AssistantAvailability | undefined>(undefined);
  statusError = $state.raw<unknown>(undefined);
  statusPending = $state(true);
  project = $state.raw<ProjectInfo | undefined>(undefined);
  issue = $state.raw<IssueInfo | undefined>(undefined);
  doc = $state.raw<DocInfo | undefined>(undefined);
  dismissed = $state.raw<ReadonlySet<string>>(new Set());
  replacedIssueKey = $state<string | undefined>(undefined);
  restoring = $state(false);
  pendingConversationId = $state<string | undefined>(undefined);
  openRequests = $state(0);
  private refetchStatusFn: (() => Promise<void>) | undefined;
  private refreshCurrentFn: (() => Promise<void>) | undefined;

  constructor(identity: string, transport?: ChatTransport) {
    this.chat = new AssistantChat(transport);
    this.loadIdentity(identity);
  }

  get resolved(): ResolvedContext | undefined {
    return resolveContext(
      { project: this.project, issue: this.issue, doc: this.doc },
      this.dismissed
    );
  }

  /** The open issue waiting behind the assistant, if there still is one. */
  get hiddenIssueKey(): string | undefined {
    const key = this.issue?.inPanel ? this.issue.key : undefined;
    return key && key === this.replacedIssueKey ? key : undefined;
  }

  private loadIdentity(identity: string) {
    this.identity = identity;
    pruneAssistantStorage(identity);
    const stored = readStored(identity);
    this.open = stored.open;
    this.pendingConversationId = stored.conversationId;
    this.draft = '';
    this.replacedIssueKey = stored.open ? stored.issueKey : undefined;
    this.project = undefined;
    this.issue = undefined;
    this.doc = undefined;
    this.dismissed = new Set();
    this.restoring = false;
    this.chat.newConversation();
  }

  syncIdentity(identity: string) {
    if (identity === this.identity) return;
    this.chat.newConversation();
    this.open = false;
    this.draft = '';
    this.pendingConversationId = undefined;
    this.replacedIssueKey = undefined;
    this.project = undefined;
    this.issue = undefined;
    this.doc = undefined;
    this.dismissed = new Set();
    this.restoring = false;
    this.status = undefined;
    this.statusError = undefined;
    this.statusPending = true;
    this.loadIdentity(identity);
  }

  persist() {
    if (this.restoring) return;
    const conversationId = this.chat.conversationId ?? this.pendingConversationId;
    writeStored(this.identity, {
      open: this.open,
      ...(conversationId ? { conversationId } : {}),
      ...(this.replacedIssueKey ? { issueKey: this.replacedIssueKey } : {})
    });
  }

  setAvailability(
    data: AssistantAvailability | undefined,
    error: unknown,
    pending: boolean,
    refetch: () => Promise<void>
  ) {
    this.status = data;
    this.statusError = error;
    this.statusPending = pending;
    this.refetchStatusFn = refetch;
  }

  async retryStatus() {
    await this.refetchStatusFn?.();
  }

  setRefresh(refresh: () => Promise<void>) {
    this.refreshCurrentFn = refresh;
  }

  clearRefresh(refresh: () => Promise<void>) {
    if (this.refreshCurrentFn === refresh) this.refreshCurrentFn = undefined;
  }

  async refreshAfterAction(): Promise<boolean> {
    if (!this.refreshCurrentFn) return false;
    await this.refreshCurrentFn();
    return true;
  }

  setProject(info: ProjectInfo) {
    this.project = info;
  }

  clearProject(id: string) {
    if (this.project?.id === id) this.project = undefined;
  }

  setIssue(info: IssueInfo) {
    this.issue = info;
  }

  clearIssue(id: string) {
    if (this.issue?.id === id) this.issue = undefined;
  }

  setDoc(info: DocInfo) {
    this.doc = info;
  }

  clearDoc(id: string) {
    if (this.doc?.id === id) this.doc = undefined;
  }

  dismissContext() {
    const current = this.resolved;
    if (!current) return;
    const next = new Set(this.dismissed);
    next.add(current.pageKey);
    this.dismissed = next;
  }

  openPanel() {
    this.open = true;
    if (this.issue?.inPanel) this.replacedIssueKey = this.issue.key;
    this.openRequests++;
    this.persist();
  }

  closePanel() {
    this.open = false;
    this.replacedIssueKey = undefined;
    this.persist();
  }

  togglePanel() {
    if (this.open) this.closePanel();
    else this.openPanel();
  }

  newConversation() {
    this.chat.newConversation();
    this.draft = '';
    this.pendingConversationId = undefined;
    this.restoring = false;
    this.persist();
  }

  async restoreConversation(id: string): Promise<boolean> {
    if (this.restoring) return false;
    this.restoring = true;
    const ok = await this.chat.load(id);
    this.restoring = false;
    if (this.pendingConversationId === id) this.pendingConversationId = undefined;
    this.persist();
    return ok;
  }

  async ensureRestored() {
    if (!this.open || this.restoring) return;
    const id = this.pendingConversationId;
    if (!id || this.chat.conversationId || this.chat.messages.length) return;
    await this.restoreConversation(id);
  }

  async openConversation(id: string): Promise<boolean> {
    if (!this.open && this.issue?.inPanel) this.replacedIssueKey = this.issue.key;
    this.open = true;
    if (this.chat.conversationId === id && this.chat.messages.length) {
      this.persist();
      return true;
    }
    this.pendingConversationId = id;
    this.persist();
    return this.restoreConversation(id);
  }

  resetForSignOut() {
    this.chat.newConversation();
    this.open = false;
    this.draft = '';
    this.pendingConversationId = undefined;
    this.replacedIssueKey = undefined;
    this.project = undefined;
    this.issue = undefined;
    this.doc = undefined;
    this.dismissed = new Set();
    this.restoring = false;
    this.status = undefined;
    this.statusError = undefined;
    this.statusPending = true;
    this.refreshCurrentFn = undefined;
    clearAssistantStorage();
  }
}

let singleton: AssistantController | undefined;

export function getAssistantController(
  identity: string,
  transport?: ChatTransport
): AssistantController {
  if (!singleton) singleton = new AssistantController(identity, transport);
  else singleton.syncIdentity(identity);
  return singleton;
}
