/**
 * Feature types for the knowledge base + research assistant surfaces.
 * Shared API entities (KnowledgeBase, Source, RetrievedChunk, Citation, Message,
 * ConversationDetail, …) live in ~/types/api; only feature-local shapes are defined here.
 */
import type { Citation, Id, KnowledgeBase, RetrievedChunk, Source } from '~/types/api'

/* ------------------------------ Knowledge bases ------------------------------ */

export interface KnowledgeBaseList {
  items: KnowledgeBase[]
  total: number
}

export interface KnowledgeBaseDetail extends KnowledgeBase {
  sources: Source[]
}

/* ------------------------------ Retrieval ------------------------------ */

export interface RetrieveResult {
  chunks: RetrievedChunk[]
  latency_ms: number
  cache_hit: boolean
}

/* ------------------------------ Conversations & chat ------------------------------ */

/** Row shape used by GET /conversations (message_count is optional on the wire). */
export interface ConversationSummary {
  id: Id
  title: string
  message_count: number
  created_at: string
  updated_at: string
}

export interface ConversationList {
  items: ConversationSummary[]
  total: number
}

export interface ChatUsage {
  prompt_tokens?: number
  completion_tokens?: number
  total_tokens?: number
  cost_micros?: number
}

/** `meta` frame of POST /ai/chat. */
export interface ChatMeta {
  run_id?: Id
  conversation_id?: Id | null
  user_message_id?: Id
  assistant_message_id?: Id
  provider?: string
  model?: string
  demo_mode?: boolean
  citations?: Citation[]
  search_used?: boolean
  warnings?: string[]
}

/** `done` frame of POST /ai/chat. */
export interface ChatDone {
  run_id?: Id
  conversation_id?: Id
  assistant_message_id?: Id
  usage?: ChatUsage
  latency_ms?: number
  citations?: Citation[]
}

/** `error` frame of POST /ai/chat. */
export interface ChatErrorFrame {
  error?: {
    code?: string
    message?: string
  }
}

/** Client-side description of a failure that happened before streaming began. */
export interface ChatSendError {
  code?: string
  message: string
  actionHref?: string
  actionLabel?: string
}

/**
 * Row rendered in the chat thread. Streamed messages exist locally before the
 * server has assigned ids, so `key` is stable for the lifetime of the row.
 */
export interface ChatMessageView {
  key: string
  id: Id | null
  role: 'user' | 'assistant'
  content: string
  citations: Citation[]
  createdAt?: string
  /** Assistant placeholder waiting for the first token. */
  pending?: boolean
  /** Tokens are still arriving. */
  streaming?: boolean
  /** The user pressed "停止生成". */
  stopped?: boolean
  /** In-stream / transport failure shown inline on this message. */
  error?: string | null
  errorCode?: string | null
  /** Original user text, so a failed exchange can be retried. */
  retryText?: string | null
  demoMode?: boolean
  provider?: string | null
  model?: string | null
  searchUsed?: boolean
  usage?: ChatUsage | null
  latencyMs?: number | null
  warnings?: string[]
}
