<script lang="ts" module>
  import { Editor, getSchema, type NodeViewRenderer } from '@tiptap/core';
  import { extensions } from './extensions';
  import Placeholder from '@tiptap/extension-placeholder';
  import { DOMSerializer, Slice } from '@tiptap/pm/model';
  import { pasted, safeLink, cleanDocument, textOf } from './document';

  const renderSchema = getSchema(extensions(false, () => undefined));
  const serializer = DOMSerializer.fromSchema(renderSchema);
</script>

<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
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
  import { AtSign, ImagePlus, ListChecks, SquareCheck, Table2, Heading1 } from '@lucide/svelte';
  import { searchIssues, type RichText, type IssueRef } from '$lib/api/client';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { useProjectDenial } from '$lib/state/project-denial';
  import { uploadAttachment, type AttachmentTarget } from '../files/transport';
  import { passage, highlightsFor, nextThread } from './projection';
  import { editorClipboard } from './editor-clipboard';
  import { canInsertTable, contentGuard, contentProblem } from './editor-rules';
  import EditorMenu from './EditorMenu.svelte';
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
  const lookup = $derived(
    source ? { ...source, issues: [...(source.issues ?? []), ...picked.values()] } : undefined
  );
  const context = () => lookup;
  // Picker results are only a fallback for newly inserted, unsaved links.
  // Once the server supplies a link, a later deletion must not resurrect it.
  $effect(() => {
    for (const issue of source?.issues ?? []) picked.delete(issue.id);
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
        node.type.name === 'issueChip' &&
        event.target instanceof Element &&
        !!event.target.closest('a[href]')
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
  let uploadError = $state('');
  let retry = $state.raw<{ file: File; key: string }>();
  let pendingFile: AbortController | undefined;
  // The session layout keys the editor by QueryClient. Also revoke local
  // capabilities if this same component is reused for another target.
  $effect(() => {
    owner;
    return () => {
      clipboard.clear();
      picked.clear();
      pendingFile?.abort();
      pendingFile = undefined;
      retry = undefined;
      uploadError = '';
      editError = '';
      if (uploading) busy?.(false);
      uploading = false;
    };
  });

  async function insertImage(file: File, key = newRetryKey()) {
    const e = editor,
      target = source?.target;
    if (!e || !target || !imageAllowed || disabled || uploading) return;
    retry = undefined;
    uploadError = '';
    if (
      !['image/jpeg', 'image/png'].includes(file.type) ||
      !file.size ||
      file.size > 25 * 1024 * 1024
    ) {
      uploadError = 'Choose a PNG or JPEG image up to 25 MiB.';
      return;
    }
    const task = new AbortController();
    pendingFile = task;
    const before = e.state.doc;
    const uploadOwner = owner;
    const at = { from: e.state.selection.from, to: e.state.selection.to };
    uploading = true;
    busy?.(true);
    try {
      const fileInfo = await upload.mutateAsync({ target, file, key, signal: task.signal });
      if (e.isDestroyed || task.signal.aborted || uploadOwner !== owner || !source) return;
      if (!e.state.doc.eq(before)) {
        uploadError = 'The content changed. The uploaded image is available in Attachments.';
      } else {
        e.chain()
          .focus()
          .insertContentAt(at, { type: 'privateImage', attrs: { id: fileInfo.id } })
          .run();
      }
      source.uploaded?.(fileInfo);
      await client.invalidateQueries({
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
      if (retryable(error)) retry = { file, key };
    } finally {
      if (!task.signal.aborted) {
        upload.reset();
        pendingFile = undefined;
        uploading = false;
        busy?.(false);
      }
    }
  }

  type Suggest = { mode: 'slash' | 'people' | 'issues'; from: number; to: number; query: string };
  type Choice = { name: string; select: (e: Editor) => void };
  let suggest = $state.raw<Suggest>();
  let selected = $state(0);
  let search = $state('');
  let list = $state<HTMLDivElement>();
  const listId = $props.id();
  let inTable = $state(false);
  let allowTable = $state(false);
  $effect(() => {
    const requested = suggest?.mode === 'issues' ? suggest.query : '';
    const timer = setTimeout(() => (search = requested), 150);
    return () => clearTimeout(timer);
  });
  const matches = createQuery(() => {
    const q = search;
    const project = source?.options.project;
    return {
      queryKey: [...session.scope, 'search', project?.id, 'editor', q],
      enabled: !!project && suggest?.mode === 'issues' && suggest.query === q,
      queryFn: ({ signal }) =>
        searchIssues(new URLSearchParams({ project: project!.key, q }), signal)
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
    if (suggest.mode === 'people')
      return (source?.options.people ?? [])
        .filter((p) => p.name.toLowerCase().includes(q))
        .slice(0, 12)
        .map((p) => ({
          name: p.name,
          select: (e) =>
            e
              .chain()
              .focus()
              .insertContent([
                { type: 'mention', attrs: { id: p.id } },
                { type: 'text', text: ' ' }
              ])
              .run()
        }));
    if (suggest.mode === 'issues') {
      if (matches.isError || suggest.query !== search || !source) return [];
      const prefix = source.options.project.key + '-';
      return (matches.data ?? [])
        .filter((i) => i.key.startsWith(prefix))
        .slice(0, 12)
        .map((issue) => ({
          name: issue.key + ' · ' + issue.title,
          select: (e) => {
            if (!source?.issues?.some((ref) => ref.id === issue.id)) picked.set(issue.id, issue);
            e.chain()
              .focus()
              .insertContent([
                { type: 'issueChip', attrs: { id: issue.id } },
                { type: 'text', text: ' ' }
              ])
              .run();
          }
        }));
    }
    const commands: Choice[] = actions
      .filter(([key]) => !['bold', 'italic', 'strike', 'underline', 'code'].includes(key))
      .map(([, name, , run]) => ({ name, select: run }));
    if (pageMode) {
      commands.unshift({
        name: 'Heading 1',
        select: (e) => e.chain().focus().toggleHeading({ level: 1 }).run()
      });
      commands.push({ name: 'Checklist', select: (e) => e.chain().focus().toggleTaskList().run() });
      if (allowTable)
        commands.push({
          name: 'Table',
          select: (e) =>
            e.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()
        });
      if (source) commands.push({ name: 'Issue', select: () => insertTrigger('#') });
    }
    if (source) commands.push({ name: 'Mention', select: () => insertTrigger('@') });
    if (imageAllowed) commands.push({ name: 'Image', select: () => fileInput?.click() });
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
  const unavailable = $derived(disabled || !editor || uploading);
  function menuActions(keys: string[]) {
    return actions
      .filter(([key]) => keys.includes(key))
      .map(([key, name, icon, command]) => ({
        name,
        icon,
        active: key === 'horizontalRule' ? undefined : active.includes(key),
        run: () => {
          if (editor && !unavailable) command(editor);
        }
      }));
  }
  const styles = $derived([
    {
      name: 'Text',
      icon: Pilcrow,
      active: blockStyle === 'Text',
      run: () => editor?.chain().focus().setParagraph().run()
    },
    ...(pageMode
      ? [
          {
            name: 'Heading 1',
            icon: Heading1,
            active: active.includes('h1'),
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
      event.target.closest('a[href]')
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
    const instance = new Editor({
      element: root!,
      content: body,
      editable: !!update && !disabled,
      autofocus: focus ? 'end' : false,
      extensions: [
        ...extensions(pageMode, context, referenceView),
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
        handleDrop: (_, __, slice) => !slice.size,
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
            else void insertImage(files[0]);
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
    if (editor && update) editor.setEditable(!disabled && !uploading, false);
  });
  // A previous instance can finish posting while this composer is open.
  // Only sync external replacements; never reset the selection while typing.
  $effect(() => {
    if (editor && body !== lastBody) {
      lastBody = body;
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

{#if update}
  <div
    data-rich-editor
    class={['editor', { composer, 'page-editor': pageMode }]}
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
            if (file) void insertImage(file);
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
        Uploading image…
      </p>{/if}
    {#if uploadError}
      <div role="alert" class="p-2 flex flex-wrap gap-1 items-center text-destructive">
        {uploadError}
        {#if retry}<Button
            size="sm"
            variant="ghost"
            onclick={() => retry && insertImage(retry.file, retry.key)}
          >
            Retry image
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
    <div class={['rich', { page: pageMode }]} bind:this={root}></div>
    {#if suggest && (choices.length || suggest.mode !== 'slash')}
      <div class="suggestion-box">
        <div
          class="suggestion-list"
          id={listId}
          bind:this={list}
          role="group"
          aria-label={suggest.mode === 'people'
            ? 'Mention a member'
            : suggest.mode === 'issues'
              ? 'Insert an issue'
              : 'Insert a block'}
        >
          {#each choices as choice, i}
            <button
              type="button"
              class={{ selected: i === selected }}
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
              onmousedown={(e) => e.preventDefault()}
              onclick={() => choose(choice)}
            >
              <span class="truncate">{choice.name}</span>
              {#if selected === i}<kbd aria-hidden="true">↵</kbd>{/if}
            </button>
          {:else}
            <span class="block text-muted-foreground p-2" role="status">
              {suggest.mode === 'issues' && (matches.isFetching || suggest.query !== search)
                ? 'Searching…'
                : suggest.mode === 'issues' && matches.isError
                  ? failure(matches.error)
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
  <div class="rich page reader" bind:this={root}></div>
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
  .editor:focus-within {
    box-shadow: var(--focus-field);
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
  .separator {
    height: 18px;
    width: 1px;
    margin: 0 3px;
    background: var(--border);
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
    padding: 6px 0;
  }
  .page-editor .formatting {
    width: fit-content;
    max-width: 100%;
    border: 0;
    border-radius: 9px;
    background: var(--card);
    box-shadow: var(--raised);
    margin-block: 12px;
    z-index: 1;
    position: sticky;
    top: 4px;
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
  .rich :global(h2),
  .rich :global(h3) {
    margin: 8px 0 4px;
    font-weight: 600;
    color: var(--foreground);
  }
  .rich :global(h2) {
    font-size: 17px;
  }
  .rich :global(h3) {
    font-size: 15px;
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
  .rich.page :global(h2) {
    font-size: 20px;
    margin: 32px 0 8px;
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
    padding: 6px 0;
    max-height: none;
    min-height: 240px;
  }
  .rich.reader :global(.tiptap) {
    padding: 0;
    min-height: 0;
    cursor: text;
  }
  .rich.reader :global(.tiptap:focus-visible) {
    outline: 2px solid var(--focus-outline);
    outline-offset: 3px;
  }
  .rich :global(h1) {
    font-size: 22px;
    font-weight: 650;
    line-height: 1.3;
    margin: 1.2rem 0 0.5rem;
  }
  .rich :global(.mention),
  .rich :global(.issue-chip) {
    padding: 1px 5px;
    border-radius: 4px;
    font-size: 0.95em;
    background: var(--accent);
    color: var(--accent-foreground);
    font-weight: 500;
    box-decoration-break: clone;
  }
  .rich :global(.issue-chip) {
    text-decoration: none;
    box-shadow: inset 0 0 0 1px var(--border);
  }
  .rich :global(.issue-chip:hover) {
    text-decoration: underline;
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
    background: light-dark(#fdf0ca, #59462d);
    box-shadow: inset 0 -1px #b5832c;
    cursor: pointer;
  }
  .rich :global(.passage.selected),
  .rich :global(.passage.selected .passage) {
    background: light-dark(#ffe297, #765123);
    box-shadow: inset 0 -2px #ac6e1c;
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
    border-collapse: collapse;
    width: 100%;
    table-layout: fixed;
    margin: 12px 0;
  }
  .rich :global(th),
  .rich :global(td) {
    position: relative;
    border: 1px solid var(--border);
    padding: 6px 9px;
    text-align: left;
    vertical-align: top;
    min-width: 2ch;
  }
  .rich :global(th) {
    background: var(--muted);
    font-weight: 600;
  }
  .rich :global(.selectedCell) {
    background: var(--accent);
  }
  .suggestion-box {
    position: relative;
    z-index: 3;
  }
  .suggestion-list {
    max-height: min(205px, 32dvh);
    overflow: auto;
    overscroll-behavior: contain;
    padding: 4px;
    background: var(--popover);
    color: var(--popover-foreground);
    border-top: 1px solid var(--border);
    border-radius: 0 0 8px 8px;
  }
  .suggestion-list button {
    background: transparent;
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 30px;
    border-radius: 4px;
    padding: 4px 8px;
    text-align: left;
  }
  .suggestion-list .selected,
  .suggestion-list button:hover {
    background: var(--accent);
    color: var(--accent-foreground);
  }
  .suggestion-list kbd {
    color: var(--muted-foreground);
    font-family: inherit;
    font-size: 11px;
  }
</style>
