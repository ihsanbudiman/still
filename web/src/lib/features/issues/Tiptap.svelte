<script lang="ts" module>
  import { Editor, getSchema } from '@tiptap/core';
  import StarterKit from '@tiptap/starter-kit';
  import Placeholder from '@tiptap/extension-placeholder';
  import { DOMSerializer, Slice } from '@tiptap/pm/model';
  import { pasted, safeLink } from './document';

  const kit = StarterKit.configure({
    heading: { levels: [2, 3] },
    trailingNode: false,
    link: { openOnClick: false, isAllowedUri: safeLink, autolink: false, linkOnPaste: false }
  });
  const renderSchema = getSchema([kit]);
  const serializer = DOMSerializer.fromSchema(renderSchema);
</script>

<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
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
  import type { RichText } from '$lib/api/client';
  let {
    body,
    label,
    placeholder,
    disabled = false,
    focus = false,
    update,
    submit
  }: {
    body: RichText;
    label?: string;
    placeholder?: string;
    disabled?: boolean;
    focus?: boolean;
    update?: (body: RichText) => void;
    submit?: () => void;
  } = $props();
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

  let lastBody: RichText;
  onMount(() => {
    if (!update) return;
    lastBody = body;
    const instance = new Editor({
      element: root!,
      content: body,
      editable: !disabled,
      autofocus: focus ? 'end' : false,
      extensions: [kit, Placeholder.configure({ placeholder })],
      editorProps: {
        attributes: { role: 'textbox', 'aria-label': label ?? 'Editor', 'aria-multiline': 'true' },
        // ProseMirror matches node and mark types by identity, not by name.
        transformPasted: (slice, view) =>
          slice.size ? Slice.fromJSON(view.state.schema, pasted(slice.toJSON())) : slice,
        // A clipboard image or other unsupported node may parse to an
        // empty slice. Replacing a selection with that slice deletes text.
        handlePaste: (_, event, slice) => {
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
      onTransaction: ({ editor }) => {
        // setContent can dispatch while Svelte is reconciling an editor.
        // Publish toolbar state after the current document update settles.
        queueMicrotask(() => {
          if (editor.isDestroyed) return;
          active = actions
            .filter(([name]) =>
              name === 'h2' || name === 'h3'
                ? editor.isActive('heading', { level: Number(name[1]) })
                : editor.isActive(name)
            )
            .map(([name]) => name);
        });
      },
      onUpdate: ({ editor }) => {
        lastBody = editor.getJSON();
        update?.(lastBody);
      }
    });
    editor = instance;
    return () => instance.destroy();
  });
  $effect(() => {
    if (editor) editor.setEditable(!disabled, false);
  });
  // A previous instance can finish posting while this composer is open.
  // Only sync external replacements; never reset the selection while typing.
  $effect(() => {
    if (editor && body !== lastBody) {
      lastBody = body;
      editor.commands.setContent(body, { emitUpdate: false });
    }
  });
  // Render with the same extensions as the editor without creating ProseMirror
  // views for each comment or interpolating user-supplied markup.
  function render(element: HTMLDivElement) {
    element.replaceChildren(serializer.serializeFragment(renderSchema.nodeFromJSON(body).content));
  }
</script>

{#if update}
  <div class="rounded-lg border border-input focus-within:border-ring">
    <div role="group" aria-label="Text formatting" class="flex flex-wrap gap-px border-b p-1">
      {#each actions as [key, name, Icon, run]}
        <Button
          size="icon-sm"
          variant="ghost"
          class="aria-pressed:bg-accent aria-pressed:text-accent-foreground"
          aria-label={name}
          title={name}
          disabled={disabled || !editor}
          aria-pressed={active.includes(key)}
          onmousedown={(event) => event.preventDefault()}
          onclick={() => editor && run(editor)}
        >
          <Icon />
        </Button>
      {/each}
    </div>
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
    <div class="rich" bind:this={root}></div>
  </div>
{:else}
  <div class="rich text-secondary-foreground" {@attach render}></div>
{/if}

<style>
  .rich {
    font-size: 13.5px;
    line-height: 1.6;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }
  .rich :global(.tiptap) {
    padding: 10px 12px;
    min-height: 76px;
    outline: none;
    max-height: 40dvh;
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
</style>
