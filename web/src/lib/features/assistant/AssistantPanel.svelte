<script lang="ts">
  import { tick } from 'svelte';
  import { Dialog as DialogPrimitive } from 'bits-ui';
  import { useQueryClient } from '@tanstack/svelte-query';
  import { ArrowDown } from '@lucide/svelte';
  import { Button } from '$lib/design-system';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import {
    availabilityMessage,
    canShowEntry,
    canUseComposer,
    composerBlockReason
  } from './availability';
  import { characterCount, messageTooLong } from './composer';
  import { useAssistant } from './context.svelte';
  import { suggestionsFor } from './suggestions';
  import type { ActionDecision, AssistantActionStatus } from './types';
  import ActionCard from './ActionCard.svelte';
  import AssistantHistory from './AssistantHistory.svelte';
  import ChatEmpty from './ChatEmpty.svelte';
  import ChatMessage from './ChatMessage.svelte';
  import ChatNotice from './ChatNotice.svelte';
  import Composer from './Composer.svelte';
  import ContextChip from './ContextChip.svelte';
  import PanelHeader from './PanelHeader.svelte';

  const controller = useAssistant()!;
  const session = useSession();
  const client = useQueryClient();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));

  let historyOpen = $state(false);
  let announcement = $state('');
  let messageList = $state<HTMLDivElement | null>(null);
  let composer = $state<HTMLTextAreaElement | null>(null);
  let panelElement = $state<HTMLElement | null>(null);
  let atBottom = $state(true);
  let showJump = $state(false);
  let lastOpenRequest = 0;
  let lastContent = '';
  let previousStatus = controller.chat.status;
  let previousRestoring = controller.restoring;
  const lastActionStatus = new Map<string, AssistantActionStatus>();

  const status = $derived(controller.status);
  const blockReason = $derived(composerBlockReason(status));
  const blockMessage = $derived(blockReason ? availabilityMessage(blockReason, admin) : undefined);
  const canSend = $derived(canUseComposer(status));
  const restoring = $derived(controller.restoring);
  const answering = $derived(
    controller.chat.status === 'sending' || controller.chat.status === 'streaming'
  );
  const busyAnswer = $derived(answering && !restoring);
  const waitingApproval = $derived(controller.chat.status === 'waiting_for_approval');
  const length = $derived(characterCount(controller.draft));
  const canSubmit = $derived(
    canSend &&
      !busyAnswer &&
      !waitingApproval &&
      !restoring &&
      length > 0 &&
      !messageTooLong(controller.draft) &&
      controller.draft.trim().length > 0
  );
  const resolved = $derived(controller.resolved);
  const suggestions = $derived(suggestionsFor(resolved?.kind));
  const loadingConversation = $derived(
    restoring ||
      (!!controller.pendingConversationId &&
        controller.chat.messages.length === 0 &&
        controller.open &&
        !controller.chat.error)
  );
  const showEmpty = $derived(
    controller.chat.messages.length === 0 &&
      !controller.chat.streamingText &&
      controller.chat.steps.length === 0 &&
      !loadingConversation &&
      !busyAnswer &&
      !controller.chat.error &&
      !historyOpen
  );

  $effect(() => {
    controller.open;
    controller.identity;
    controller.chat.conversationId;
    controller.pendingConversationId;
    controller.restoring;
    controller.persist();
  });

  $effect(() => {
    if (controller.open) void controller.ensureRestored();
  });

  $effect(() => {
    const request = controller.openRequests;
    if (request === lastOpenRequest) return;
    lastOpenRequest = request;
    if (!controller.open) return;
    void tick().then(() => {
      if (!controller.open) return;
      if (canSend && composer) composer.focus();
      else panelElement?.focus();
    });
  });

  $effect(() => {
    if (!controller.open) return;
    void tick().then(() => {
      if (!controller.open || !messageList) return;
      if (atBottom) {
        messageList.scrollTop = messageList.scrollHeight;
        showJump = false;
      }
    });
  });

  $effect(() => {
    const content =
      controller.chat.messages.length +
      ':' +
      controller.chat.streamingText.length +
      ':' +
      controller.chat.steps.length;
    if (content === lastContent) return;
    lastContent = content;
    const element = messageList;
    if (!element) return;
    if (atBottom) {
      void tick().then(() => {
        if (atBottom && messageList) {
          messageList.scrollTop = messageList.scrollHeight;
          showJump = false;
        }
      });
    } else {
      showJump = true;
    }
  });

  $effect(() => {
    const nextStatus = controller.chat.status;
    const isRestoring = controller.restoring;
    const wasAnswering = previousStatus === 'sending' || previousStatus === 'streaming';
    const nowAnswering = nextStatus === 'sending' || nextStatus === 'streaming';
    if (wasAnswering && !nowAnswering && !isRestoring && !previousRestoring) {
      const last = controller.chat.messages.at(-1);
      if (last?.role === 'assistant') announcement = last.text || 'Answer ready.';
      else if (controller.chat.error) announcement = 'The assistant could not answer.';
    }
    previousStatus = nextStatus;
    previousRestoring = isRestoring;
  });

  $effect(() => {
    let refresh = false;
    const seen = new Set<string>();
    for (const action of controller.chat.actions) {
      seen.add(action.id);
      const previous = lastActionStatus.get(action.id);
      if (
        (previous === 'pending' || previous === 'running') &&
        (action.status === 'done' || action.status === 'partial')
      )
        refresh = true;
      lastActionStatus.set(action.id, action.status);
    }
    for (const id of [...lastActionStatus.keys()]) {
      if (!seen.has(id)) lastActionStatus.delete(id);
    }
    if (refresh) void refreshAfterAction();
  });

  function actionFor(id: string) {
    return controller.chat.actions.find((action) => action.id === id);
  }

  async function refreshAfterAction() {
    const refreshed = await controller.refreshAfterAction();
    if (!refreshed) await client.invalidateQueries({ queryKey: session.scope });
    await client.invalidateQueries({ queryKey: [...session.scope, 'assistant', 'conversations'] });
  }

  async function decide(actionId: string, decision: ActionDecision): Promise<boolean> {
    return controller.chat.decide(actionId, decision);
  }

  function submit(text: string) {
    if (
      !canSend ||
      busyAnswer ||
      waitingApproval ||
      restoring ||
      messageTooLong(text) ||
      !text.trim()
    )
      return;
    controller.draft = '';
    void controller.chat.send(text.trim(), resolved?.ref);
  }

  function send() {
    submit(controller.draft);
  }

  function chooseSuggestion(text: string) {
    if (!canSend || busyAnswer || waitingApproval || restoring) return;
    controller.draft = text;
    submit(text);
  }

  function startNew() {
    controller.newConversation();
    historyOpen = false;
    void tick().then(() => composer?.focus());
  }

  function onScroll() {
    const element = messageList;
    if (!element) return;
    const distance = element.scrollHeight - element.scrollTop - element.clientHeight;
    atBottom = distance < 40;
    showJump = !atBottom;
  }

  function jumpToLatest() {
    const element = messageList;
    if (!element) return;
    element.scrollTop = element.scrollHeight;
    atBottom = true;
    showJump = false;
  }

  function shortcut(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    )
      return;
    if (event.key.toLowerCase() !== 'a') return;
    if (controller.open || !canShowEntry(controller.status, admin)) return;
    if (
      event.target instanceof HTMLElement &&
      (event.target.isContentEditable ||
        event.target.closest(
          'input,textarea,select,[role="combobox"],[role="textbox"],[data-rich-editor]'
        ))
    )
      return;
    if (
      document.querySelector(
        '[role="dialog"]:not([data-issue-panel]),[role="menu"],[role="listbox"]'
      )
    )
      return;
    event.preventDefault();
    controller.openPanel();
  }
</script>

<svelte:window onkeydown={shortcut} />

{#snippet blockedNotice()}
  {#if blockMessage}
    <ChatNotice title={blockMessage.title} text={blockMessage.text}>
      {#snippet actions()}
        {#if blockMessage?.settingsLink}
          <Button variant="outline" size="sm" href="/admin/ai">Open AI settings</Button>
        {/if}
      {/snippet}
    </ChatNotice>
  {/if}
{/snippet}

{#snippet continueButton()}
  <Button variant="outline" size="sm" onclick={() => void controller.chat.continueConversation()}>
    Continue
  </Button>
{/snippet}

<DialogPrimitive.Root
  open={controller.open}
  onOpenChange={(value) => {
    if (!value) controller.closePanel();
  }}
>
  <DialogPrimitive.Portal>
    <DialogPrimitive.Content
      bind:ref={panelElement}
      tabindex={-1}
      class="assistant-panel"
      trapFocus={false}
      preventScroll={false}
      preventBodyPointerEvents={false}
      onOpenAutoFocus={(event) => {
        event.preventDefault();
        void tick().then(() => {
          if (canSend && composer) composer.focus();
          else panelElement?.focus();
        });
      }}
      onInteractOutside={(event) => event.preventDefault()}
      onEscapeKeydown={(event) => {
        if (event.isComposing) event.preventDefault();
      }}
    >
      <DialogPrimitive.Title class="sr-only">Assistant</DialogPrimitive.Title>
      <DialogPrimitive.Description class="sr-only">
        Ask questions about your work and approve proposed changes.
      </DialogPrimitive.Description>
      <PanelHeader
        issueKey={controller.hiddenIssueKey}
        {historyOpen}
        close={() => controller.closePanel()}
        toggleHistory={() => (historyOpen = !historyOpen)}
        {startNew}
      />

      {#if historyOpen}
        <AssistantHistory
          onOpen={(id) => {
            void controller.openConversation(id);
          }}
          onDeleted={(id) => {
            if (controller.chat.conversationId === id) controller.newConversation();
          }}
          onBack={() => (historyOpen = false)}
        />
      {:else}
        <div class="assistant-body">
          {#if controller.statusPending && !status}
            <p class="unavailable loading" role="status">Checking the assistant…</p>
          {:else if controller.statusError && !status}
            <div class="unavailable">
              <ChatNotice error text={failure(controller.statusError)}>
                {#snippet actions()}
                  <Button variant="outline" size="sm" onclick={() => void controller.retryStatus()}>
                    Retry
                  </Button>
                {/snippet}
              </ChatNotice>
            </div>
          {:else if (blockReason === 'not_configured' || blockReason === 'disabled') && blockMessage}
            <div class="unavailable">{@render blockedNotice()}</div>
          {:else}
            <div class="messages-wrap">
              <div
                bind:this={messageList}
                {@attach focusWhenScrollable}
                onscroll={onScroll}
                class="messages"
                role="region"
                aria-label="Conversation"
              >
                {#if loadingConversation}
                  <p class="loading" role="status">Loading conversation…</p>
                {:else if showEmpty}
                  <ChatEmpty
                    context={resolved?.kind}
                    suggestions={canSend ? suggestions : []}
                    disabled={!canSend || busyAnswer || waitingApproval || restoring}
                    choose={chooseSuggestion}
                  />
                {/if}

                {#each controller.chat.messages as message (message.id)}
                  <ChatMessage role={message.role} text={message.text} steps={message.steps}>
                    {#each message.actionIds as actionId (actionId)}
                      {const action = $derived(actionFor(actionId))}
                      {#if action}
                        <ActionCard
                          {action}
                          busy={controller.chat.pendingDecisions.includes(actionId)}
                          error={controller.chat.actionErrors[actionId]}
                          onDecide={decide}
                          onRetry={() => void controller.chat.retry()}
                        />
                      {/if}
                    {/each}
                  </ChatMessage>
                {/each}

                {#if busyAnswer}
                  <ChatMessage
                    role="assistant"
                    text={controller.chat.streamingText}
                    steps={controller.chat.steps}
                    waiting
                  />
                {/if}

                {#if controller.chat.error}
                  <ChatNotice error text={controller.chat.error.message}>
                    {#snippet actions()}
                      {#if controller.chat.error?.code === 'model_unavailable'}
                        <Button variant="outline" size="sm" onclick={startNew}>
                          Start a new conversation
                        </Button>
                      {:else}
                        {#if controller.chat.error?.retryable}
                          <!-- Retry already continues a stored question. -->
                          <Button
                            variant="outline"
                            size="sm"
                            onclick={() => void controller.chat.retry()}
                          >
                            Retry
                          </Button>
                        {:else if controller.chat.canContinue && !busyAnswer}
                          {@render continueButton()}
                        {/if}
                      {/if}
                    {/snippet}
                  </ChatNotice>
                {:else if controller.chat.canContinue && !busyAnswer && !waitingApproval}
                  <div>{@render continueButton()}</div>
                {/if}
              </div>
              {#if showJump}
                <Button variant="outline" size="sm" class="jump" onclick={jumpToLatest}>
                  <ArrowDown /><span class="leading-[18px]">Jump to latest</span>
                </Button>
              {/if}
            </div>

            <div class="composer-area">
              {#if blockMessage}
                {@render blockedNotice()}
              {:else}
                <Composer
                  bind:value={controller.draft}
                  bind:ref={composer}
                  disabled={restoring}
                  {canSubmit}
                  answering={busyAnswer}
                  hint={waitingApproval
                    ? 'Decide the pending action before sending another message.'
                    : undefined}
                  {send}
                  stop={() => controller.chat.stop()}
                >
                  {#snippet context()}
                    {#if resolved}
                      <ContextChip
                        label={resolved.label}
                        remove={() => controller.dismissContext()}
                      />
                    {/if}
                  {/snippet}
                </Composer>
              {/if}
              <p class="disclaimer">
                Answers can be wrong. Messages and the Still content needed to answer go to {status?.provider ||
                  'the configured provider'}, {status?.model || 'the configured model'}.
              </p>
            </div>
          {/if}
        </div>
      {/if}

      <p class="sr-only" role="status" aria-live="polite" aria-atomic="true">{announcement}</p>
    </DialogPrimitive.Content>
  </DialogPrimitive.Portal>
</DialogPrimitive.Root>

<style>
  :global(.assistant-panel) {
    --assistant-inset: 16px;
    position: fixed;
    z-index: 44;
    inset: 8px 8px 8px auto;
    width: 470px;
    display: flex;
    flex-direction: column;
    background: var(--background);
    box-shadow: var(--popup);
    border-radius: 12px;
    overflow: hidden;
    outline: 0;
    animation: ds-slide-in 0.2s cubic-bezier(0.2, 0.9, 0.3, 1);
  }
  :global(.assistant-panel:focus) {
    outline: 0;
  }
  @media (max-width: 860px) {
    :global(.assistant-panel) {
      inset: 0;
      width: 100%;
      border-radius: 0;
    }
  }
  .assistant-body,
  .messages-wrap {
    position: relative;
    display: flex;
    flex: 1;
    min-height: 0;
    flex-direction: column;
  }
  .unavailable {
    padding: 16px var(--assistant-inset);
  }
  .loading,
  .disclaimer {
    color: var(--muted-foreground);
  }
  .messages {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 16px;
    padding: 16px var(--assistant-inset);
    overflow-y: auto;
  }
  .messages:focus-visible {
    outline-offset: -2px;
  }
  .messages > :global(*) {
    flex: none;
  }
  .messages-wrap > :global(.jump) {
    position: absolute;
    right: var(--assistant-inset);
    bottom: 12px;
    background: var(--popover);
    box-shadow: var(--popup);
  }
  .composer-area {
    flex: none;
    padding: 12px var(--assistant-inset);
    border-top: 1px solid var(--border);
  }
  .disclaimer {
    margin-top: 8px;
    font-size: 11.5px;
    line-height: 16px;
    overflow-wrap: anywhere;
  }
</style>
