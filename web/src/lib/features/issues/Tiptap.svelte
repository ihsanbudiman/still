<script lang="ts" module>
  import { Editor, getSchema, type NodeViewRenderer } from '@tiptap/core';
  import { extensions, projectIssue } from './extensions';
  import Placeholder from '@tiptap/extension-placeholder';
  import { DOMSerializer, Slice } from '@tiptap/pm/model';
  import { pasted, safeLink, cleanDocument, textOf } from './document';

  const renderSchema = getSchema(extensions(false, () => undefined));
  const pageSchema = getSchema(extensions(true, () => undefined));
  // Tiptap opens an empty document when it meets a block it does not know.
  // Saving that would erase the page, so check before opening an editor.
  function readable(body: RichText, page: boolean) {
    try {
      (page ? pageSchema : renderSchema).nodeFromJSON(body);
      return true;
    } catch {
      return false;
    }
  }
  const serializer = DOMSerializer.fromSchema(renderSchema);
</script>

<script lang="ts">
  import { getAllContexts, mount, onMount, tick, unmount, untrack, type Component } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import {
    Baseline,
    ChevronDown,
    Plus,
    Smile,
    Pilcrow,
    Bold,
    Italic,
    Underline,
    Strikethrough,
    Link,
    Heading2,
    Heading3,
    List,
    ListOrdered,
    Quote,
    Minus,
    Code,
    SquareCode
  } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import { createMutation, createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    AtSign,
    Bookmark,
    ImagePlus,
    ListChecks,
    SquareCheck,
    Table2,
    Heading1
  } from '@lucide/svelte';
  import {
    getDocAttachments,
    getIssueAttachments,
    searchIssues,
    type Attachment,
    type Person,
    type ProjectAgent,
    type RichText,
    type IssueRef
  } from '$lib/api/client';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { useProjectDenial } from '$lib/state/project-denial';
  import { uploadAttachment, type AttachmentTarget } from '../files/transport';
  import { fileProblem } from '../files/validation';
  import { passage, highlightsFor, nextThread } from './projection';
  import { editorClipboard } from './editor-clipboard';
  import { canInsertTable, contentGuard, contentProblem } from './editor-rules';
  import IssueChildren from './IssueChildren.svelte';
  import EditorMenu from './EditorMenu.svelte';
  import { floatAt } from './float';
  import IssueTypeIcon from '../board/IssueType.svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import AgentAvatar from '../agents/AgentAvatar.svelte';
  import type { DocumentProps } from './editor';

  let {
    body,
    label,
    placeholder,
    disabled = false,
    focus = false,
    update,
    submit,
    source,
    pageMode = false,
    composer = false,
    highlights = [],
    activeHighlight,
    selection,
    discuss,
    thread,
    busy
  }: DocumentProps = $props();
  const session = useSession();
  const client = useQueryClient();
  const denied = untrack(() => useProjectDenial(source?.options.project.id ?? ''));
  const picked = new SvelteMap<string, IssueRef>();
  const pickedFiles = new SvelteMap<string, Attachment>();
  function hasNodeType(node: RichText, type: string): boolean {
    if (node.type === type) return true;
    const content = node.content;
    return Array.isArray(content) && content.some((child) => hasNodeType(child as RichText, type));
  }
  const hasFileRefs = $derived(
    pickedFiles.size > 0 || (textOf(body).includes('\uFFFC') && hasNodeType(body, 'privateFile'))
  );
  const fileRefs = createQuery(() => {
    const target = source?.target;
    const projectId = source?.options.project.id;
    return {
      queryKey: [...session.scope, 'attachments', projectId, target?.kind, target?.id, 'refs'],
      enabled: !!target && !!projectId && hasFileRefs,
      queryFn: async ({ signal }) => {
        const load = target!.kind === 'issue' ? getIssueAttachments : getDocAttachments;
        const first = await load(
          target!.id,
          new URLSearchParams({ page: '1', limit: '100' }),
          signal
        );
        const items = [...first.items];
        for (let page = 2; page <= first.pageCount; page++) {
          const next = await load(
            target!.id,
            new URLSearchParams({ page: String(page), limit: '100' }),
            signal
          );
          items.push(...next.items);
        }
        return items;
      }
    };
  });
  const lookup = $derived(
    source
      ? {
          ...source,
          issues: [...(source.issues ?? []), ...picked.values()],
          attachments: [
            ...(source.attachments ?? []),
            ...(fileRefs.data ?? []),
            ...pickedFiles.values()
          ]
        }
      : undefined
  );
  const context = () => lookup;
  // Picker results are only a fallback for newly inserted, unsaved links.
  // Once the server supplies a link, a later deletion must not resurrect it.
  $effect(() => {
    for (const issue of source?.issues ?? []) picked.delete(issue.id);
    for (const file of [...(source?.attachments ?? []), ...(fileRefs.data ?? [])])
      pickedFiles.delete(file.id);
  });

  // Update only the contents of the leaf view, never the document, history
  // or selection. Use the same authorized renderer as static comments.
  // Track the lookup once in the component, even if a response arrives
  // while ProseMirror is mounting or replacing its node views.
  const references = new Set<() => void>();
  $effect(() => {
    lookup;
    for (const paint of references) paint();
  });
  const referenceView: NodeViewRenderer = ({ node }) => {
    const dom = document.createElement('span');
    const paint = () => {
      const rendered = DOMSerializer.renderSpec(document, node.type.spec.toDOM!(node)).dom;
      if (!dom.firstChild?.isEqualNode(rendered)) dom.replaceChildren(rendered);
    };
    untrack(paint);
    references.add(paint);
    return {
      dom,
      destroy() {
        references.delete(paint);
      },
      // An issue chip in the reader is a native link. Keep ProseMirror
      // from turning its pointer events into an atom selection.
      stopEvent: (event) =>
        !update &&
        (node.type.name === 'issueChip' || node.type.name === 'privateFile') &&
        event.target instanceof Element &&
        !!event.target.closest('a[href]')
    };
  };

  // A story's list is a component of its own. It shares this page's session
  // and cache, so it follows the story without touching the document.
  const contexts = getAllContexts();
  const childrenView: NodeViewRenderer = ({ node }) => {
    const dom = document.createElement('div');
    const view = untrack(() =>
      mount(IssueChildren, {
        target: dom,
        context: contexts,
        props: {
          get issue() {
            return projectIssue(lookup, String(node.attrs.id));
          },
          get options() {
            return lookup?.options;
          },
          editing: !!update
        }
      })
    );
    return {
      dom,
      destroy: () => void unmount(view),
      // Let its buttons and links work. Any other click selects the block.
      stopEvent: (event) =>
        event.target instanceof Element && !!event.target.closest('a[href],button')
    };
  };

  let editError = $state('');
  const report = (message: string) => (editError = message);
  const clipboard = editorClipboard(report);
  const owner = $derived(
    JSON.stringify([
      session.scope,
      source?.options.project.id,
      source?.target?.kind,
      source?.target?.id
    ])
  );
  type Upload = { target: AttachmentTarget; file: File; key: string; signal: AbortSignal };
  const upload = createMutation(() => ({
    gcTime: 0,
    mutationFn: ({ target, file, key, signal }: Upload) =>
      uploadAttachment(target, file, key, signal),
    onError: denied
  }));
  const imageAllowed = $derived(!!source?.target && session.me.permissions.includes('file.write'));
  let fileInput = $state<HTMLInputElement>();
  let uploading = $state(false);
  const canDrop = $derived(imageAllowed && !disabled && !uploading);
  let uploadingKind = $state<'image' | 'attachment'>('image');
  let uploadError = $state('');
  let dragging = $state(false);
  let dragDepth = 0;
  let retry = $state.raw<{
    file: File;
    key: string;
    mode: 'image' | 'attachment';
    at?: { from: number; to: number };
  }>();
  let pendingFile: AbortController | undefined;
  // The session layout keys the editor by QueryClient. Also revoke local
  // capabilities if this same component is reused for another target.
  $effect(() => {
    owner;
    return () => {
      clipboard.clear();
      picked.clear();
      pickedFiles.clear();
      pendingFile?.abort();
      pendingFile = undefined;
      retry = undefined;
      uploadError = '';
      editError = '';
      dragDepth = 0;
      dragging = false;
      if (uploading) busy?.(false);
      uploading = false;
    };
  });

  function hasFiles(event: DragEvent) {
    return !!event.dataTransfer && Array.from(event.dataTransfer.types).includes('Files');
  }
  function isImageFile(file: File) {
    const declared = file.type.split(';')[0].trim().toLowerCase();
    if (declared === 'image/png' || declared === 'image/jpeg') return true;
    if (!declared || declared === 'application/octet-stream')
      return /\.(png|jpe?g)$/i.test(file.name);
    return false;
  }
  function dragEnter(event: DragEvent) {
    if (!hasFiles(event)) return;
    event.preventDefault();
    if (!canDrop) return;
    dragDepth++;
    dragging = true;
  }
  function dragOver(event: DragEvent) {
    if (!hasFiles(event)) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = disabled || uploading ? 'none' : 'copy';
    if (canDrop) dragging = true;
  }
  function dragLeave() {
    dragDepth = Math.max(0, dragDepth - 1);
    if (!dragDepth) dragging = false;
  }
  function drop(event: DragEvent) {
    if (!hasFiles(event)) return;
    event.preventDefault();
    event.stopPropagation();
    dragDepth = 0;
    dragging = false;
    if (disabled || uploading) return;
    if (!imageAllowed) {
      uploadError = 'Save the page or issue before attaching a file. Uploads require edit access.';
      return;
    }
    const files = event.dataTransfer?.files;
    if (!files?.length) return;
    if (files.length > 1) {
      uploadError = 'Drop one file at a time.';
      return;
    }
    const file = files[0];
    const inside = event.target instanceof Node && !!root?.contains(event.target);
    const pos = inside
      ? editor?.view.posAtCoords({ left: event.clientX, top: event.clientY })?.pos
      : undefined;
    let at: { from: number; to: number } | undefined;
    if (pos !== undefined && editor && pos >= 0 && pos <= editor.state.doc.content.size) {
      // A drop under the text lands between blocks. Fill a blank line there
      // instead of leaving it above the file.
      const point = editor.state.doc.resolve(pos);
      const above = point.parent.inlineContent ? null : point.nodeBefore;
      const spot = above?.isTextblock && !above.content.size ? pos - 1 : pos;
      at = { from: spot, to: spot };
    }
    if (isImageFile(file)) void uploadFile(file, 'image', newRetryKey(), at);
    else void uploadFile(file, 'attachment', newRetryKey(), at);
  }

  async function uploadFile(
    file: File,
    mode: 'image' | 'attachment',
    key = newRetryKey(),
    at?: { from: number; to: number }
  ) {
    const e = editor,
      target = source?.target;
    if (!e || !target || !imageAllowed || disabled || uploading) return;
    retry = undefined;
    uploadError = '';
    if (mode === 'image') {
      if (!isImageFile(file) || !file.size || file.size > 25 * 1024 * 1024) {
        uploadError = 'Choose a PNG or JPEG image up to 25 MiB.';
        return;
      }
    } else {
      const problem = fileProblem(file);
      if (problem) {
        uploadError = problem;
        return;
      }
    }
    const task = new AbortController();
    pendingFile = task;
    const before = e.state.doc;
    const uploadOwner = owner;
    const insertAt = at ?? { from: e.state.selection.from, to: e.state.selection.to };
    uploadingKind = mode;
    uploading = true;
    busy?.(true);
    try {
      const fileInfo = await upload.mutateAsync({ target, file, key, signal: task.signal });
      if (e.isDestroyed || task.signal.aborted || uploadOwner !== owner || !source) return;
      if (fileInfo.image) {
        if (!e.state.doc.eq(before)) {
          uploadError = 'The content changed. The uploaded image is available in Attachments.';
        } else {
          e.chain()
            .focus()
            .insertContentAt(insertAt, { type: 'privateImage', attrs: { id: fileInfo.id } })
            .run();
        }
      } else {
        pickedFiles.set(fileInfo.id, fileInfo);
        if (!e.state.doc.eq(before)) {
          uploadError = 'The content changed. The uploaded file is available in Attachments.';
        } else {
          e.chain()
            .focus()
            .insertContentAt(insertAt, { type: 'privateFile', attrs: { id: fileInfo.id } })
            .run();
        }
      }
      source.uploaded?.(fileInfo);
      // The file is in place. Do not refuse the next one while the list refreshes.
      void client.invalidateQueries({
        queryKey: [
          ...session.scope,
          'attachments',
          source.options.project.id,
          target.kind,
          target.id
        ]
      });
    } catch (error) {
      if (task.signal.aborted || uploadOwner !== owner) return;
      uploadError = failure(error);
      if (retryable(error)) retry = { file, key, mode, at: insertAt };
    } finally {
      if (!task.signal.aborted) {
        upload.reset();
        pendingFile = undefined;
        uploading = false;
        busy?.(false);
      }
    }
  }

  type Suggest = {
    mode: 'slash' | 'people' | 'issues' | 'stories';
    from: number;
    to: number;
    query: string;
  };
  type Choice = {
    name: string;
    icon?: Component;
    person?: Person;
    agent?: ProjectAgent;
    type?: IssueRef['type'];
    /** What to type for the same result without the menu. */
    hint?: string;
    select: (e: Editor) => void;
  };
  let suggest = $state.raw<Suggest>();
  const searching = $derived(suggest?.mode === 'issues' || suggest?.mode === 'stories');
  let selected = $state(0);
  let search = $state('');
  let list = $state<HTMLDivElement>();
  const listId = $props.id();
  let inTable = $state(false);
  let allowTable = $state(false);
  $effect(() => {
    const requested = searching ? suggest!.query : '';
    const timer = setTimeout(() => (search = requested), 150);
    return () => clearTimeout(timer);
  });
  const matches = createQuery(() => {
    const q = search;
    const project = source?.options.project;
    const types = suggest?.mode === 'stories' ? ['story', 'epic'] : [];
    return {
      queryKey: [...session.scope, 'search', project?.id, 'editor', q, types],
      enabled: !!project && searching && suggest?.query === q,
      queryFn: ({ signal }) => {
        const query = new URLSearchParams({ project: project!.key, q });
        for (const type of types) query.append('type', type);
        return searchIssues(query, signal);
      }
    };
  });
  function insertTrigger(value: string) {
    if (!editor || disabled || uploading) return;
    const { from } = editor.state.selection;
    const prev = editor.state.doc.textBetween(Math.max(0, from - 1), from);
    editor
      .chain()
      .focus()
      .insertContent((prev && !/\s/.test(prev) ? ' ' : '') + value)
      .run();
  }
  const choices = $derived.by((): Choice[] => {
    if (!suggest) return [];
    const q = suggest.query.toLowerCase();
    if (suggest.mode === 'people') {
      const mention = (id: string) => (e: Editor) =>
        e
          .chain()
          .focus()
          .insertContent([
            { type: 'mention', attrs: { id } },
            { type: 'text', text: ' ' }
          ])
          .run();
      const matching = <T extends { name: string }>(items: T[]) =>
        items.filter((item) => item.name.toLowerCase().includes(q));
      const agents = matching((source?.agentMentions && source.options.agents) || [])
        .sort((a, b) => Number(a.paused) - Number(b.paused))
        .map((agent) => ({
          name: agent.name,
          agent,
          hint: agent.paused ? 'Agent · Paused' : 'Agent',
          select: mention(agent.id)
        }));
      const people = matching(source?.options.people ?? []).map((person) => ({
        name: person.name,
        person,
        select: mention(person.id)
      }));
      // Agents come last, but a long member list must not hide them.
      const shown = people.slice(0, Math.max(6, 12 - agents.length));
      return [...shown, ...agents].slice(0, 12);
    }
    if (suggest.mode === 'issues' || suggest.mode === 'stories') {
      const stories = suggest.mode === 'stories';
      if (matches.isError || suggest.query !== search || !source) return [];
      const prefix = source.options.project.key + '-';
      return (matches.data ?? [])
        .filter((i) => i.key.startsWith(prefix))
        .slice(0, 12)
        .map((issue) => ({
          name: issue.key + ' · ' + issue.title,
          type: issue.type,
          select: (e) => {
            if (!source?.issues?.some((ref) => ref.id === issue.id)) picked.set(issue.id, issue);
            e.chain()
              .focus()
              .insertContent(
                stories
                  ? // Leave a line to type on. Otherwise the next key replaces the block.
                    [{ type: 'issueChildren', attrs: { id: issue.id } }, { type: 'paragraph' }]
                  : [
                      { type: 'issueChip', attrs: { id: issue.id } },
                      { type: 'text', text: ' ' }
                    ]
              )
              .run();
          }
        }));
    }
    const action = (key: (typeof actions)[number][0], hint?: string): Choice => {
      const [, name, icon, select] = actions.find(([k]) => k === key)!;
      return { name, icon, hint, select };
    };
    const commands: Choice[] = [
      ...(pageMode
        ? [
            {
              name: 'Heading 1',
              icon: Heading1,
              hint: '#',
              select: (e: Editor) => e.chain().focus().toggleHeading({ level: 1 }).run()
            }
          ]
        : []),
      action('h2', '##'),
      action('h3', '###'),
      action('bulletList', '-'),
      action('orderedList', '1.')
    ];
    if (pageMode)
      commands.push({
        name: 'Checklist',
        icon: ListChecks,
        hint: '[ ]',
        select: (e) => e.chain().focus().toggleTaskList().run()
      });
    if (imageAllowed)
      commands.push({ name: 'Image', icon: ImagePlus, select: () => fileInput?.click() });
    if (pageMode && allowTable)
      commands.push({
        name: 'Table',
        icon: Table2,
        select: (e) =>
          e.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()
      });
    if (pageMode && source && allowTable)
      commands.push({
        name: 'Story or epic',
        icon: Bookmark,
        select: () => insertTrigger('/story ')
      });
    commands.push(
      action('codeBlock', '```'),
      action('blockquote', '>'),
      action('horizontalRule', '---')
    );
    if (source)
      commands.push({
        name: 'Mention',
        icon: AtSign,
        hint: '@',
        select: () => insertTrigger('@')
      });
    if (pageMode && source)
      commands.push({
        name: 'Issue',
        icon: SquareCheck,
        hint: '#',
        select: () => insertTrigger('#')
      });
    commands.push(action('link'));
    return commands.filter((c) => c.name.toLowerCase().includes(q));
  });

  function choose(choice: Choice | undefined) {
    if (!suggest || !editor || !choice || disabled || uploading) return;
    const { from, to } = suggest;
    suggest = undefined;
    editor.chain().focus().deleteRange({ from, to }).run();
    choice.select(editor);
  }

  function suggestAt(e: Editor) {
    const { $from: cursor, empty } = e.state.selection;
    if (!empty || !source || e.isActive('codeBlock') || e.isActive('code') || e.view.composing) {
      suggest = undefined;
      return;
    }
    const text = cursor.parent.textBetween(0, cursor.parentOffset, '\n', '\uFFFC');
    const match = text.match(/(?:^|\s)([@/#])([^@/#\n]{0,60})$/u);
    const story =
      pageMode && match?.[1] === '/' && canInsertTable(e.state.selection)
        ? match[2].match(/^(?:story|epic) (.*)$/i)
        : null;
    if (match && story) {
      selected = 0;
      suggest = {
        mode: 'stories',
        from: cursor.pos - match[2].length - 1,
        to: cursor.pos,
        query: story[1].trim()
      };
      return;
    }
    if (!match || (match[1] === '#' && !pageMode) || match[2].endsWith(' ')) {
      suggest = undefined;
      return;
    }
    const mode = match[1] === '@' ? 'people' : match[1] === '#' ? 'issues' : 'slash';
    selected = 0;
    suggest = { mode, from: cursor.pos - match[2].length - 1, to: cursor.pos, query: match[2] };
  }
  function onKey(event: KeyboardEvent) {
    if (!suggest || event.isComposing || event.keyCode === 229) return false;
    if (event.key === 'Escape') {
      suggest = undefined;
      event.stopPropagation();
      return true;
    }
    if (!choices.length) return false;
    if (event.key === 'Enter' && !event.metaKey && !event.ctrlKey) {
      choose(choices[selected] ?? choices[0]);
      return true;
    }
    if (['ArrowUp', 'ArrowDown'].includes(event.key)) {
      selected = (selected + (event.key === 'ArrowUp' ? -1 : 1) + choices.length) % choices.length;
      list?.children[selected]?.scrollIntoView({ block: 'nearest' });
      return true;
    }
    return false;
  }
  function copySelection(e: Editor) {
    if (!selection || e.isDestroyed) return;
    const range = window.getSelection();
    if (
      !range ||
      !range.anchorNode ||
      !range.focusNode ||
      !e.view.dom.contains(range.anchorNode) ||
      !e.view.dom.contains(range.focusNode)
    )
      return;
    const a = e.view.posAtDOM(range.anchorNode, range.anchorOffset);
    const b = e.view.posAtDOM(range.focusNode, range.focusOffset);
    selection(passage(e.state.doc, Math.min(a, b), Math.max(a, b)));
  }
  let root = $state<HTMLDivElement>();
  let editor = $state.raw<Editor>();
  let active = $state<string[]>([]);
  let link = $state<string>();
  let address = $state<HTMLInputElement>();

  const actions = [
    ['bold', 'Bold', Bold, (e: Editor) => e.chain().focus().toggleBold().run()],
    ['italic', 'Italic', Italic, (e: Editor) => e.chain().focus().toggleItalic().run()],
    ['underline', 'Underline', Underline, (e: Editor) => e.chain().focus().toggleUnderline().run()],
    [
      'strike',
      'Strikethrough',
      Strikethrough,
      (e: Editor) => e.chain().focus().toggleStrike().run()
    ],
    [
      'link',
      'Link',
      Link,
      async (e: Editor) => {
        link = e.getAttributes('link').href ?? '';
        await tick();
        address?.focus();
      }
    ],
    [
      'h2',
      'Heading 2',
      Heading2,
      (e: Editor) => e.chain().focus().toggleHeading({ level: 2 }).run()
    ],
    [
      'h3',
      'Heading 3',
      Heading3,
      (e: Editor) => e.chain().focus().toggleHeading({ level: 3 }).run()
    ],
    ['bulletList', 'Bullet list', List, (e: Editor) => e.chain().focus().toggleBulletList().run()],
    [
      'orderedList',
      'Numbered list',
      ListOrdered,
      (e: Editor) => e.chain().focus().toggleOrderedList().run()
    ],
    ['blockquote', 'Quote', Quote, (e: Editor) => e.chain().focus().toggleBlockquote().run()],
    ['code', 'Inline code', Code, (e: Editor) => e.chain().focus().toggleCode().run()],
    [
      'codeBlock',
      'Code block',
      SquareCode,
      (e: Editor) => e.chain().focus().toggleCodeBlock().run()
    ],
    ['horizontalRule', 'Divider', Minus, (e: Editor) => e.chain().focus().setHorizontalRule().run()]
  ] as const;
  const blockStyle = $derived(
    active.includes('h1')
      ? 'Heading 1'
      : active.includes('h2')
        ? 'Heading 2'
        : active.includes('h3')
          ? 'Heading 3'
          : active.includes('codeBlock')
            ? 'Code block'
            : active.includes('blockquote')
              ? 'Quote'
              : 'Text'
  );
  let unreadable = $state(false);
  const unavailable = $derived(disabled || unreadable || !editor || uploading);
  function menuActions(keys: string[]) {
    return actions
      .filter(([key]) => keys.includes(key))
      .map(([key, name, icon, command]) => ({
        name,
        icon,
        selected: key === 'horizontalRule' ? undefined : active.includes(key),
        run: () => {
          if (editor && !unavailable) command(editor);
        }
      }));
  }
  const styles = $derived([
    {
      name: 'Text',
      icon: Pilcrow,
      selected: blockStyle === 'Text',
      run: () => editor?.chain().focus().setParagraph().run()
    },
    ...(pageMode
      ? [
          {
            name: 'Heading 1',
            icon: Heading1,
            selected: active.includes('h1'),
            run: () => editor?.chain().focus().toggleHeading({ level: 1 }).run()
          }
        ]
      : []),
    ...menuActions(['h2', 'h3', 'blockquote', 'codeBlock'])
  ]);
  const formats = $derived(menuActions(['underline', 'strike', 'code']));
  const insertions = $derived([
    ...menuActions(['blockquote', 'codeBlock', 'horizontalRule']),
    ...(pageMode && source
      ? [{ name: 'Insert issue', icon: SquareCheck, run: () => insertTrigger('#') }]
      : []),
    ...(pageMode && source && allowTable
      ? [{ name: 'Insert story or epic', icon: Bookmark, run: () => insertTrigger('/story ') }]
      : [])
  ]);
  const emoji = ['👍', '👎', '❤️', '🎉', '😄', '🙏', '✅', '🚀', '👀', '🔥', '⭐', '🤔'].map(
    (name) => ({
      name,
      run: () => editor?.chain().focus().insertContent(name).run()
    })
  );

  function applyLink() {
    if (disabled || !editor || !link || !safeLink(link)) return;
    const chain = editor.chain().focus().extendMarkRange('link');
    if (editor.state.selection.empty && !editor.isActive('link')) {
      chain
        .insertContent({
          type: 'text',
          text: link,
          marks: [{ type: 'link', attrs: { href: link } }]
        })
        .run();
    } else chain.setLink({ href: link }).run();
    link = undefined;
  }

  const pageText = $derived(highlights.length ? Array.from(textOf(body)) : []);
  let lastThread: string | undefined;
  function clickPassage(event: MouseEvent) {
    if (
      update ||
      !thread ||
      !window.getSelection()?.isCollapsed ||
      !(event.target instanceof Element) ||
      event.target.closest('a[href],button')
    )
      return false;
    const hits = new Set<string>();
    let element = event.target.closest<HTMLElement>('[data-thread]');
    while (element?.dataset.thread) {
      hits.add(element.dataset.thread);
      element = element.parentElement?.closest<HTMLElement>('[data-thread]') ?? null;
    }
    const id =
      activeHighlight && hits.has(activeHighlight)
        ? activeHighlight
        : nextThread(highlights, hits, lastThread);
    if (!id) return false;
    event.preventDefault();
    lastThread = id;
    thread(id);
    return true;
  }

  let lastBody: RichText;
  onMount(() => {
    if (!update && !pageMode) return;
    lastBody = body;
    if (!readable(body, pageMode)) {
      unreadable = true;
      return;
    }
    const instance = new Editor({
      element: root!,
      content: body,
      editable: !!update && !disabled,
      autofocus: focus ? 'end' : false,
      extensions: [
        ...extensions(pageMode, context, referenceView, childrenView),
        Placeholder.configure({ placeholder })
      ],
      editorProps: {
        attributes: update
          ? { role: 'textbox', 'aria-label': label ?? 'Editor', 'aria-multiline': 'true' }
          : { role: 'article', 'aria-label': label ?? 'Page content', tabindex: '0' },
        handleDOMEvents: update
          ? { copy: clipboard.copy, cut: clipboard.copy }
          : { click: (_, event) => clickPassage(event) },
        // ProseMirror matches node and mark types by identity, not by name.
        transformPasted: (slice, view) => {
          if (!slice.size) return slice;
          const normalized = Slice.fromJSON(view.state.schema, pasted(slice.toJSON()));
          const problem = contentProblem(normalized.content);
          if (!problem) return normalized;
          report(problem);
          return Slice.empty;
        },
        handleDrop: (_, event, slice) => hasFiles(event) || !slice.size,
        // A clipboard image or other unsupported node may parse to an
        // empty slice. Replacing a selection with that slice deletes text.
        handlePaste: (view, event, slice, plain) => {
          if (clipboard.paste(view, event, plain)) return true;
          const files = event.clipboardData?.files;
          if (files?.length) {
            if (!imageAllowed)
              uploadError =
                'Save the page or issue before attaching an image. Uploads require edit access.';
            else if (files.length > 1) uploadError = 'Paste one image at a time.';
            else void uploadFile(files[0], 'image');
            return true;
          }
          if (!slice.size) return true;
          const html = event.clipboardData?.getData('text/html');
          if (!html) return false;
          // WebKit inserts a trailing break even for an image-only copy.
          // Real line breaks and dividers remain supported on their own.
          const hasMedia = /<(?:img|picture|video|audio|object|iframe)\b/i.test(html);
          let supported = false;
          slice.content.descendants((node) => {
            if (node.isText) supported ||= !hasMedia || !!node.text?.trim();
            else if (node.isLeaf) supported ||= !hasMedia || node.type.name !== 'hardBreak';
            return !supported;
          });
          return !supported;
        },
        handleKeyDown: (_, event) => {
          if (onKey(event)) return true;
          if (
            submit &&
            (event.metaKey || event.ctrlKey) &&
            event.key === 'Enter' &&
            !event.isComposing
          ) {
            submit();
            return true;
          }
          return false;
        }
      },
      onTransaction: ({ editor, transaction }) => {
        // setContent can dispatch while Svelte is reconciling an editor.
        // Publish toolbar state after the current document update settles.
        queueMicrotask(() => {
          if (editor.isDestroyed || !update) return;
          inTable = editor.isActive('table');
          allowTable = canInsertTable(editor.state.selection);
          if (transaction.docChanged || (transaction.selectionSet && editor.isFocused))
            suggestAt(editor);
          active = actions
            .filter(([name]) =>
              name === 'h2' || name === 'h3'
                ? editor.isActive('heading', { level: Number(name[1]) })
                : editor.isActive(name)
            )
            .map(([name]) => name);
          if (pageMode && editor.isActive('heading', { level: 1 })) active = [...active, 'h1'];
          if (pageMode && editor.isActive('taskList')) active = [...active, 'taskList'];
        });
      },
      onUpdate: ({ editor }) => {
        lastBody = cleanDocument(editor.getJSON());
        update?.(lastBody);
      }
    });
    if (update) instance.registerPlugin(contentGuard(report));
    allowTable = canInsertTable(instance.state.selection);
    editor = instance;
    const selectedText = () => copySelection(instance);
    const keyboard = (event: KeyboardEvent) => {
      if (
        !session.verified ||
        event.isComposing ||
        !discuss ||
        (!event.metaKey && !event.ctrlKey) ||
        !event.altKey ||
        event.defaultPrevented ||
        document.querySelector('[role="dialog"],[role="menu"]') ||
        (event.key.toLowerCase() !== 'm' && event.code !== 'KeyM')
      )
        return;
      const anchor = window.getSelection()?.anchorNode;
      if (anchor && instance.view.dom.contains(anchor)) {
        event.preventDefault();
        selectedText();
        discuss();
      }
    };
    if (!update) {
      document.addEventListener('selectionchange', selectedText);
      window.addEventListener('keydown', keyboard);
    }
    return () => {
      document.removeEventListener('selectionchange', selectedText);
      window.removeEventListener('keydown', keyboard);
      instance.destroy();
    };
  });
  $effect(() => {
    if (editor && update) editor.setEditable(!disabled && !uploading && !unreadable, false);
  });
  // A previous instance can finish posting while this composer is open.
  // Only sync external replacements; never reset the selection while typing.
  $effect(() => {
    if (editor && body !== lastBody) {
      lastBody = body;
      unreadable = !readable(body, pageMode);
      if (unreadable) return;
      if (!editor.state.doc.eq(editor.schema.nodeFromJSON(body)))
        editor.commands.setContent(body, { emitUpdate: false });
    }
  });
  $effect(() => {
    const e = editor;
    const items = highlights;
    const activeId = activeHighlight;
    if (!e || update || !pageMode || e.isDestroyed) return;
    const marks = highlightsFor(e.state.doc, items, activeId);
    e.view.setProps({ decorations: () => marks });
    if (activeId)
      e.view.dom
        .querySelector<HTMLElement>('[data-thread="' + CSS.escape(activeId) + '"]')
        ?.scrollIntoView({ block: 'nearest' });
  });
  // Render with the same extensions as the editor without creating ProseMirror
  // views for each comment or interpolating user-supplied markup.
  function render(element: HTMLDivElement) {
    if (source && textOf(body).includes('\uFFFC')) {
      const schema = getSchema(extensions(false, context));
      element.replaceChildren(
        DOMSerializer.fromSchema(schema).serializeFragment(schema.nodeFromJSON(body).content)
      );
    } else
      element.replaceChildren(
        serializer.serializeFragment(renderSchema.nodeFromJSON(body).content)
      );
  }
</script>

{#snippet tool(action: (typeof actions)[number])}
  {const [key, name, Icon, run] = $derived(action)}
  <Button
    size="icon-sm"
    variant="ghost"
    class="w-[25px] aria-pressed:bg-accent aria-pressed:text-accent-foreground"
    aria-label={name}
    title={name}
    disabled={unavailable}
    aria-pressed={active.includes(key)}
    onmousedown={(event) => event.preventDefault()}
    onclick={() => editor && run(editor)}
  >
    <Icon />
  </Button>
{/snippet}

{#if unreadable}
  <p role="alert">This page has content this version can’t show. Reload to continue.</p>
{/if}
{#if update}
  <div
    role="presentation"
    data-rich-editor
    data-dragging={dragging ? 'true' : undefined}
    class={['editor', { composer, 'page-editor': pageMode, dragging }]}
    ondragenter={dragEnter}
    ondragover={dragOver}
    ondragleave={dragLeave}
    ondrop={drop}
    onfocusout={() => {
      // WebKit may not supply relatedTarget when tabbing from contenteditable to a choice.
      if (!suggest) return;
      requestAnimationFrame(() => {
        const next = document.activeElement;
        if (!list?.contains(next) && !root?.contains(next)) suggest = undefined;
      });
    }}
  >
    <div role="group" aria-label="Text formatting" class="formatting">
      <EditorMenu
        label={blockStyle === 'Text' ? 'Text style' : 'Text style · ' + blockStyle}
        text
        items={styles}
        disabled={unavailable}
      >
        {blockStyle}<ChevronDown class="size-3" />
      </EditorMenu>
      <span class="separator"></span>
      {#each actions as action}
        {#if ['bold', 'italic'].includes(action[0])}{@render tool(action)}{/if}
      {/each}
      <EditorMenu label="More formatting" items={formats} disabled={unavailable}>
        <Baseline />
      </EditorMenu>
      <span class="separator"></span>
      {#each actions as action}
        {#if ['bulletList', 'orderedList'].includes(action[0])}{@render tool(action)}{/if}
      {/each}
      {#if pageMode}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="Checklist"
          title="Checklist"
          disabled={unavailable}
          aria-pressed={active.includes('taskList')}
          onmousedown={(e) => e.preventDefault()}
          onclick={() => editor?.chain().focus().toggleTaskList().run()}
        >
          <ListChecks />
        </Button>
      {/if}
      <span class="separator"></span>
      {#each actions as action}
        {#if action[0] === 'link'}{@render tool(action)}{/if}
      {/each}
      {#if source}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="Mention someone"
          title="Mention someone"
          disabled={unavailable}
          onmousedown={(e) => e.preventDefault()}
          onclick={() => insertTrigger('@')}
        >
          <AtSign />
        </Button>
      {/if}
      <EditorMenu label="Emoji" items={emoji} disabled={unavailable}><Smile /></EditorMenu>
      {#if imageAllowed}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="Insert image"
          title="Insert image"
          disabled={unavailable}
          onmousedown={(e) => e.preventDefault()}
          onclick={() => fileInput?.click()}
        >
          <ImagePlus />
        </Button>
        <input
          type="file"
          hidden
          aria-label="Choose image"
          bind:this={fileInput}
          accept="image/png,image/jpeg"
          onchange={(e) => {
            const file = e.currentTarget.files?.[0];
            e.currentTarget.value = '';
            if (file) void uploadFile(file, 'image');
          }}
        />
      {/if}
      {#if pageMode}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="Insert table"
          title="Insert table"
          disabled={unavailable || !allowTable}
          onmousedown={(e) => e.preventDefault()}
          onclick={() =>
            editor?.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()}
        >
          <Table2 />
        </Button>
      {/if}
      <EditorMenu label="Insert" items={insertions} disabled={unavailable}><Plus /></EditorMenu>
    </div>
    {#if pageMode && inTable}
      <div class="flex flex-wrap gap-0.5 p-1 border-b" role="group" aria-label="Table controls">
        <Button
          size="sm"
          variant="ghost"
          {disabled}
          onclick={() => editor?.chain().focus().addRowAfter().run()}
        >
          Add row
        </Button>
        <Button
          size="sm"
          variant="ghost"
          {disabled}
          onclick={() => editor?.chain().focus().addColumnAfter().run()}
        >
          Add column
        </Button>
        <Button
          size="sm"
          variant="ghost"
          {disabled}
          onclick={() => editor?.chain().focus().deleteRow().run()}
        >
          Delete row
        </Button>
        <Button
          size="sm"
          variant="ghost"
          {disabled}
          onclick={() => editor?.chain().focus().deleteColumn().run()}
        >
          Delete column
        </Button>
        <Button
          size="sm"
          variant="ghost"
          {disabled}
          onclick={() => editor?.chain().focus().deleteTable().run()}
        >
          Delete table
        </Button>
      </div>
    {/if}
    {#if editError}
      <div role="alert" class="p-2 flex items-center gap-1 text-destructive">
        {editError}
        <Button size="sm" variant="ghost" onclick={() => (editError = '')}>Dismiss</Button>
      </div>
    {/if}
    {#if uploading}<p class="px-3 py-1 text-muted-foreground" role="status">
        {uploadingKind === 'image' ? 'Uploading image…' : 'Uploading file…'}
      </p>{/if}
    {#if uploadError}
      <div role="alert" class="p-2 flex flex-wrap gap-1 items-center text-destructive">
        {uploadError}
        {#if retry}<Button
            size="sm"
            variant="ghost"
            onclick={() => retry && uploadFile(retry.file, retry.mode, retry.key, retry.at)}
          >
            {retry.mode === 'image' ? 'Retry image' : 'Retry upload'}
          </Button>{/if}
        <Button
          size="sm"
          variant="ghost"
          onclick={() => {
            retry = undefined;
            uploadError = '';
          }}
        >
          Dismiss
        </Button>
      </div>
    {/if}
    {#if link !== undefined}
      <div class="flex flex-wrap gap-1 p-2 border-b">
        <input
          class="w-32 grow px-1 rounded-sm"
          type="url"
          aria-label="Link URL"
          bind:value={link}
          bind:this={address}
          placeholder="https://"
          {disabled}
          onkeydown={(e) => {
            if (e.key === 'Enter' && !e.isComposing) {
              e.preventDefault();
              applyLink();
            }
          }}
        />
        <Button size="sm" disabled={disabled || !safeLink(link)} onclick={applyLink}>
          Apply link
        </Button>
        {#if active.includes('link')}
          <Button
            size="sm"
            variant="outline"
            {disabled}
            onclick={() => {
              editor?.chain().focus().unsetLink().run();
              link = undefined;
            }}
          >
            Remove link
          </Button>
        {/if}
        <Button
          size="sm"
          variant="ghost"
          onclick={() => {
            link = undefined;
            editor?.commands.focus();
          }}
        >
          Cancel
        </Button>
        {#if link && !safeLink(link)}<span class="w-full text-destructive">
            Use an HTTP or HTTPS URL without credentials.
          </span>{/if}
      </div>
    {/if}
    <div class={['rich', { page: pageMode }]} hidden={unreadable} bind:this={root}></div>
    {#if suggest && (choices.length || suggest.mode !== 'slash')}
      {const { from, mode } = $derived(suggest)}
      <div
        popover="manual"
        class={['suggestions', { wide: mode === 'issues' || mode === 'stories' }]}
        {@attach floatAt(() =>
          editor && !editor.isDestroyed && from <= editor.state.doc.content.size
            ? editor.view.coordsAtPos(from)
            : undefined
        )}
      >
        <div
          id={listId}
          bind:this={list}
          role="group"
          aria-label={suggest.mode === 'people'
            ? source?.agentMentions
              ? 'Mention a member or agent'
              : 'Mention a member'
            : suggest.mode === 'issues'
              ? 'Insert an issue'
              : suggest.mode === 'stories'
                ? 'Insert a story or epic'
                : 'Insert a block'}
        >
          {#each choices as choice, i}
            <button
              type="button"
              class={['ds-option', { selected: i === selected }]}
              aria-current={i === selected ? 'true' : undefined}
              onkeydown={(event) => {
                if (event.isComposing) return;
                // WebKit can still type into the preceding contenteditable while a
                // suggestion button has focus. Leave Space and Enter for activation.
                if (
                  event.key.length === 1 &&
                  event.key !== ' ' &&
                  !event.altKey &&
                  !event.metaKey &&
                  !event.ctrlKey
                ) {
                  event.preventDefault();
                  event.stopPropagation();
                  return;
                }
                if (event.key !== 'Escape') return;
                event.preventDefault();
                event.stopPropagation();
                suggest = undefined;
                editor?.commands.focus();
              }}
              onpointermove={() => (selected = i)}
              onfocus={() => (selected = i)}
              onmousedown={(e) => e.preventDefault()}
              onclick={() => choose(choice)}
            >
              {#if choice.person}<Avatar person={choice.person} />
              {:else if choice.agent}<AgentAvatar
                  name={choice.agent.name}
                  color={choice.agent.avatarColor}
                  size={18}
                />
              {:else if choice.type}<IssueTypeIcon type={choice.type} />
              {:else if choice.icon}<choice.icon aria-hidden="true" />{/if}
              <span class="grow truncate">{choice.name}</span>
              {#if choice.hint}<span class="hint" aria-hidden={choice.agent ? undefined : 'true'}>
                  {choice.hint}
                </span>{/if}
            </button>
          {:else}
            <span class="block text-muted-foreground p-2" role="status">
              {searching && (matches.isFetching || suggest.query !== search)
                ? 'Searching…'
                : searching && matches.isError
                  ? failure(matches.error)
                  : suggest.mode === 'stories'
                    ? 'No matching stories or epics'
                    : 'No matches'}
            </span>
          {/each}
        </div>
      </div>
    {/if}
  </div>
{:else if pageMode}
  {#if thread && highlights.length}
    <nav class="sr-only focus-within:not-sr-only" aria-label="Passage discussions">
      {#each highlights as item, i (item.id)}
        <button
          type="button"
          class="block max-w-full truncate underline"
          onclick={() => thread?.(item.id)}
        >
          Open discussion {i + 1} of {highlights.length}: {pageText
            .slice(item.start, Math.min(item.end, item.start + 60))
            .join('')}
        </button>
      {/each}
    </nav>
  {/if}
  <div class="rich page reader" hidden={unreadable} bind:this={root}></div>
{:else}
  <div class="rich text-secondary-foreground" {@attach render}></div>
{/if}

<style>
  .editor {
    border-radius: 9px;
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
    background: var(--card);
    transition: box-shadow 0.12s;
  }
  .editor:not(.composer, .page-editor):focus-within {
    box-shadow: var(--focus-ring-editor);
  }
  .editor.dragging {
    outline: 1.5px dashed var(--accent-foreground);
    outline-offset: -1.5px;
  }
  .formatting {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 1px;
    padding: 4px;
    border-bottom: 1px solid var(--border);
  }
  .formatting :global(button[aria-label]:not([aria-label^='Text style'])) {
    width: 25px;
  }
  .formatting :global(button[aria-pressed='true']) {
    background: var(--accent);
    color: var(--accent-foreground);
  }
  .separator {
    height: 18px;
    width: 1px;
    margin: 0 3px;
    background: var(--border);
  }
  /* Phones: tighten the tools so the last one does not wrap onto its own row. */
  @media (max-width: 480px) {
    .formatting {
      gap: 0;
    }
    .formatting :global(button[aria-label]:not([aria-label^='Text style'])) {
      width: 24px;
    }
    .separator {
      margin: 0;
    }
  }
  .editor.composer,
  .editor.page-editor {
    box-shadow: none;
    background: transparent;
  }
  .composer {
    margin: 6px 0 14px;
  }
  .composer .formatting {
    border: 0;
    padding: 0;
    margin-left: -6px;
  }
  .composer .rich :global(.tiptap) {
    min-height: 96px;
    max-height: 34dvh;
    /* Room for the outline of file cards, issue chips and tables, which this
       scroll area would otherwise clip. */
    padding: 6px 3px;
    margin-inline: -3px;
  }
  .page-editor .formatting {
    width: fit-content;
    max-width: 100%;
    border: 0;
    border-radius: 9px;
    background: var(--popover);
    box-shadow: var(--raised);
    margin: 0 0 18px -4px;
    z-index: 4;
    position: sticky;
    top: 10px;
  }
  .rich {
    font-size: 13.5px;
    line-height: 1.6;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }
  .rich :global(.tiptap) {
    padding: 10px 13px;
    min-height: 88px;
    outline: 0;
    max-height: 46dvh;
    overflow: auto;
  }
  .rich :global(.tiptap p.is-editor-empty:first-child::before) {
    content: attr(data-placeholder);
    float: left;
    height: 0;
    color: var(--muted-foreground);
    pointer-events: none;
  }
  .rich :global(p:empty) {
    min-height: 1.6em;
  }
  .rich :global(h1),
  .rich :global(h2),
  .rich :global(h3) {
    color: var(--foreground);
    font-weight: 600;
    letter-spacing: -0.012em;
    line-height: 1.35;
  }
  .rich :global(h1) {
    font-size: 18px;
    margin: 16px 0 6px;
  }
  .rich :global(h2) {
    font-size: 16px;
    margin: 14px 0 5px;
    padding: 0;
  }
  .rich :global(h3) {
    font-size: 14px;
    margin: 12px 0 4px;
  }
  .rich :global(ul),
  .rich :global(ol) {
    padding-left: 1.5em;
    list-style: disc;
  }
  .rich :global(ol) {
    list-style: decimal;
  }
  .rich :global(blockquote) {
    border-left: 3px solid var(--input);
    padding-left: 12px;
    margin-block: 8px;
  }
  .rich :global(hr) {
    margin-block: 12px;
  }
  .rich :global(code),
  .rich :global(pre) {
    background: var(--muted);
    border-radius: 4px;
    font-size: 12px;
    padding: 1px 3px;
  }
  .rich :global(pre) {
    padding: 10px;
    white-space: pre-wrap;
  }
  .rich :global(a) {
    color: var(--accent-foreground);
    text-decoration: underline;
  }
  .rich.page {
    font-size: 15.5px;
    line-height: 1.7;
  }
  .rich.page :global(h1) {
    font-size: 26px;
    margin: 36px 0 10px;
  }
  .rich.page :global(h2) {
    font-size: 20px;
    letter-spacing: -0.018em;
    line-height: 1.3;
    margin: 34px 0 8px;
  }
  .rich.page :global(h3) {
    font-size: 17px;
    margin: 24px 0 6px;
  }
  .rich :global(.tiptap > :first-child) {
    margin-top: 0;
  }
  .rich :global(.tiptap > :last-child) {
    margin-bottom: 0;
  }
  .rich.page :global(.tiptap) {
    padding: 6px 3px;
    margin-inline: -3px;
    max-height: none;
    min-height: 240px;
  }
  .rich.reader :global(.tiptap) {
    padding: 3px;
    margin-block: -3px;
    min-height: 0;
    cursor: text;
  }
  .rich :global(.mention) {
    display: inline-block;
    border-radius: 5px;
    padding: 0 5px;
    background: var(--muted);
    color: var(--foreground);
    font-weight: 500;
    white-space: nowrap;
  }
  .rich :global(.mention-agent) {
    background: color-mix(in oklab, var(--agent-color) 16%, var(--card));
    color: color-mix(in oklab, var(--agent-color) 60%, var(--foreground));
  }
  .rich :global(.issue-chip) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    vertical-align: middle;
    max-width: 100%;
    height: 25px;
    padding: 0 7px;
    border-radius: 7px;
    background: var(--card);
    color: var(--foreground);
    box-shadow: var(--raised);
    font-size: 12.5px;
    line-height: 1;
    text-decoration: none;
  }
  .rich :global(.issue-chip svg),
  .rich :global(.issue-chip-status) {
    flex: none;
  }
  .rich :global(.issue-chip-title) {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rich :global(.issue-chip-status) {
    color: var(--muted-foreground);
  }
  .rich :global(.issue-chip:hover) {
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
  }
  .rich.page :global(.issue-chip) {
    height: 32px;
    border-radius: 8px;
    padding: 0 10px;
    font-size: 13px;
  }
  .rich :global(.file-chip) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    vertical-align: middle;
    max-width: 100%;
    height: 30px;
    padding: 0 9px 0 6px;
    border-radius: 8px;
    background: var(--card);
    color: var(--foreground);
    box-shadow: var(--raised);
    font-size: 12.5px;
    line-height: 1;
    text-decoration: none;
  }
  .rich :global(.file-chip:hover) {
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
  }
  .rich :global(.file-chip-ext) {
    display: inline-flex;
    align-items: center;
    padding: 3px 5px;
    border-radius: 5px;
    background: var(--muted);
    color: var(--muted-foreground);
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.02em;
  }
  .rich :global(.file-chip-name) {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .rich :global(.file-chip-size) {
    flex: none;
    color: var(--muted-foreground);
    font-size: 11px;
  }
  .rich :global(.private-image) {
    display: inline-block;
    vertical-align: middle;
    border-radius: 6px;
    max-height: 360px;
    max-width: 100%;
    object-fit: contain;
  }
  .rich :global(.passage) {
    background: color-mix(in oklab, var(--amber) 20%, transparent);
    box-shadow: inset 0 -2px 0 color-mix(in oklab, var(--amber) 65%, transparent);
    border-radius: 2px;
    cursor: pointer;
  }
  .rich :global(.passage.selected),
  .rich :global(.passage.selected .passage) {
    background: color-mix(in oklab, var(--amber) 38%, transparent);
  }
  .rich :global(ul[data-type='taskList']) {
    list-style: none;
    padding-inline-start: 0;
  }
  .rich :global(li[data-type='taskItem']) {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .rich :global(li[data-type='taskItem'] > div) {
    flex: 1;
    min-width: 0;
  }
  .rich :global(table) {
    border-collapse: separate;
    border-spacing: 0;
    width: 100%;
    table-layout: fixed;
    margin: 2px 0 10px;
    font-size: 13px;
    border-radius: 9px;
    box-shadow: 0 0 0 1px var(--border);
    overflow: hidden;
  }
  .rich.page :global(table) {
    margin: 4px 0 16px;
    font-size: 14px;
  }
  .rich :global(th),
  .rich :global(td) {
    position: relative;
    border: 0;
    border-bottom: 1px solid var(--border-subtle);
    border-inline-end: 1px solid var(--border-subtle);
    padding: 6px 10px;
    text-align: start;
    vertical-align: top;
    min-width: 50px;
    overflow-wrap: anywhere;
  }
  .rich.page :global(th),
  .rich.page :global(td) {
    padding: 9px 14px;
  }
  .rich :global(th) {
    background: color-mix(in oklab, var(--background), var(--muted) 70%);
    font-weight: 500;
    color: var(--foreground);
  }
  .rich :global(tr:last-child td) {
    border-bottom: 0;
  }
  .rich :global(:is(th, td):last-child) {
    border-inline-end: 0;
  }
  .rich :global(.selectedCell) {
    background: var(--accent);
  }
  /* In the top layer, so a dialog or scroll area cannot clip it. */
  .suggestions {
    position: fixed;
    inset: auto;
    margin: 0;
    border: 0;
    width: 250px;
    max-width: calc(100vw - 16px);
    max-height: 290px;
    overflow: auto;
    overscroll-behavior: contain;
    padding: 4px;
    background: var(--popover);
    color: var(--foreground);
    box-shadow: var(--popup);
    border-radius: 10px;
    animation: ds-pop 0.13s cubic-bezier(0.2, 0.9, 0.3, 1);
  }
  .suggestions.wide {
    width: 380px;
  }
  /* The pointer and the arrow keys move one shared highlight. */
  .suggestions button:not(.selected) {
    background: none;
  }
  .suggestions .selected {
    background: var(--hover-strong);
  }
  .suggestions .hint {
    flex: none;
    color: var(--muted-foreground);
    font-size: 11.5px;
  }
</style>
