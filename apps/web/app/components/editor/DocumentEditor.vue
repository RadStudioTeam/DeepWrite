<script setup lang="ts">
/**
 * DeepWrite Lexical wrapper — the only place Lexical is allowed to leak.
 *
 * Everything outside talks to the exposed DeepWrite handle:
 *   getSnapshot(), focus(), getAIContext(), replaceSelection(), insertAtSelection(),
 *   insertAfterSelection(), insertCitation(), setContent()
 * and receives `change` / `selection-change` events.
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  $createParagraphNode,
  $createRangeSelection,
  $createTextNode,
  $getNodeByKey,
  $getRoot,
  $getSelection,
  $isElementNode,
  $isLineBreakNode,
  $isParagraphNode,
  $isRangeSelection,
  $isTextNode,
  $setSelection,
  CLEAR_HISTORY_COMMAND,
  createEditor,
  FORMAT_TEXT_COMMAND,
  REDO_COMMAND,
  UNDO_COMMAND,
  type EditorState,
  type ElementNode,
  type LexicalEditor,
  type LexicalNode,
  type RangeSelection,
  type SerializedEditorState,
  type UpdateListenerPayload,
} from 'lexical'
import {
  $createHeadingNode,
  $createQuoteNode,
  $isHeadingNode,
  $isQuoteNode,
  HeadingNode,
  QuoteNode,
  registerRichText,
} from '@lexical/rich-text'
import { createEmptyHistoryState, registerHistory } from '@lexical/history'
import {
  $isListNode,
  INSERT_ORDERED_LIST_COMMAND,
  INSERT_UNORDERED_LIST_COMMAND,
  ListItemNode,
  ListNode,
  registerList,
  REMOVE_LIST_COMMAND,
} from '@lexical/list'
import {
  $convertFromMarkdownString,
  $convertToMarkdownString,
  $generateNodesFromMarkdownString,
  BOLD_ITALIC_STAR,
  BOLD_ITALIC_UNDERSCORE,
  BOLD_UNDERSCORE,
  BOLD_STAR,
  CODE,
  HEADING,
  INLINE_CODE,
  ITALIC_STAR,
  ITALIC_UNDERSCORE,
  ORDERED_LIST,
  QUOTE,
  STRIKETHROUGH,
  UNORDERED_LIST,
  registerMarkdownShortcuts,
  type Transformer,
} from '@lexical/markdown'
import { $createCodeNode, CodeHighlightNode, CodeNode } from '@lexical/code'
import { $setBlocksType } from '@lexical/selection'
import { $getNearestNodeOfType, mergeRegister } from '@lexical/utils'
import EditorToolbar from './EditorToolbar.vue'
import type {
  DocumentEditorHandle,
  EditorAIContext,
  EditorSelectionDetail,
  EditorSnapshot,
  EditorToolbarCommand,
  EditorToolbarState,
} from '~/types/editor'
import { CONTEXT_MAX } from '~/utils/editor'

const props = withDefaults(
  defineProps<{
    placeholder?: string
    ariaLabel?: string
  }>(),
  {
    placeholder: '从第一句话开始，写下你的想法……',
    ariaLabel: '文档正文',
  },
)

const emit = defineEmits<{
  (e: 'change'): void
  (e: 'selection-change', detail: EditorSelectionDetail): void
}>()

/* ------------------------------ Constants ------------------------------ */

const LOAD_TAG = 'dw-load'
const INSERT_TAG = 'dw-insert'

/**
 * Markdown transformers: headings, quote, ordered/unordered lists, fenced code
 * and inline code, bold/italic/strikethrough. Links are intentionally not
 * included so we don't need LinkNode; plain URLs stay as text.
 */
const EDITOR_TRANSFORMERS: Transformer[] = [
  HEADING,
  QUOTE,
  UNORDERED_LIST,
  ORDERED_LIST,
  CODE,
  INLINE_CODE,
  BOLD_ITALIC_STAR,
  BOLD_ITALIC_UNDERSCORE,
  BOLD_STAR,
  BOLD_UNDERSCORE,
  ITALIC_STAR,
  ITALIC_UNDERSCORE,
  STRIKETHROUGH,
]

const EDITOR_NODES = [HeadingNode, QuoteNode, ListNode, ListItemNode, CodeNode, CodeHighlightNode]

const EDITOR_THEME = {
  paragraph: 'ed-p',
  heading: { h1: 'ed-h1', h2: 'ed-h2', h3: 'ed-h3' },
  quote: 'ed-quote',
  list: {
    ul: 'ed-ul',
    ol: 'ed-ol',
    listitem: 'ed-li',
    nested: { listitem: 'ed-li-nested' },
  },
  text: {
    bold: 'ed-bold',
    italic: 'ed-italic',
    code: 'ed-inline-code',
    strikethrough: 'ed-strike',
  },
  code: 'ed-code',
}

const DEFAULT_TOOLBAR_STATE: EditorToolbarState = {
  bold: false,
  italic: false,
  code: false,
  block: 'paragraph',
  list: 'none',
}

/* ------------------------------ State ------------------------------ */

interface SelectionCache {
  anchorKey: string
  anchorOffset: number
  anchorType: 'text' | 'element'
  focusKey: string
  focusOffset: number
  focusType: 'text' | 'element'
}

const rootEl = ref<HTMLElement | null>(null)
const isEmpty = ref(true)
const toolbar = ref<EditorToolbarState>({ ...DEFAULT_TOOLBAR_STATE })
const canUndo = ref(false)
const canRedo = ref(false)

let editor: LexicalEditor | null = null
let unregister: (() => void) | null = null
let selectionCache: SelectionCache | null = null
let lastEmittedSelection = ''

const showPlaceholder = computed(() => isEmpty.value)

/* ------------------------------ Selection helpers ------------------------------ */

/**
 * Lexical 0.54 no longer exposes `editor.isFocused()`; focus is simply whether
 * the contenteditable root (or something inside it) currently owns the DOM focus.
 * When focus moves to the copilot panel we keep the last cached selection so AI
 * actions still target what the user had selected.
 */
function isEditorFocused(): boolean {
  const root = editor?.getRootElement()
  if (!root || typeof document === 'undefined') return false
  const active = document.activeElement
  return active === root || (active instanceof Node && root.contains(active))
}

function captureSelection(selection: RangeSelection): SelectionCache {
  return {
    anchorKey: selection.anchor.key,
    anchorOffset: selection.anchor.offset,
    anchorType: selection.anchor.type,
    focusKey: selection.focus.key,
    focusOffset: selection.focus.offset,
    focusType: selection.focus.type,
  }
}

function clampPointOffset(node: LexicalNode, offset: number, type: 'text' | 'element'): number {
  if (type === 'text' && $isTextNode(node)) {
    return Math.max(0, Math.min(offset, node.getTextContentSize()))
  }
  if ($isElementNode(node)) {
    return Math.max(0, Math.min(offset, node.getChildrenSize()))
  }
  return Math.max(0, offset)
}

/** Rebuild a RangeSelection from the cache; null when the nodes no longer exist. */
function $selectionFromCache(cache: SelectionCache): RangeSelection | null {
  const anchorNode = $getNodeByKey(cache.anchorKey)
  const focusNode = $getNodeByKey(cache.focusKey)
  if (!anchorNode || !focusNode) return null
  const selection = $createRangeSelection()
  selection.anchor.set(cache.anchorKey, clampPointOffset(anchorNode, cache.anchorOffset, cache.anchorType), cache.anchorType)
  selection.focus.set(cache.focusKey, clampPointOffset(focusNode, cache.focusOffset, cache.focusType), cache.focusType)
  return selection
}

/** The selection AI actions should target: live when focused, cached otherwise. */
function $effectiveSelection(): RangeSelection | null {
  const live = $getSelection()
  if (isEditorFocused() && $isRangeSelection(live)) return live
  if (selectionCache) {
    const cached = $selectionFromCache(selectionCache)
    if (cached) return cached
  }
  return $isRangeSelection(live) ? live : null
}

/** Collapse a range to the end of its selection (the point after the text). */
function $collapseToEnd(selection: RangeSelection): RangeSelection {
  const end = selection.isBackward() ? selection.anchor : selection.focus
  const collapsed = $createRangeSelection()
  collapsed.anchor.set(end.key, end.offset, end.type)
  collapsed.focus.set(end.key, end.offset, end.type)
  return collapsed
}

function $topLevelBlock(node: LexicalNode | null): LexicalNode | null {
  let current: LexicalNode | null = node
  while (current) {
    const parent: ElementNode | null = current.getParent()
    if (!parent || parent.getType() === 'root') return current
    current = parent
  }
  return null
}

function $readToolbarState(selection: RangeSelection | null): EditorToolbarState {
  const state: EditorToolbarState = { ...DEFAULT_TOOLBAR_STATE }
  if (!selection) return state
  state.bold = selection.hasFormat('bold')
  state.italic = selection.hasFormat('italic')
  state.code = selection.hasFormat('code')
  const anchorNode = selection.anchor.getNode()
  const listNode = $getNearestNodeOfType(anchorNode, ListNode)
  if (listNode) state.list = listNode.getListType() === 'number' ? 'ordered' : 'bullet'
  const blockNode = $topLevelBlock(anchorNode)
  if (blockNode) {
    if ($isHeadingNode(blockNode)) {
      const tag = blockNode.getTag()
      state.block = tag === 'h1' ? 'h1' : tag === 'h2' ? 'h2' : tag === 'h3' ? 'h3' : 'paragraph'
    } else if ($isQuoteNode(blockNode)) {
      state.block = 'quote'
    } else if (blockNode.getType() === 'code') {
      state.block = 'code'
    } else {
      state.block = 'paragraph'
    }
  }
  return state
}

/* ------------------------------ Plain text + AI context ------------------------------ */

interface FlatText {
  text: string
  offsets: Map<string, { start: number; end: number }>
}

/**
 * Flatten the document into plain text with stable offsets per node:
 * top-level blocks are separated by a blank line, soft line breaks by "\n".
 * Node keys let us map selection points onto offsets for AI context.
 */
function $buildFlatText(): FlatText {
  const root = $getRoot()
  let text = ''
  const offsets = new Map<string, { start: number; end: number }>()

  function visit(node: LexicalNode): void {
    if ($isTextNode(node)) {
      const start = text.length
      text += node.getTextContent()
      offsets.set(node.getKey(), { start, end: text.length })
      return
    }
    if ($isLineBreakNode(node)) {
      const start = text.length
      text += '\n'
      offsets.set(node.getKey(), { start, end: text.length })
      return
    }
    const start = text.length
    if ($isElementNode(node)) {
      for (const child of node.getChildren()) visit(child)
    } else {
      text += node.getTextContent()
    }
    offsets.set(node.getKey(), { start, end: text.length })
  }

  const children = root.getChildren()
  children.forEach((child, index) => {
    if (index > 0) text += '\n\n'
    visit(child)
  })
  offsets.set(root.getKey(), { start: 0, end: text.length })
  return { text, offsets }
}

function $pointOffset(point: { key: string; offset: number; type: 'text' | 'element' }, flat: FlatText): number | null {
  const entry = flat.offsets.get(point.key)
  if (!entry) return null
  const node = $getNodeByKey(point.key)
  if (!node) return null
  if ($isTextNode(node) || point.type === 'text') {
    return Math.max(entry.start, Math.min(entry.start + point.offset, entry.end))
  }
  if ($isElementNode(node)) {
    if (point.offset < node.getChildrenSize()) {
      const child = node.getChildAtIndex(point.offset)
      const childEntry = child ? flat.offsets.get(child.getKey()) : null
      if (childEntry) return childEntry.start
    }
    return entry.end
  }
  return entry.end
}

function $contextFromSelection(selection: RangeSelection): EditorAIContext {
  const flat = $buildFlatText()
  const anchorOffset = $pointOffset(selection.anchor, flat)
  const focusOffset = $pointOffset(selection.focus, flat)
  if (anchorOffset === null || focusOffset === null) {
    return {
      selectedText: selection.getTextContent(),
      contextBefore: flat.text.length > CONTEXT_MAX ? flat.text.slice(-CONTEXT_MAX) : flat.text,
      contextAfter: '',
    }
  }
  const start = Math.min(anchorOffset, focusOffset)
  const end = Math.max(anchorOffset, focusOffset)
  const before = flat.text.slice(0, start)
  const after = flat.text.slice(end)
  return {
    selectedText: flat.text.slice(start, end),
    contextBefore: before.length > CONTEXT_MAX ? before.slice(-CONTEXT_MAX) : before,
    contextAfter: after.length > CONTEXT_MAX ? after.slice(0, CONTEXT_MAX) : after,
  }
}

/* ------------------------------ Update listener ------------------------------ */

function handleUpdate(payload: UpdateListenerPayload): void {
  const ed = editor
  if (!ed) return
  const focused = isEditorFocused()
  const isLoad = payload.tags.has(LOAD_TAG)
  const isInsert = payload.tags.has(INSERT_TAG)
  const hasDirty = payload.dirtyLeaves.size > 0 || payload.dirtyElements.size > 0

  let nextCache: SelectionCache | null = selectionCache
  let nextToolbar: EditorToolbarState = toolbar.value
  let nextEmpty = isEmpty.value
  let selectedText = lastEmittedSelection

  payload.editorState.read(() => {
    const live = $getSelection()
    let effective: RangeSelection | null = null
    if (isLoad) {
      nextCache = $isRangeSelection(live) ? captureSelection(live) : null
      effective = nextCache ? $selectionFromCache(nextCache) : null
    } else if (focused) {
      if ($isRangeSelection(live)) {
        nextCache = captureSelection(live)
        effective = live
      }
    } else {
      // Focus is outside the editor (e.g. a copilot button): keep the last
      // effective selection so AI actions still target what the user selected.
      if (isInsert && $isRangeSelection(live)) nextCache = captureSelection(live)
      effective = nextCache ? $selectionFromCache(nextCache) : null
    }
    selectedText = effective ? effective.getTextContent() : ''
    nextToolbar = $readToolbarState(effective)
    nextEmpty = $getRoot().getTextContent().trim().length === 0
  })

  selectionCache = nextCache
  toolbar.value = nextToolbar
  isEmpty.value = nextEmpty

  if (isLoad) return

  if (selectedText !== lastEmittedSelection) {
    lastEmittedSelection = selectedText
    emit('selection-change', { selectedText, hasSelection: selectedText.length > 0 })
  }
  if (hasDirty) emit('change')
}

/* ------------------------------ Draft insertion ------------------------------ */

/**
 * Convert an AI draft into Lexical nodes using the Markdown transformers, so
 * headings/lists/emphasis in model output render properly. A single paragraph
 * is inserted inline (continuing the current paragraph); multiple blocks are
 * inserted as blocks (splitting the current paragraph where needed).
 */
function $buildDraftNodes(text: string): LexicalNode[] {
  const clean = text.replace(/\r\n?/g, '\n').replace(/\u00a0/g, ' ').trim()
  if (!clean) return []
  return $generateNodesFromMarkdownString(clean, EDITOR_TRANSFORMERS)
}

function $insertDraft(text: string, mode: 'replace' | 'cursor'): void {
  const draftNodes = $buildDraftNodes(text)
  if (draftNodes.length === 0) return

  let selection = $effectiveSelection()
  if (!selection) {
    selection = $getRoot().selectEnd()
    if (!$isRangeSelection(selection)) return
  }
  if (mode === 'cursor' && !selection.isCollapsed()) {
    selection = $collapseToEnd(selection)
  }
  $setSelection(selection)

  const first = draftNodes[0]
  if (draftNodes.length === 1 && first && $isParagraphNode(first)) {
    const children = first.getChildren()
    if (children.length === 0) {
      selection.insertNodes([$createTextNode(' ')])
      return
    }
    selection.insertNodes(children)
    return
  }
  selection.insertNodes(draftNodes)
}

function $ensureContent(): void {
  const root = $getRoot()
  if (root.getChildrenSize() === 0) root.append($createParagraphNode())
}

/* ------------------------------ Toolbar commands ------------------------------ */

function runCommand(command: EditorToolbarCommand): void {
  const ed = editor
  if (!ed) return
  // Toolbar buttons preventDefault on mousedown, so this is normally a no-op.
  // If focus was elsewhere, restore it so commands target the cached selection.
  if (!isEditorFocused()) ed.focus()

  switch (command) {
    case 'undo':
      ed.dispatchCommand(UNDO_COMMAND, undefined)
      return
    case 'redo':
      ed.dispatchCommand(REDO_COMMAND, undefined)
      return
    case 'bold':
      ed.dispatchCommand(FORMAT_TEXT_COMMAND, 'bold')
      return
    case 'italic':
      ed.dispatchCommand(FORMAT_TEXT_COMMAND, 'italic')
      return
    case 'code':
      ed.dispatchCommand(FORMAT_TEXT_COMMAND, 'code')
      return
    case 'bullet': {
      if (toolbar.value.list === 'bullet') ed.dispatchCommand(REMOVE_LIST_COMMAND, undefined)
      else ed.dispatchCommand(INSERT_UNORDERED_LIST_COMMAND, undefined)
      return
    }
    case 'ordered': {
      if (toolbar.value.list === 'ordered') ed.dispatchCommand(REMOVE_LIST_COMMAND, undefined)
      else ed.dispatchCommand(INSERT_ORDERED_LIST_COMMAND, undefined)
      return
    }
    default:
      break
  }

  const current = toolbar.value
  const activeSame =
    (command === 'h1' && current.block === 'h1') ||
    (command === 'h2' && current.block === 'h2') ||
    (command === 'h3' && current.block === 'h3') ||
    (command === 'quote' && current.block === 'quote') ||
    (command === 'code-block' && current.block === 'code')
  if (current.list !== 'none' && command !== 'paragraph') {
    ed.dispatchCommand(REMOVE_LIST_COMMAND, undefined)
  }

  ed.update(() => {
    const selection = $getSelection()
    if (!$isRangeSelection(selection)) return
    let factory: (() => ElementNode) | null = null
    if (command === 'paragraph') {
      factory = () => $createParagraphNode()
    } else if (command === 'h1') {
      factory = () => $createHeadingNode('h1')
    } else if (command === 'h2') {
      factory = () => $createHeadingNode('h2')
    } else if (command === 'h3') {
      factory = () => $createHeadingNode('h3')
    } else if (command === 'quote') {
      factory = () => $createQuoteNode()
    } else if (command === 'code-block') {
      factory = () => $createCodeNode()
    }
    if (!factory) return
    if (activeSame) factory = () => $createParagraphNode()
    $setBlocksType(selection, factory)
  })
}

/* ------------------------------ DeepWrite API ------------------------------ */

function getSnapshot(): EditorSnapshot {
  const ed = editor
  if (!ed) return { markdown: '', json: null, plainText: '' }
  return ed.read(() => {
    const markdown = $convertToMarkdownString(EDITOR_TRANSFORMERS)
    const plainText = $getRoot().getTextContent()
    return { markdown, json: ed.getEditorState().toJSON(), plainText }
  })
}

function focus(): void {
  editor?.focus()
}

function getAIContext(): EditorAIContext {
  const ed = editor
  if (!ed) return { selectedText: '', contextBefore: '', contextAfter: '' }
  return ed.read(() => {
    const live = $getSelection()
    let effective: RangeSelection | null = null
    if (isEditorFocused() && $isRangeSelection(live)) effective = live
    else if (selectionCache) effective = $selectionFromCache(selectionCache)
    if (!effective && $isRangeSelection(live)) effective = live
    if (!effective) {
      const text = $getRoot().getTextContent()
      return {
        selectedText: '',
        contextBefore: text.length > CONTEXT_MAX ? text.slice(-CONTEXT_MAX) : text,
        contextAfter: '',
      }
    }
    return $contextFromSelection(effective)
  })
}

function replaceSelection(text: string): void {
  const ed = editor
  if (!ed || !text || !text.trim()) return
  ed.update(() => $insertDraft(text, 'replace'), { tag: INSERT_TAG })
}

function insertAtSelection(text: string): void {
  const ed = editor
  if (!ed || !text || !text.trim()) return
  ed.update(() => $insertDraft(text, 'cursor'), { tag: INSERT_TAG })
}

/** Insert after the current selection/cursor (same target as insertAtSelection, named for clarity). */
function insertAfterSelection(text: string): void {
  insertAtSelection(text)
}

function insertCitation(index: number): void {
  const ed = editor
  if (!ed) return
  const marker = `[${Math.max(1, Math.round(index))}]`
  ed.update(() => {
    let selection = $effectiveSelection()
    if (!selection) {
      selection = $getRoot().selectEnd()
      if (!$isRangeSelection(selection)) return
    }
    if (!selection.isCollapsed()) selection = $collapseToEnd(selection)
    $setSelection(selection)
    selection.insertNodes([$createTextNode(marker)])
  }, { tag: INSERT_TAG })
}

function parseContentJson(raw: unknown): EditorState | null {
  const ed = editor
  if (!ed || raw == null || raw === '') return null
  try {
    const value: unknown = typeof raw === 'string' ? JSON.parse(raw) : raw
    if (!value || typeof value !== 'object' || !('root' in value)) return null
    return ed.parseEditorState(value as SerializedEditorState)
  } catch {
    return null
  }
}

function setContent(content: { contentJson?: unknown; contentMd?: string }): void {
  const ed = editor
  if (!ed) return
  const state = parseContentJson(content.contentJson)
  if (state) {
    ed.setEditorState(state, { tag: LOAD_TAG })
  } else {
    const markdown = content.contentMd || ''
    ed.update(() => {
      $convertFromMarkdownString(markdown, EDITOR_TRANSFORMERS)
      $ensureContent()
    }, { tag: LOAD_TAG })
  }
  // Start each loaded document with no selection and a clean undo stack.
  ed.update(() => {
    $setSelection(null)
  }, { tag: LOAD_TAG })
  ed.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined)
  selectionCache = null
  if (lastEmittedSelection !== '') {
    lastEmittedSelection = ''
    emit('selection-change', { selectedText: '', hasSelection: false })
  }
}

const handle: DocumentEditorHandle = {
  getSnapshot,
  focus,
  getAIContext,
  replaceSelection,
  insertAtSelection,
  insertAfterSelection,
  insertCitation,
  setContent,
}

defineExpose(handle)

/* ------------------------------ Lifecycle ------------------------------ */

onMounted(() => {
  const root = rootEl.value
  if (!root) return
  const historyState = createEmptyHistoryState()
  const ed = createEditor({
    namespace: 'DeepWriteEditor',
    nodes: EDITOR_NODES,
    theme: EDITOR_THEME,
    onError(error) {
      console.error('[DocumentEditor]', error)
    },
  })
  editor = ed
  unregister = mergeRegister(
    registerRichText(ed),
    registerHistory(ed, historyState, 500, () => Date.now(), (state) => {
      canUndo.value = state.undoStack.length > 0
      canRedo.value = state.redoStack.length > 0
    }),
    registerList(ed),
    registerMarkdownShortcuts(ed, EDITOR_TRANSFORMERS),
    ed.registerUpdateListener(handleUpdate),
  )
  ed.setRootElement(root)
})

onBeforeUnmount(() => {
  unregister?.()
  unregister = null
  if (editor) {
    editor.setRootElement(null)
    editor = null
  }
  selectionCache = null
})
</script>

<template>
  <div class="doc-editor">
    <EditorToolbar
      :state="toolbar"
      :can-undo="canUndo"
      :can-redo="canRedo"
      @command="runCommand"
    />
    <div class="editor-canvas">
      <!-- Lexical 0.54 expects the host to be contenteditable itself (it no
           longer toggles the attribute on the root element). -->
      <div
        ref="rootEl"
        class="editor-content"
        contenteditable="true"
        role="textbox"
        :aria-label="ariaLabel"
        aria-multiline="true"
        spellcheck="false"
      />
      <div v-if="showPlaceholder" class="editor-placeholder" aria-hidden="true">{{ placeholder }}</div>
    </div>
  </div>
</template>

<style scoped>
.doc-editor {
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.editor-canvas {
  position: relative;
}

.editor-content {
  min-height: 540px;
  padding: 36px 48px 84px;
  font-family: var(--font-serif);
  font-size: 17.5px;
  line-height: 1.9;
  letter-spacing: 0.012em;
  color: var(--ink);
  caret-color: var(--cinnabar);
  outline: none;
  word-break: break-word;
  overflow-wrap: anywhere;
}

.editor-content:focus,
.editor-content:focus-visible {
  outline: none;
}

.editor-placeholder {
  position: absolute;
  top: 38px;
  left: 48px;
  right: 48px;
  font-family: var(--font-serif);
  font-size: 17.5px;
  line-height: 1.9;
  letter-spacing: 0.012em;
  color: var(--ink-4);
  pointer-events: none;
  user-select: none;
}

.editor-content :deep(::selection) {
  background: rgba(185, 74, 47, 0.2);
  color: var(--ink);
}

/* Paragraphs */
.editor-content :deep(.ed-p) {
  margin: 0 0 1.05em;
  min-height: 1.9em;
}

.editor-content :deep(.ed-p:last-child) {
  margin-bottom: 0;
}

/* Headings — generous serif hierarchy */
.editor-content :deep(.ed-h1),
.editor-content :deep(.ed-h2),
.editor-content :deep(.ed-h3) {
  font-family: var(--font-serif);
  font-weight: 650;
  color: var(--ink);
  letter-spacing: 0.025em;
  text-wrap: balance;
}

.editor-content :deep(.ed-h1) {
  margin: 1.5em 0 0.7em;
  font-size: 30px;
  line-height: 1.35;
}

.editor-content :deep(.ed-h2) {
  margin: 1.45em 0 0.62em;
  font-size: 24px;
  line-height: 1.4;
}

.editor-content :deep(.ed-h3) {
  margin: 1.35em 0 0.55em;
  font-size: 20px;
  line-height: 1.45;
}

.editor-content :deep(.ed-h1:first-child),
.editor-content :deep(.ed-h2:first-child),
.editor-content :deep(.ed-h3:first-child),
.editor-content :deep(.ed-p:first-child),
.editor-content :deep(.ed-quote:first-child),
.editor-content :deep(.ed-ul:first-child),
.editor-content :deep(.ed-ol:first-child),
.editor-content :deep(.ed-code:first-child) {
  margin-top: 0;
}

/* Blockquote with the cinnabar rule */
.editor-content :deep(.ed-quote) {
  margin: 1.25em 0;
  padding: 2px 0 2px 22px;
  border-left: 3px solid var(--cinnabar);
  color: var(--ink-2);
  background: linear-gradient(90deg, rgba(185, 74, 47, 0.05) 0%, rgba(185, 74, 47, 0) 72%);
  border-radius: 0 8px 8px 0;
}

.editor-content :deep(.ed-quote .ed-p) {
  margin-bottom: 0.55em;
}

.editor-content :deep(.ed-quote .ed-p:last-child) {
  margin-bottom: 0;
}

/* Lists */
.editor-content :deep(.ed-ul),
.editor-content :deep(.ed-ol) {
  margin: 0 0 1.05em;
  padding-left: 1.6em;
}

.editor-content :deep(.ed-ul) {
  list-style: disc;
}

.editor-content :deep(.ed-ol) {
  list-style: decimal;
}

.editor-content :deep(.ed-li) {
  margin: 0.22em 0;
  padding-left: 0.18em;
}

.editor-content :deep(.ed-li::marker) {
  color: var(--cinnabar);
  font-family: var(--font-sans);
  font-size: 0.82em;
}

.editor-content :deep(.ed-ul .ed-ul) {
  list-style: circle;
  margin: 0.22em 0 0;
}

.editor-content :deep(.ed-ul .ed-ol) {
  list-style: lower-alpha;
  margin: 0.22em 0 0;
}

.editor-content :deep(.ed-li-nested) {
  margin: 0.18em 0;
}

/* Inline formats */
.editor-content :deep(.ed-bold) {
  font-weight: 700;
}

.editor-content :deep(.ed-italic) {
  font-style: italic;
}

.editor-content :deep(.ed-strike) {
  text-decoration: line-through;
  color: var(--ink-3);
}

.editor-content :deep(.ed-inline-code) {
  padding: 1px 5px;
  border-radius: 5px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 0.86em;
  color: var(--cinnabar-ink);
  letter-spacing: 0;
}

/* Code blocks */
.editor-content :deep(.ed-code) {
  display: block;
  margin: 1.15em 0;
  padding: 14px 17px;
  border: 1px solid var(--line);
  border-radius: 11px;
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 13px;
  line-height: 1.75;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-x: auto;
  tab-size: 2;
  letter-spacing: 0;
}

.editor-content :deep(.ed-code:last-child) {
  margin-bottom: 0;
}

@media (max-width: 1024px) {
  .editor-content {
    padding: 30px 34px 72px;
  }

  .editor-placeholder {
    top: 32px;
    left: 34px;
    right: 34px;
  }
}

@media (max-width: 768px) {
  .editor-content {
    min-height: 420px;
    padding: 24px 20px 64px;
    font-size: 16.5px;
    line-height: 1.88;
  }

  .editor-placeholder {
    top: 26px;
    left: 20px;
    right: 20px;
    font-size: 16.5px;
    line-height: 1.88;
  }

  .editor-content :deep(.ed-h1) {
    font-size: 25px;
  }

  .editor-content :deep(.ed-h2) {
    font-size: 21px;
  }

  .editor-content :deep(.ed-h3) {
    font-size: 18.5px;
  }

  .editor-content :deep(.ed-quote) {
    padding-left: 15px;
  }

  .editor-content :deep(.ed-code) {
    padding: 11px 13px;
    font-size: 12.5px;
  }
}
</style>
