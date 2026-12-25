import { getContext, hasContext, setContext } from 'svelte';
import { createQuery } from '@tanstack/svelte-query';
import { useSession } from '$lib/state/session';
import { getAssistant } from './api';
import {
  assistantIdentity,
  getAssistantController,
  type AssistantController
} from './controller.svelte';

const key = Symbol('assistant');

/** Shares the one panel state with a signed-in shell, which also renders the panel. */
export function provideAssistant(): AssistantController {
  const session = useSession();
  const assistant = getAssistantController(assistantIdentity(session.me));
  setContext(key, assistant);
  const availability = createQuery(() => ({
    queryKey: [...session.scope, 'assistant', 'status'],
    queryFn: ({ signal }) => getAssistant(signal),
    enabled: session.verified
  }));
  $effect(() => {
    assistant.syncIdentity(assistantIdentity(session.me));
  });
  $effect(() => {
    assistant.setAvailability(
      availability.data,
      availability.error,
      availability.isPending,
      async () => {
        await availability.refetch();
      }
    );
  });
  return assistant;
}

export function useAssistant(): AssistantController | undefined {
  return hasContext(key) ? getContext<AssistantController>(key) : undefined;
}
