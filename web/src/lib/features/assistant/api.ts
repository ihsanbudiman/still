import type { components } from '$lib/api/schema';
import { request } from '$lib/api/client';
import type { AssistantAvailability, ConversationPage } from './types';

export function getAssistant(signal?: AbortSignal): Promise<AssistantAvailability> {
  return request('/api/v1/assistant', { signal });
}

export function listConversations(
  before: string | undefined,
  limit: number,
  signal?: AbortSignal
): Promise<ConversationPage> {
  const query = new URLSearchParams({ limit: String(limit) });
  if (before) query.set('before', before);
  return request('/api/v1/assistant/conversations', { query, signal });
}

export function deleteConversation(
  id: string,
  retryKey: string,
  signal?: AbortSignal
): Promise<components['schemas']['BatchResult']> {
  return request('/api/v1/assistant/conversations/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}
