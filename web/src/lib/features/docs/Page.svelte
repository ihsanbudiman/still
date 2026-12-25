<script lang="ts">
  import { page } from '$app/state';
  import { tick, untrack, type Snippet } from 'svelte';
  import {
    Bot,
    ArrowUp,
    ChevronDown,
    CircleCheck,
    Circle,
    MessageSquare,
    Pencil,
    X
  } from '@lucide/svelte';
  import { relativeTime } from '$lib/relative-time';
  import type { DocDetail, IssueComment, IssueOptions } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import { ProgressRing } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import Attachments from '../files/Attachments.svelte';
  import Discussion from '../collaboration/Discussion.svelte';
  import type { IssueSeed } from '../board/configuration';
  import NewPage from './NewPage.svelte';
  import PageActions from './PageActions.svelte';
  import Versions from './Versions.svelte';
  import PageEditor from './PageEditor.svelte';
  import Reader from './Reader.svelte';
  import { dateLabel, headings, pagePath } from './pages';
  import { usePageWrite } from './queries';
  import { useAssistant } from '$lib/features/assistant/context.svelte';
  import { canShowEntry } from '$lib/features/assistant/availability';

  let {
    options,
    detail,
    refresh,
    header,
    createIssue,
    children
  }: {
    options: IssueOptions;
    detail: DocDetail;
    refresh: () => Promise<void>;
    header: Snippet<[string, Snippet?]>;
    createIssue?: (seed: IssueSeed) => void;
    children: Snippet;
  } = $props();
  let expanded = $state(false);
  const detailsId = $props.id();
  const session = useSession();
  const assistant = useAssistant();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const showAssistant = $derived(!!assistant && canShowEntry(assistant.status, admin));
  const doc = $derived(detail.page);
  const canWrite = $derived(session.me.permissions.includes('doc.write'));
  $effect(() => {
    if (!assistant) return;
    const info = { id: doc.id, title: doc.title };
    assistant.setDoc(info);
    return () => assistant.clearDoc(info.id);
  });
  const target = $derived({ kind: 'doc' as const, id: doc.id });
  const source = $derived({
    options,
    target,
    issues: detail.issues.map((link) => link.issue),
    uploaded: () => void refresh()
  });
  const write = untrack(() => usePageWrite(options.project.id, 'edit', doc.id));
  const editing = $derived(canWrite && !!write.draft.value);
  const outline = $derived(headings(detail.body));
  const done = $derived(detail.issues.filter((link) => link.done).length);
  let editor = $state<ReturnType<typeof PageEditor>>();
  let reader = $state<HTMLDivElement>();
  let discussion = $state<HTMLElement>();
  let threads = $state.raw<IssueComment[]>([]);
  let active = $state<{ url: string; id: string }>();
  const activeComment = $derived(active?.url === page.url.href ? active.id : undefined);
  let activeHighlight = $state<string>();
  const wrongVersion = $derived(
    threads.find(({ anchor }) => anchor && anchor.placementVersion !== doc.version)?.anchor
      ?.placementVersion
  );
  // Page and discussion can finish on opposite sides of a save. Refresh
  // once per mismatched pair and keep stale highlights off the page.
  let reconciled = '';
  $effect(() => {
    if (!wrongVersion) return;
    const mismatch = doc.version + '/' + wrongVersion;
    if (reconciled === mismatch) return;
    reconciled = mismatch;
    untrack(() => void refresh());
  });

  function jump(index: number) {
    const article = reader?.querySelector<HTMLElement>('[role="article"]');
    article?.focus({ preventScroll: true });
    article?.querySelectorAll('h1,h2,h3')[index]?.scrollIntoView({ block: 'start' });
  }
  async function showPassage(id: string) {
    activeHighlight = id;
    await tick();
    reader?.querySelector<HTMLElement>('[role="article"]')?.focus({ preventScroll: true });
    reader
      ?.querySelector('[data-thread="' + CSS.escape(id) + '"]')
      ?.scrollIntoView({ block: 'center' });
  }
  function showThread(id: string) {
    activeHighlight = undefined;
    active = { url: page.url.href, id };
    // Clicking the same highlight twice won't remount the discussion row.
    const row = discussion?.querySelector<HTMLElement>('#comment-' + CSS.escape(id));
    row?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: 'center' });
  }
</script>

{#snippet actions()}
  <Versions {doc} body={detail.body} {source} {refresh} />
  {#if showAssistant}
    <Button
      variant="ghost"
      class="@max-[600px]:w-[30px] @max-[600px]:px-0"
      aria-label="Ask assistant"
      title="Ask assistant"
      aria-keyshortcuts="A"
      onclick={() => assistant?.openPanel()}
    >
      <Bot /><span class="@max-[600px]:hidden">Ask assistant</span>
    </Button>
  {/if}
  {#if editing}
    {const status = $derived(editor?.status())}
    <Button
      variant="ghost"
      class="@max-[600px]:w-[30px] @max-[600px]:px-0"
      aria-label="Discard draft"
      title="Discard draft"
      data-page-save
      disabled={status?.busy ?? true}
      onclick={() => editor?.discard()}
    >
      <X class="hidden @max-[600px]:block" /><span class="@max-[600px]:hidden">Discard</span>
    </Button>
    <Button
      variant="outline"
      aria-label={status?.label ?? 'Save page'}
      title="Ctrl / ⌘ + S"
      aria-keyshortcuts="Control+S Meta+S"
      data-page-save
      disabled={status?.disabled ?? true}
      onclick={() => editor?.submit()}
    >
      {!status || status.label === 'Save page' ? 'Save' : status.label}
    </Button>
  {:else if canWrite}
    <Button
      variant="ghost"
      class="@max-[600px]:w-[30px] @max-[600px]:px-0"
      aria-label="Edit page"
      title="Edit page"
      onclick={() =>
        (write.draft.value = { title: doc.title, body: detail.body, version: doc.version })}
    >
      <Pencil /><span class="@max-[600px]:hidden">Edit</span>
    </Button>
    <PageActions {doc} {options} {refresh} />
  {/if}
{/snippet}

{@render header(doc.title, actions)}
<div class="relative min-h-0 flex-1 overflow-auto scroll-py-12">
  {@render children()}
  <div class="sheet">
    <header>
      <h1 class={['text-balance font-semibold tracking-[-0.028em]', { 'sr-only': editing }]}>
        {doc.title}
      </h1>
      <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted-foreground">
        <Avatar person={doc.creator} />
        <span class="text-secondary-foreground">{doc.creator.name}</span>
        <span>·</span>
        <time
          datetime={doc.updatedAt}
          title={'Version ' +
            doc.version +
            ' · Edited by ' +
            doc.editor.name +
            ' · ' +
            dateLabel(doc.updatedAt)}
        >
          Edited {relativeTime(doc.updatedAt)}
          <span class="sr-only">
            by {doc.editor.name} · Version {doc.version} · {dateLabel(doc.updatedAt)}
          </span>
        </time>
        <button
          type="button"
          aria-label="Page details"
          aria-controls={detailsId}
          aria-expanded={expanded}
          class="disclosure ml-auto items-center gap-1 rounded-md px-1.5 text-xs hover:bg-hover hover:text-foreground"
          onclick={() => (expanded = !expanded)}
        >
          Page details <ChevronDown class={expanded ? 'rotate-180' : ''} />
        </button>
      </div>
    </header>
    <aside
      id={detailsId}
      aria-label="Page details"
      class={['space-y-6 text-muted-foreground', { expanded }]}
    >
      {#if doc.parentId}
        <a
          class="flex items-center gap-2 rounded-md py-1 hover:text-foreground"
          href={pagePath(doc.parentId)}
        >
          <ArrowUp />Parent page
        </a>
      {/if}
      {#if !editing && outline.length}
        <nav aria-label="On this page">
          <h2 class="mb-1.5 text-xs font-medium">On this page</h2>
          <div class="border-l">
            {#each outline as section, index}
              <button
                class={[
                  'block w-full py-1 pr-3 hover:text-foreground focus-visible:-outline-offset-2 pointer-coarse:min-h-9',
                  section.nested ? 'pl-6' : 'pl-3'
                ]}
                onclick={() => jump(index)}
              >
                {section.label}
              </button>
            {/each}
          </div>
        </nav>
      {/if}
      <section>
        <h2 class="mb-1.5 text-xs font-medium">Linked issues</h2>
        {#if detail.issues.length}
          <p class="mb-1 flex items-center gap-2.5 text-xs tabular-nums">
            <ProgressRing {done} total={detail.issues.length} />
            <span class="text-muted-foreground">done</span>
          </p>
          {#each detail.issues as link (link.issue.id)}
            <a
              class="relative flex items-start gap-1.5 rounded-md py-1 hover:text-foreground focus-visible:-outline-offset-2 pointer-coarse:min-h-9"
              href={'/issue/' + encodeURIComponent(link.issue.key)}
            >
              {#if link.done}<CircleCheck class="mt-0.5 text-accent-foreground" /><span
                  class="sr-only"
                >
                  Done
                </span>{:else}<Circle class="mt-0.5 text-muted-foreground" /><span class="sr-only">
                  Open
                </span>{/if}
              <span>
                <span class="font-medium text-secondary-foreground">{link.issue.key}</span>
                {link.issue.title}
              </span>
            </a>
          {/each}
        {:else}<p class="mt-1 text-xs text-muted-foreground">No linked issues.</p>{/if}
      </section>
      <div class="flex flex-col items-start gap-1">
        <button
          class="flex items-center gap-2 rounded-md py-1 hover:text-foreground pointer-coarse:min-h-9"
          onclick={() => {
            discussion?.focus();
            discussion?.scrollIntoView({ block: 'start' });
          }}
        >
          <MessageSquare /> Go to discussion
        </button>
        {#if canWrite && !editing}
          <NewPage {options} {refresh} parent={doc} />
        {/if}
      </div>
    </aside>
    <div>
      {#if editing}
        <PageEditor bind:this={editor} {write} {options} {detail} {refresh} />
      {:else}
        <div bind:this={reader}>
          <Reader
            {source}
            {detail}
            {threads}
            {activeHighlight}
            thread={showThread}
            {refresh}
            {createIssue}
          />
        </div>
      {/if}
      <div class="mt-8"><Attachments {target} {options} {refresh} /></div>
      <section
        tabindex="-1"
        aria-label="Discussion"
        bind:this={discussion}
        class="mt-6 border-t pt-6"
      >
        <Discussion
          {target}
          {options}
          {refresh}
          {activeComment}
          onThreads={(items) => (threads = items)}
          selectComment={editing || wrongVersion ? undefined : showPassage}
        />
      </section>
    </div>
  </div>
</div>

<style>
  .sheet {
    display: grid;
    grid-template-columns: minmax(0, 700px) 210px;
    grid-template-rows: auto 1fr;
    justify-content: center;
    gap: 18px 56px;
    padding: 44px 28px 90px;
  }
  h1:not(.sr-only) {
    margin-bottom: 14px;
    font-size: 34px;
    line-height: 1.15;
  }
  .disclosure {
    display: none;
  }
  aside {
    grid-column: 2;
    grid-row: 1/3;
    align-self: start;
    position: sticky;
    top: 44px;
    max-height: calc(100dvh - 160px);
    overflow: auto;
    padding: 3px;
    margin: -3px;
  }
  @container (max-width:980px) {
    .sheet {
      grid-template-columns: minmax(0, 700px);
      grid-template-rows: auto;
    }
    .disclosure {
      display: inline-flex;
      min-height: 28px;
      margin-block: -4px;
    }
    aside {
      display: none;
      grid-area: auto;
      position: relative;
      top: auto;
      max-height: 32dvh;
      border-bottom: 1px solid var(--border);
    }
    aside.expanded {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(min(190px, 100%), 1fr));
      gap: 16px;
      padding-bottom: 12px;
      align-items: start;
    }
    aside > * {
      margin: 0;
    }
  }
  @container (max-width:560px) {
    .sheet {
      padding: 24px 18px 60px;
    }
    h1:not(.sr-only) {
      font-size: 27px;
    }
  }
</style>
