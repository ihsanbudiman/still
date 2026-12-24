<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { FileText, Plus, X } from '@lucide/svelte';
  import {
    editLink,
    getDocs,
    getLinks,
    linkDoc,
    linkIssue,
    searchIssues,
    unlinkIssue,
    type BatchResult,
    type IssueLink,
    type IssueOptions
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { Badge, Select } from '$lib/design-system';
  import { failure, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import IssueType from '../board/IssueType.svelte';
  import { useWrite } from '../issues/write';
  import { relationships } from './relationships';
  import ReadError from './ReadError.svelte';
  import Pager from './Pager.svelte';

  let {
    options,
    issueId,
    refresh,
    openIssue
  }: {
    options: IssueOptions;
    issueId: string;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
  } = $props();

  const kinds = Object.entries(relationships).map(([value, label]) => ({ value, label }));
  type Form = {
    type: 'issue' | 'doc';
    kind: string;
    text: string;
    page: number;
    selected?: string;
  };
  const session = useSession();

  const project = $derived(options.project);
  const { draft, save } = untrack(() =>
    useWrite<Form, BatchResult | IssueLink>(project.id, issueId, 'links')
  );
  const form = $derived(draft.value);
  let page = $state(1);
  let search = $state<HTMLInputElement>();
  let term = $state('');
  let status = $state('');

  const links = createQuery(() => {
    const params = new URLSearchParams({ page: String(page), limit: '10' });
    return {
      queryKey: [...session.scope, 'issueLinks', project.id, issueId, params.toString()],
      queryFn: ({ signal }) => getLinks(issueId, params, signal)
    };
  });
  const denied = $derived(links.isError && !retryable(links.error));
  const data = $derived(denied ? undefined : links.data);
  const writable = $derived(!denied && session.me.permissions.includes('link.write'));
  $effect(() => {
    if (data && page > Math.max(1, data.pageCount)) page = Math.max(1, data.pageCount);
  });

  const text = $derived(form?.text.trim() ?? '');
  $effect(() => {
    const value = text;
    const timer = setTimeout(() => (term = value), 180);
    return () => clearTimeout(timer);
  });
  const results = createQuery(() => {
    const { key, id } = project;
    const docs = form?.type === 'doc';
    const params = new URLSearchParams({ q: term, limit: '15' });
    if (docs) params.set('page', String(form?.page ?? 1));
    else params.set('project', key);
    return {
      queryKey: [...session.scope, docs ? 'docTree' : 'search', id, 'links', params.toString()],
      enabled: writable && !!form && text === term,
      queryFn: async ({ signal }) => {
        if (docs) {
          const { items, pageCount } = await getDocs(key, params, signal);
          return {
            pageCount,
            items: items
              .filter((item) => item.projectId === id)
              .map((item) => ({ id: item.id, label: item.title }))
          };
        }
        const matches = await searchIssues(params, signal);
        return {
          pageCount: 1,
          items: matches
            .filter((item) => item.key.startsWith(key + '-'))
            .map((item) => ({ id: item.id, label: item.key + ' · ' + item.title }))
        };
      }
    };
  });
  const matches = $derived(
    text !== term || results.isError
      ? undefined
      : results.data?.items.filter((item) => item.id !== issueId)
  );
  const selected = $derived(matches?.find((item) => item.id === form?.selected));
  $effect(() => {
    if (form?.type === 'doc' && text === term && results.isSuccess) {
      const last = Math.max(1, results.data.pageCount);
      if (form.page > last) update({ page: last, selected: undefined });
    }
  });

  async function start(type: Form['type']) {
    if (form || draft.pending) return;
    draft.reset();
    status = '';
    draft.value = { type, kind: 'relates', text: '', page: 1 };
    await tick();
    search?.focus();
  }
  function update(change: Partial<Form>) {
    if (form) draft.value = { ...form, ...change };
  }
  async function add() {
    if (!selected || !writable || !form || draft.pending) return;
    const id = selected.id;
    let result;
    if (form.type === 'doc') {
      const input = { docId: id, linked: true };
      result = await save(input, (key) => linkDoc(issueId, input, key));
    } else {
      const input = { targetId: id, kind: form.kind };
      result = await save(input, (key) => linkIssue(issueId, input, key));
    }
    if (result) status = 'Link added.';
    if (result || draft.conflict) await refresh();
  }
  // Show the new relationship right away. It goes back if the save fails.
  let changing = $state.raw<{ id: string; kind: string }>();
  async function relate(link: IssueLink, kind: string) {
    if (!writable || draft.pending || form || kind === link.kind) return;
    status = '';
    changing = { id: link.id, kind };
    const input = { issueId, expected: link.kind, kind };
    try {
      const result = await save({ linkId: link.id, ...input }, (key) =>
        editLink(link.id, input, key)
      );
      if (result) status = 'Relationship changed.';
      if (result || draft.conflict) await refresh();
    } finally {
      changing = undefined;
    }
  }
  async function unlink(type: Form['type'], id: string) {
    if (!writable || draft.pending || form) return;
    status = '';
    const input = { docId: id, linked: false };
    const result =
      type === 'doc'
        ? await save(input, (key) => linkDoc(issueId, input, key))
        : await save({ linkId: id }, (key) => unlinkIssue(id, key));
    if (result) {
      status = 'Link removed.';
      await refresh();
    }
  }
</script>

{#snippet header(kind: Form['type'])}
  {const name = $derived(kind === 'issue' ? 'Link issue' : 'Link page')}
  <div class="mt-[22px] mb-2 flex gap-2 items-center">
    <h3 class="font-semibold grow">{kind === 'issue' ? 'Linked issues' : 'Linked docs'}</h3>
    {#if writable && !form}
      <Button
        size="icon-sm"
        variant="ghost"
        title={name}
        aria-label={name}
        disabled={draft.pending}
        onclick={() => start(kind)}
      >
        <Plus />
      </Button>
    {/if}
  </div>
  {#if writable && form?.type === kind}
    <div class="border rounded-lg p-2 mb-2 space-y-2">
      {#if form.type === 'issue'}
        <label class="field">
          Relationship
          <Select
            label="Relationship"
            disabled={draft.pending}
            options={kinds}
            bind:value={() => (form?.type === 'issue' ? form.kind : ''), (kind) => update({ kind })}
          />
        </label>
      {/if}
      <input
        bind:this={search}
        class="control"
        maxlength="200"
        aria-label={form.type === 'issue' ? 'Search issues' : 'Search pages'}
        placeholder={form.type === 'issue' ? 'Search by issue key or title' : 'Search pages'}
        value={form.text}
        disabled={draft.pending}
        oninput={(e) => update({ text: e.currentTarget.value, selected: undefined, page: 1 })}
      />
      {#if text !== term || results.isPending}
        <p role="status">Searching…</p>
      {:else if results.isError}
        <ReadError error={results.error} retry={() => results.refetch()} />
      {:else}
        <div class="max-h-44 overflow-y-auto">
          {#each matches ?? [] as match (match.id)}
            <button
              type="button"
              aria-pressed={selected?.id === match.id}
              disabled={draft.pending}
              class="block w-full rounded-md text-start truncate px-2 py-1.5 hover:bg-hover aria-pressed:bg-accent aria-pressed:text-accent-foreground focus-visible:-outline-offset-2"
              title={match.label}
              onclick={() => update({ selected: match.id })}
            >
              {match.label}
            </button>
          {:else}
            <p class="text-muted-foreground">No matches.</p>
          {/each}
        </div>
        <Pager
          name="page results"
          page={form.page}
          total={results.data?.pageCount ?? 1}
          go={(n) => update({ page: n, selected: undefined })}
        />
      {/if}
      <div class="flex gap-1 justify-end">
        <Button size="sm" variant="ghost" disabled={draft.pending} onclick={() => draft.reset()}>
          Cancel
        </Button>
        <Button size="sm" disabled={draft.pending || !selected} onclick={add}>Add link</Button>
      </div>
    </div>
  {/if}

  {#if draft.error && form?.type === kind}<p role="alert">{failure(draft.error)}</p>{/if}
{/snippet}

{@render header('issue')}
{#if draft.error && !form}<p role="alert">{failure(draft.error)}</p>{/if}
{#if status}<p role="status" class="text-muted-foreground">{status}</p>{/if}
{#if links.isError}
  <ReadError error={links.error} retry={() => links.refetch()} />
{/if}
{#if links.isPending}
  <p role="status">Loading links…</p>
{:else if data}
  {#if !data.issueCount}
    <p class="text-muted-foreground">
      Nothing linked. Show what blocks this, or what it relates to.
    </p>
  {:else if data.issues.length}
    <div class="ds-box">
      {#each data.issues as link (link.id)}
        {const column = $derived(options.columns.find((x) => x.id === link.issue.columnId))}
        <div class="ds-list-row">
          {#if writable}
            <Select
              variant="ghost"
              class="-ms-2 shrink-0 px-2 font-normal text-muted-foreground"
              label={'Relationship to ' + link.issue.key}
              title="Change relationship"
              disabled={draft.pending || !!form}
              options={kinds}
              bind:value={
                () => (changing?.id === link.id ? changing.kind : link.kind),
                (kind) => void relate(link, kind)
              }
            />
          {/if}
          <button
            type="button"
            class="flex flex-wrap items-center gap-x-2 min-w-0 grow min-h-[30px] rounded-[7px] px-2 py-1 hover:bg-hover-strong {writable
              ? ''
              : '-ms-2'}"
            title={link.issue.title}
            onclick={() => openIssue(link.issue.key)}
          >
            {#if !writable}
              <span class="text-muted-foreground">{relationships[link.kind] ?? link.kind}</span>
            {/if}
            <span class="inline-flex items-center gap-1">
              <IssueType type={link.issue.type} />{link.issue.key}
            </span>
            <span class="text-start truncate">{link.issue.title}</span>
          </button>
          {#if column}
            <Badge variant="tinted" tone={column.color}>{column.name}</Badge>
          {/if}
          {#if writable}
            <Button
              size="icon-sm"
              variant="ghost"
              title="Remove link"
              aria-label={'Remove link to ' + link.issue.key}
              disabled={draft.pending || !!form}
              onclick={() => unlink('issue', link.id)}
            >
              <X />
            </Button>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
{/if}
{@render header('doc')}
{#if data}
  {#if !data.docCount}
    <p class="text-muted-foreground">No docs linked to this issue.</p>
  {:else if data.docs.length}
    <div class="ds-box">
      {#each data.docs as doc (doc.id)}
        <div class="ds-list-row">
          <a
            class="flex items-center gap-2 min-w-0 grow min-h-[30px] rounded-[7px] px-2 -ms-2 py-1 hover:bg-hover-strong"
            href={'/docs/' + doc.id}
            title={doc.title}
          >
            <FileText class="shrink-0" /><span class="grow truncate">{doc.title}</span>
            <span class="text-muted-foreground text-xs">
              {doc.manual ? (doc.embedded ? 'Linked · Embedded' : 'Linked') : 'Embedded'}
            </span>
          </a>
          {#if writable && doc.manual}
            <Button
              size="icon-sm"
              variant="ghost"
              title="Remove manual link"
              aria-label={'Remove manual link to ' + doc.title}
              disabled={draft.pending || !!form}
              onclick={() => unlink('doc', doc.id)}
            >
              <X />
            </Button>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
  <Pager name="links" {page} total={data.pageCount} go={(n) => (page = n)} />
{/if}
