<script lang="ts">
  import { page } from '$app/state';
  import { tick, untrack } from 'svelte';
  import { ArrowLeft, ArrowUp, CircleCheck, Circle, Pencil } from '@lucide/svelte';
  import type { DocDetail, IssueComment, IssueOptions } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import Attachments from '../files/Attachments.svelte';
  import Discussion from '../collaboration/Discussion.svelte';
  import NewPage from './NewPage.svelte';
  import PageActions from './PageActions.svelte';
  import Versions from './Versions.svelte';
  import PageEditor from './PageEditor.svelte';
  import Reader from './Reader.svelte';
  import { dateLabel, directoryPath, headings, pagePath } from './pages';
  import { usePageWrite } from './queries';

  let {
    options,
    detail,
    refresh
  }: { options: IssueOptions; detail: DocDetail; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const doc = $derived(detail.page);
  const canWrite = $derived(session.me.permissions.includes('doc.write'));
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

<div class="flex flex-wrap items-center gap-1 border-b px-3 py-2">
  <Button variant="ghost" href={directoryPath(options.project.key)}><ArrowLeft />All pages</Button>
  {#if doc.parentId}<Button variant="ghost" href={pagePath(doc.parentId)}>
      <ArrowUp />Parent page
    </Button>{/if}
  <span class="grow"></span>
  {#if canWrite && !editing}
    <NewPage {options} {refresh} parent={doc} />
  {/if}
  <Versions {doc} {source} {refresh} />
  {#if canWrite && !editing}
    <Button
      onclick={() =>
        (write.draft.value = { title: doc.title, body: detail.body, version: doc.version })}
    >
      <Pencil />Edit page
    </Button>
    <PageActions {doc} {options} {refresh} />
  {/if}
</div>

<div class="sheet">
  <header>
    <h1 class="text-[clamp(24px,4cqi,34px)] leading-tight font-semibold tracking-tight">
      {doc.title}
    </h1>
    <div class="mt-3 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
      <Avatar person={doc.creator} />
      <span>By {doc.creator.name}</span>
      <span>· Version {doc.version}</span>
      <span>
        · Updated by {doc.editor.name}
        <time datetime={doc.updatedAt}>{dateLabel(doc.updatedAt)}</time>
      </span>
    </div>
  </header>
  <aside aria-label="Page details" class="space-y-4">
    {#if !editing && outline.length}
      <nav aria-label="On this page">
        <h2 class="mb-1 font-semibold">On this page</h2>
        {#each outline as section, index}
          <button
            class={[
              'block w-full rounded-md py-1.5 pr-1 text-secondary-foreground hover:bg-hover',
              section.nested ? 'pl-5' : 'pl-1'
            ]}
            onclick={() => jump(index)}
          >
            {section.label}
          </button>
        {/each}
      </nav>
    {/if}
    <section>
      <h2 class="font-semibold">Linked issues</h2>
      {#if detail.issues.length}
        <p class="my-1 text-xs text-muted-foreground">
          {detail.issues.filter((link) => link.done).length} of {detail.issues.length} done
        </p>
        {#each detail.issues as link (link.issue.id)}
          <a
            class="flex items-start gap-1.5 rounded-md p-1 hover:bg-hover"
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
              <span class="font-medium text-accent-foreground">{link.issue.key}</span>
              {link.issue.title}
            </span>
          </a>
        {/each}
      {:else}<p class="mt-1 text-xs text-muted-foreground">No linked issues.</p>{/if}
    </section>
    <button
      class="rounded-md py-1 font-medium text-accent-foreground hover:underline"
      onclick={() => {
        discussion?.focus();
        discussion?.scrollIntoView({ block: 'start' });
      }}
    >
      Go to discussion
    </button>
  </aside>
  <div class="space-y-6">
    {#if editing}
      <PageEditor {write} {options} {detail} {refresh} />
    {:else}
      <div bind:this={reader}>
        <Reader {source} {detail} {threads} {activeHighlight} thread={showThread} {refresh} />
      </div>
    {/if}
    <div class="border-t pt-4"><Attachments {target} {options} {refresh} /></div>
    <section tabindex="-1" aria-label="Discussion" bind:this={discussion} class="border-t pt-5">
      <h2 class="text-base font-semibold">Discussion</h2>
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

<style>
  .sheet {
    display: grid;
    grid-template-columns: minmax(0, 740px) 210px;
    grid-template-rows: auto 1fr;
    justify-content: center;
    gap: 20px clamp(22px, 4cqi, 56px);
    padding: 36px 28px 80px;
  }
  aside {
    grid-column: 2;
    grid-row: 1/3;
    align-self: start;
    position: sticky;
    top: 20px;
    max-height: 70dvh;
    overflow: auto;
    padding: 3px;
  }
  @container (max-width:820px) {
    .sheet {
      display: flex;
      flex-direction: column;
      padding: 20px 16px 54px;
      gap: 14px;
    }
    aside {
      position: relative;
      top: auto;
      max-height: 32dvh;
      display: flex;
      flex-wrap: wrap;
      gap: 14px;
      align-items: start;
      width: 100%;
      border-bottom: 1px solid var(--border);
    }
    aside > * {
      margin: 0 0 8px;
    }
    aside nav,
    aside section {
      flex: 1 1 150px;
    }
  }
</style>
