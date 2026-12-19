<script setup lang="ts">
/**
 * DeepWrite LaTeX editor wrapper — the only place CodeMirror/LaTeX editing
 * internals are allowed to leak.
 *
 * Everything outside talks to the exposed DeepWrite handle:
 *   getSnapshot(), focus(), getAIContext(), replaceSelection(), insertAtSelection(),
 *   insertAfterSelection(), insertCitation(), setContent()
 * and receives `change` / `selection-change` events. The canonical content is
 * LaTeX source (`content_tex`); Markdown (`content_md`) is only used as a
 * fallback when no LaTeX body is available.
 */
import { onBeforeUnmount, onMounted, ref } from 'vue'
import type { Extension } from '@codemirror/state'
import { EditorState } from '@codemirror/state'
import type { ViewUpdate } from '@codemirror/view'
import {
  EditorView,
  drawSelection,
  dropCursor,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  placeholder as cmPlaceholder,
} from '@codemirror/view'
import {
  defaultKeymap,
  history,
  historyKeymap,
  redo,
  redoDepth,
  undo,
  undoDepth,
} from '@codemirror/commands'
import { HighlightStyle, StreamLanguage, bracketMatching, syntaxHighlighting } from '@codemirror/language'
import { stex } from '@codemirror/legacy-modes/mode/stex'
import type { Completion, CompletionContext, CompletionResult } from '@codemirror/autocomplete'
import {
  autocompletion,
  closeBrackets,
  closeBracketsKeymap,
  snippet,
  snippetCompletion,
} from '@codemirror/autocomplete'
import { tags } from '@lezer/highlight'
import EditorToolbar from './EditorToolbar.vue'
import LatexPreview from './LatexPreview.vue'
import type {
  DocumentEditorHandle,
  EditorAIContext,
  EditorSelectionDetail,
  EditorSnapshot,
  EditorToolbarCommand,
  EditorToolbarState,
} from '~/types/editor'
import { CONTEXT_MAX, headText, tailText } from '~/utils/editor'
import { buildLatexCommandEdit, detectLatexContext, stripLatex } from '~/utils/latex'
import { formatLatex, formatLatexWithMapping } from '~/utils/latexFormat'
import {
  classifyLatexCompletion,
  getLatexCommandCompletions,
  getLatexEnvironmentCompletions,
  getLatexReferenceCompletions,
} from '~/utils/latexCompletion'
import type { CitationStyle, Reference } from '~/types/reference'

const props = withDefaults(
  defineProps<{
    placeholder?: string
    ariaLabel?: string
    references?: Reference[]
    citationStyle?: CitationStyle
  }>(),
  {
    placeholder: '从第一句话开始，用 LaTeX 写作……',
    ariaLabel: '文档正文',
    references: () => [],
    citationStyle: 'gb7714',
  },
)

const emit = defineEmits<{
  (e: 'change'): void
  (e: 'selection-change', detail: EditorSelectionDetail): void
}>()

/* ------------------------------ Constants ------------------------------ */

const DEFAULT_TOOLBAR_STATE: EditorToolbarState = {
  bold: false,
  italic: false,
  code: false,
  math: false,
  block: 'paragraph',
  list: 'none',
  preview: true,
}

const latexHighlightStyle = HighlightStyle.define([
  { tag: tags.keyword, color: 'var(--cinnabar-ink)', fontWeight: '600' },
  { tag: tags.tagName, color: 'var(--cinnabar-ink)', fontWeight: '600' },
  { tag: tags.comment, color: 'var(--ink-4)', fontStyle: 'italic' },
  { tag: tags.atom, color: 'var(--gold-deep)' },
  { tag: tags.number, color: 'var(--gold-deep)' },
  { tag: tags.string, color: 'var(--gold-deep)' },
  { tag: tags.bracket, color: 'var(--ink-3)' },
  { tag: tags.variableName, color: 'var(--ink-2)' },
  { tag: tags.invalid, color: 'var(--danger)' },
])

const editorTheme = EditorView.theme({
  '&': {
    color: 'var(--ink)',
    backgroundColor: 'transparent',
    fontSize: '14.5px',
    height: '100%',
  },
  '.cm-scroller': {
    fontFamily: 'var(--font-mono)',
    lineHeight: '1.85',
    overflow: 'auto',
  },
  '.cm-content': {
    padding: '28px 26px 76px',
    caretColor: 'var(--cinnabar)',
    minHeight: '540px',
  },
  '.cm-line': {
    padding: '0 2px',
  },
  '.cm-gutters': {
    backgroundColor: 'transparent',
    border: 'none',
    color: 'var(--ink-5)',
    paddingLeft: '8px',
    fontSize: '12px',
    userSelect: 'none',
  },
  '.cm-activeLineGutter': {
    backgroundColor: 'transparent',
    color: 'var(--cinnabar-ink)',
  },
  '.cm-activeLine': {
    backgroundColor: 'rgba(185, 74, 47, 0.045)',
  },
  '&.cm-focused': {
    outline: 'none',
  },
  '&.cm-focused .cm-cursor': {
    borderLeftColor: 'var(--cinnabar)',
  },
  '.cm-selectionBackground, &.cm-focused .cm-selectionBackground, ::selection': {
    backgroundColor: 'rgba(185, 74, 47, 0.2)',
  },
  '.cm-placeholder': {
    color: 'var(--ink-4)',
    fontFamily: 'var(--font-serif)',
    fontSize: '16px',
    fontStyle: 'normal',
  },
  '.cm-matchingBracket': {
    backgroundColor: 'var(--cinnabar-wash)',
    outline: '1px solid var(--cinnabar-soft)',
  },
  '.cm-tooltip': {
    backgroundColor: 'var(--surface-raised)',
    border: '1px solid var(--line-strong)',
    borderRadius: '10px',
    boxShadow: 'var(--shadow-pop)',
    overflow: 'hidden',
    color: 'var(--ink)',
  },
  '.cm-tooltip.cm-tooltip-autocomplete > ul': {
    fontFamily: 'var(--font-mono)',
    fontSize: '12.5px',
    maxHeight: '264px',
    minWidth: '230px',
    padding: '4px',
  },
  '.cm-tooltip.cm-tooltip-autocomplete > ul > li': {
    display: 'flex',
    alignItems: 'baseline',
    justifyContent: 'space-between',
    gap: '14px',
    padding: '5px 9px',
    borderRadius: '6px',
    lineHeight: '1.5',
  },
  '.cm-tooltip.cm-tooltip-autocomplete > ul > li[aria-selected]': {
    backgroundColor: 'var(--cinnabar-soft)',
    color: 'var(--cinnabar-ink)',
  },
  '.cm-completionLabel': {
    fontFamily: 'var(--font-mono)',
    fontSize: '12.5px',
  },
  '.cm-completionMatchedText': {
    textDecoration: 'none',
    color: 'var(--cinnabar)',
    fontWeight: '700',
  },
  '.cm-completionDetail': {
    marginLeft: 'auto',
    fontFamily: 'var(--font-sans)',
    fontSize: '11px',
    fontStyle: 'normal',
    color: 'var(--ink-4)',
    whiteSpace: 'nowrap',
  },
  '.cm-tooltip.cm-tooltip-autocomplete > ul > li[aria-selected] .cm-completionDetail': {
    color: 'var(--ink-2)',
  },
})

/* ------------------------------ LaTeX completion ------------------------------ */

/**
 * Completion source for LaTeX: `\` (or `\prefix`) suggests commands/snippets,
 * `\begin{` / `\end{` suggests environment names (with a full block template
 * for `\begin{`). Math commands are boosted inside math mode. Completion is
 * disabled inside verbatim-style environments where markup is literal.
 */
function latexCompletionSource(context: CompletionContext): CompletionResult | null {
  const line = context.state.doc.lineAt(context.pos)
  const before = line.text.slice(0, context.pos - line.from)
  const target = classifyLatexCompletion(before)
  if (!target) return null

  const from = line.from + target.from

  if (target.kind === 'environment') {
    const options: Completion[] = getLatexEnvironmentCompletions(target.mode).map((entry) => ({
      label: entry.label,
      detail: entry.detail,
      type: 'class',
      ...(entry.template ? { apply: snippet(entry.template) } : {}),
    }))
    return { from, options, validFor: /^[a-zA-Z*]*$/ }
  }

  if (target.kind === 'citation') {
    const options: Completion[] = getLatexReferenceCompletions(props.references, target.prefix).map(
      (entry) => ({ label: entry.label, detail: entry.detail, type: 'variable' }),
    )
    if (options.length === 0) return null
    return { from, options }
  }

  const prefixSource = context.state.doc.sliceString(0, context.pos)
  const cursorCtx = detectLatexContext(prefixSource, prefixSource.length)
  if (cursorCtx.block === 'code') return null
  const inMath = cursorCtx.math
  const options: Completion[] = getLatexCommandCompletions(inMath).map((entry) => {
    const base = {
      label: entry.label,
      detail: entry.detail,
      type: 'function' as const,
      boost: entry.math === inMath ? 2 : 0,
    }
    return entry.template ? snippetCompletion(entry.template, base) : base
  })
  return { from, options, validFor: /^\\[a-zA-Z@]*$/ }
}

/* ------------------------------ State ------------------------------ */

const sourceEl = ref<HTMLElement | null>(null)
const toolbar = ref<EditorToolbarState>({ ...DEFAULT_TOOLBAR_STATE })
const canUndo = ref(false)
const canRedo = ref(false)
const previewOpen = ref(true)
const previewSource = ref('')

let view: EditorView | null = null
let extensions: Extension[] = []
let loading = false
let lastEmittedSelection = ''

/* ------------------------------ Derived UI state ------------------------------ */

function refreshDerived(state: EditorState): void {
  canUndo.value = undoDepth(state) > 0
  canRedo.value = redoDepth(state) > 0
  const sel = state.selection.main
  const prefix = state.doc.sliceString(0, sel.head)
  const ctx = detectLatexContext(prefix, prefix.length)
  toolbar.value = { ...ctx, preview: previewOpen.value }
}

function handleViewUpdate(update: ViewUpdate): void {
  if (update.docChanged) {
    previewSource.value = update.state.doc.toString()
    if (!loading) emit('change')
  }
  if (update.docChanged || update.selectionSet || update.transactions.length > 0) {
    refreshDerived(update.state)
  }
  if (!loading) {
    const sel = update.state.selection.main
    const selectedText = update.state.sliceDoc(sel.from, sel.to)
    if (selectedText !== lastEmittedSelection) {
      lastEmittedSelection = selectedText
      emit('selection-change', { selectedText, hasSelection: selectedText.length > 0 })
    }
  }
}

/* ------------------------------ Toolbar commands ------------------------------ */

/** Format the whole document, or the full lines covered by a selection. */
function formatSource(): void {
  const v = view
  if (!v) return
  const doc = v.state.doc
  const sel = v.state.selection.main

  if (!sel.empty) {
    const startLine = doc.lineAt(sel.from)
    let endLine = doc.lineAt(sel.to)
    // A selection ending exactly at the start of the next line does not include it.
    if (sel.to > sel.from && endLine.from === sel.to && endLine.number > startLine.number) {
      endLine = doc.lineAt(endLine.from - 1)
    }
    const from = startLine.from
    const to = endLine.to
    const segment = doc.sliceString(from, to)
    const formatted = formatLatex(segment)
    if (formatted === segment) {
      v.focus()
      return
    }
    v.dispatch({
      changes: { from, to, insert: formatted },
      selection: { anchor: from, head: from + formatted.length },
      scrollIntoView: true,
      userEvent: 'input',
    })
    v.focus()
    return
  }

  const before = doc.toString()
  const { text, mapPosition } = formatLatexWithMapping(before)
  if (text === before) {
    v.focus()
    return
  }
  const anchor = mapPosition(sel.anchor)
  const head = mapPosition(sel.head)
  v.dispatch({
    changes: { from: 0, to: doc.length, insert: text },
    selection: { anchor, head },
    scrollIntoView: true,
    userEvent: 'input',
  })
  v.focus()
}

function runCommand(command: EditorToolbarCommand): void {
  const v = view
  if (!v) return

  if (command === 'toggle-preview') {
    previewOpen.value = !previewOpen.value
    toolbar.value = { ...toolbar.value, preview: previewOpen.value }
    return
  }
  if (command === 'undo') {
    undo(v)
    return
  }
  if (command === 'redo') {
    redo(v)
    return
  }
  if (command === 'format') {
    formatSource()
    return
  }

  const { from, to } = v.state.selection.main
  const edit = buildLatexCommandEdit(v.state.doc.toString(), from, to, command)
  const anchor = edit.selection?.anchor ?? edit.from + edit.insert.length
  const head = edit.selection?.head ?? anchor
  v.dispatch({
    changes: { from: edit.from, to: edit.to, insert: edit.insert },
    selection: { anchor, head },
    scrollIntoView: true,
    userEvent: 'input',
  })
  v.focus()
}

/* ------------------------------ DeepWrite API ------------------------------ */

function getSnapshot(): EditorSnapshot {
  const v = view
  if (!v) return { latex: '', plainText: '' }
  const latex = v.state.doc.toString()
  return { latex, plainText: stripLatex(latex) }
}

function focus(): void {
  view?.focus()
}

function currentSelection(): { from: number; to: number } {
  const v = view
  if (!v) return { from: 0, to: 0 }
  const sel = v.state.selection.main
  return { from: Math.min(sel.from, sel.to), to: Math.max(sel.from, sel.to) }
}

function getAIContext(): EditorAIContext {
  const v = view
  if (!v) return { selectedText: '', contextBefore: '', contextAfter: '' }
  const { from, to } = currentSelection()
  const doc = v.state.doc
  const before = doc.sliceString(0, from)
  const selectedText = doc.sliceString(from, to)
  const after = doc.sliceString(to, Math.min(doc.length, to + CONTEXT_MAX))
  return {
    selectedText,
    contextBefore: tailText(before),
    contextAfter: headText(after),
  }
}

function insertText(text: string, mode: 'replace' | 'cursor'): void {
  const v = view
  if (!v) return
  const clean = text.replace(/\r\n?/g, '\n').replace(/\u00a0/g, ' ').trim()
  if (!clean) return
  const sel = v.state.selection.main
  const from = mode === 'replace' ? sel.from : sel.to
  const to = sel.to
  v.dispatch({
    changes: { from, to, insert: clean },
    selection: { anchor: from + clean.length },
    scrollIntoView: true,
    userEvent: 'input',
  })
}

function replaceSelection(text: string): void {
  insertText(text, 'replace')
}

function insertAtSelection(text: string): void {
  insertText(text, 'cursor')
}

/** Insert after the current selection/cursor (same target as insertAtSelection, named for clarity). */
function insertAfterSelection(text: string): void {
  insertText(text, 'cursor')
}

function insertCitation(index: number): void {
  const v = view
  if (!v) return
  const marker = `[${Math.max(1, Math.round(index))}]`
  const sel = v.state.selection.main
  const at = sel.to
  v.dispatch({
    changes: { from: at, to: at, insert: marker },
    selection: { anchor: at + marker.length },
    scrollIntoView: true,
    userEvent: 'input',
  })
}

function setContent(content: { contentTex?: string; contentMd?: string }): void {
  const v = view
  if (!v) return
  const tex = content.contentTex && content.contentTex.length > 0 ? content.contentTex : content.contentMd || ''
  loading = true
  try {
    v.setState(EditorState.create({ doc: tex, extensions }))
  } finally {
    loading = false
  }
  previewSource.value = tex
  refreshDerived(v.state)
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

function shortcut(key: string, command: EditorToolbarCommand) {
  return {
    key,
    preventDefault: true,
    run: () => {
      runCommand(command)
      return true
    },
  }
}

onMounted(() => {
  const root = sourceEl.value
  if (!root) return
  extensions = [
    lineNumbers(),
    highlightActiveLineGutter(),
    highlightSpecialChars(),
    history(),
    drawSelection(),
    dropCursor(),
    highlightActiveLine(),
    bracketMatching(),
    closeBrackets(),
    autocompletion({
      override: [latexCompletionSource],
      icons: false,
      maxRenderedOptions: 90,
      activateOnTyping: true,
    }),
    EditorState.tabSize.of(2),
    EditorView.lineWrapping,
    StreamLanguage.define(stex),
    syntaxHighlighting(latexHighlightStyle),
    keymap.of([
      ...closeBracketsKeymap,
      ...defaultKeymap,
      ...historyKeymap,
      shortcut('Mod-b', 'bold'),
      shortcut('Mod-i', 'italic'),
      shortcut('Mod-e', 'code'),
      shortcut('Mod-/', 'math-inline'),
      shortcut('Mod-Shift-m', 'math-block'),
      shortcut('Shift-Alt-f', 'format'),
    ]),
    cmPlaceholder(props.placeholder),
    EditorView.contentAttributes.of({
      class: 'editor-content',
      role: 'textbox',
      'aria-label': props.ariaLabel,
      'aria-multiline': 'true',
      spellcheck: 'false',
    }),
    EditorView.updateListener.of(handleViewUpdate),
    editorTheme,
  ]
  view = new EditorView({
    state: EditorState.create({ doc: '', extensions }),
    parent: root,
  })
  refreshDerived(view.state)
})

onBeforeUnmount(() => {
  view?.destroy()
  view = null
  extensions = []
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
    <div class="editor-workbench" :class="{ 'is-preview-open': previewOpen }">
      <div class="editor-pane">
        <div ref="sourceEl" class="editor-source" />
      </div>
      <aside v-if="previewOpen" class="editor-preview" aria-label="实时预览">
        <div class="editor-preview__head">
          <span>实时预览</span>
          <span class="editor-preview__hint">LaTeX · KaTeX</span>
        </div>
        <LatexPreview
          :source="previewSource"
          :references="references"
          :citation-style="citationStyle"
        />
      </aside>
    </div>
  </div>
</template>

<style scoped>
.doc-editor {
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.editor-workbench {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-height: 0;
}

.editor-workbench.is-preview-open {
  grid-template-columns: minmax(0, 1.05fr) minmax(0, 0.95fr);
}

.editor-pane {
  min-width: 0;
  min-height: 540px;
}

.editor-workbench.is-preview-open .editor-pane {
  border-right: 1px solid var(--line);
}

.editor-source {
  height: 100%;
  min-height: 540px;
}

.editor-source :deep(.cm-editor) {
  height: 100%;
  background: transparent;
}

.editor-source :deep(.cm-content) {
  font-family: var(--font-mono);
  font-size: 14px;
  line-height: 1.85;
  letter-spacing: 0;
  padding: 28px 24px 76px 18px;
  min-height: 540px;
  caret-color: var(--cinnabar);
}

.editor-source :deep(.cm-line) {
  padding: 0 4px;
}

.editor-source :deep(.cm-scroller) {
  font-family: var(--font-mono);
}

.editor-source :deep(.cm-gutters) {
  background: transparent;
  border: none;
  color: var(--ink-5);
  padding-left: 10px;
  font-family: var(--font-sans);
  font-size: 11.5px;
  user-select: none;
}

.editor-source :deep(.cm-activeLineGutter) {
  background: transparent;
  color: var(--cinnabar-ink);
}

.editor-source :deep(.cm-activeLine) {
  background: rgba(185, 74, 47, 0.04);
}

.editor-source :deep(.cm-editor.cm-focused) {
  outline: none;
}

.editor-source :deep(.cm-placeholder) {
  color: var(--ink-4);
  font-family: var(--font-serif);
  font-size: 16px;
  line-height: 1.9;
  letter-spacing: 0.012em;
}

.editor-preview {
  min-width: 0;
  align-self: start;
  position: sticky;
  top: calc(var(--topbar-h) + 49px);
  max-height: calc(100vh - var(--topbar-h) - 72px);
  overflow-y: auto;
  border-radius: 0 16px 0 0;
  background: linear-gradient(180deg, rgba(255, 253, 249, 0.6) 0%, rgba(251, 249, 244, 0.3) 100%);
}

.editor-preview__head {
  position: sticky;
  top: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 30px 10px;
  border-bottom: 1px solid var(--line-soft);
  background: rgba(253, 251, 247, 0.92);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
  font-family: var(--font-sans);
  font-size: 11.5px;
  font-weight: 650;
  letter-spacing: 0.08em;
  color: var(--ink-3);
}

.editor-preview__hint {
  font-weight: 500;
  color: var(--ink-4);
  letter-spacing: 0.02em;
}

@media (max-width: 1100px) {
  .editor-workbench.is-preview-open {
    grid-template-columns: minmax(0, 1fr);
  }

  .editor-workbench.is-preview-open .editor-pane {
    border-right: none;
    border-bottom: 1px solid var(--line);
  }

  .editor-preview {
    position: static;
    max-height: 420px;
    border-radius: 0;
  }

  .editor-preview__head {
    padding: 10px 22px 9px;
  }
}

@media (max-width: 768px) {
  .editor-pane,
  .editor-source,
  .editor-source :deep(.cm-content) {
    min-height: 420px;
  }

  .editor-source :deep(.cm-content) {
    font-size: 13px;
    padding: 22px 16px 60px 10px;
  }

  .editor-preview__head {
    padding: 9px 16px 8px;
  }
}
</style>
