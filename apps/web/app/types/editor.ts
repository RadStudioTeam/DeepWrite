/**
 * DeepWrite editor feature types — the Lexical wrapper's public handle, the
 * `/ai/compose` SSE contract and editor-only payloads. Shared document/version/
 * citation shapes live in `~/types/api` (the single source of truth).
 */
import type { Citation, Id } from '~/types/api'

/* ------------------------------ Documents ------------------------------ */

/** Body accepted by `PATCH /documents/:id`; omitted fields stay unchanged. */
export interface DocumentPatch {
  title?: string
  content_md?: string
  content_json?: unknown
  version_label?: string
}

export type ExportFormat = 'md' | 'txt'

/* ------------------------------ Editor wrapper ------------------------------ */

export interface EditorSnapshot {
  /** Canonical Markdown produced from the current Lexical state. */
  markdown: string
  /** Lexical serialized state (`SerializedEditorState`), sent as `content_json`. */
  json: unknown
  /** Plain text of the document, used for AI context and word counting. */
  plainText: string
}

export interface EditorAIContext {
  /** Currently selected text ('' when the selection is collapsed). */
  selectedText: string
  /** Up to ~8000 characters before the selection / cursor. */
  contextBefore: string
  /** Up to ~8000 characters after the selection / cursor. */
  contextAfter: string
}

export interface EditorSelectionDetail {
  selectedText: string
  hasSelection: boolean
}

/* ------------------------------ Toolbar ------------------------------ */

export type EditorBlockKind = 'paragraph' | 'h1' | 'h2' | 'h3' | 'quote' | 'code'
export type EditorListKind = 'none' | 'bullet' | 'ordered'

export interface EditorToolbarState {
  bold: boolean
  italic: boolean
  code: boolean
  block: EditorBlockKind
  list: EditorListKind
}

export type EditorToolbarCommand =
  | 'undo'
  | 'redo'
  | 'paragraph'
  | 'h1'
  | 'h2'
  | 'h3'
  | 'quote'
  | 'code-block'
  | 'bold'
  | 'italic'
  | 'code'
  | 'bullet'
  | 'ordered'

/**
 * The only editor surface the page and copilot are allowed to touch.
 * Lexical-specific code lives behind this handle in `components/editor`.
 */
export interface DocumentEditorHandle {
  getSnapshot(): EditorSnapshot
  focus(): void
  getAIContext(): EditorAIContext
  replaceSelection(text: string): void
  insertAtSelection(text: string): void
  insertAfterSelection(text: string): void
  insertCitation(index: number): void
  /** Replace the editor content (initial load, version restore, conflict reload). */
  setContent(content: { contentJson?: unknown; contentMd?: string }): void
}

/* ------------------------------ AI compose ------------------------------ */

export type ComposeAction = 'continue' | 'rewrite' | 'polish' | 'outline' | 'custom'

export interface ComposeActionOption {
  value: ComposeAction
  label: string
  hint: string
  requiresSelection: boolean
  /** Default max_tokens from docs/API.md. */
  maxTokens: number
  /** Label of the primary accept button once a draft is ready. */
  acceptLabel: string
}

export interface ComposeRequest {
  action: ComposeAction
  instruction?: string
  text?: string
  context_before?: string
  context_after?: string
  document_id?: Id | null
  kb_ids?: Id[]
  use_search?: boolean
  max_tokens?: number
}

export interface ComposeUsage {
  prompt_tokens?: number
  completion_tokens?: number
  total_tokens?: number
  cost_micros?: number
}

export interface ComposeMetaPayload {
  run_id?: string
  provider?: string
  model?: string
  demo_mode?: boolean
  citations?: Citation[]
  warnings?: string[] | null
  conversation_id?: string | null
}

export interface ComposeDeltaPayload {
  text?: string
}

export interface ComposeDonePayload {
  run_id?: string
  usage?: ComposeUsage
  latency_ms?: number
  citations?: Citation[]
}

export interface ComposeErrorPayload {
  error?: {
    code?: string
    message?: string
  }
}

/** Normalized failure shown inline in the copilot panel. */
export interface ComposeErrorInfo {
  code: string
  status: number
  message: string
  hint: string
  retryable: boolean
}

/* ------------------------------ Knowledge bases ------------------------------ */

/** Minimal KB shape needed by the copilot source picker. */
export interface KnowledgeBaseOption {
  id: Id
  name: string
  description?: string | null
  source_count?: number
  chunk_count?: number
}
