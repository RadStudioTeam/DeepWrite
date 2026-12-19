/**
 * DeepWrite API contract types (v1) — mirrored from docs/API.md.
 * IDs are opaque strings from the API, but some environments may emit numbers,
 * so `Id` keeps comparisons and query params forgiving.
 */
export type Id = string | number

export type SpaceKind = 'personal' | 'team'
export type SpaceRole = 'owner' | 'admin' | 'member'

export interface User {
  id: Id
  email: string
  name: string
  created_at: string
}

export interface Space {
  id: Id
  name: string
  kind: SpaceKind
  role: SpaceRole
  plan: string
  created_at: string
}

export interface AuthPayload {
  user: User
  spaces: Space[]
  active_space_id: Id
}

export interface Meta {
  name: string
  version: string
  environment?: string
  demo_mode: boolean
  providers: { llm: string; embed: string; search?: string }
  features?: {
    streaming?: boolean
    rag?: boolean
    web_search?: boolean
    workflows?: boolean
  }
  limits?: {
    monthly_tokens?: number
    documents?: number
    knowledge_bases?: number
    sources_per_kb?: number
    upload_bytes?: number
    concurrent_generations?: number
    [key: string]: unknown
  }
}

export interface OtpRequestResult {
  message: string
  dev_code?: string
}

export interface Member {
  user_id: Id
  email: string
  name: string
  role: SpaceRole
  created_at: string
}

export interface MembersResult {
  items: Member[]
  total: number
  limit?: number
  offset?: number
}

export interface PlanInfo {
  name: string
  monthly_tokens: number
  used_tokens: number
  remaining_tokens?: number
  [key: string]: unknown
}

export interface DocumentSummary {
  id: Id
  title: string
  excerpt?: string | null
  word_count: number
  version?: number
  created_by?: Id
  created_at?: string
  updated_at: string
}

export type RunKind = 'compose' | 'chat' | 'embedding' | 'ingest' | string
export type RunStatus = 'running' | 'succeeded' | 'failed' | 'cancelled' | string

export interface RunSummary {
  id: Id
  kind: RunKind
  status: RunStatus
  provider: string
  model: string
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  cost_micros: number
  latency_ms: number
  error?: string | null
  created_at: string
}

export interface RunDetail extends RunSummary {
  trace_id?: string
  space_id?: Id
  user_id?: Id
  input_snapshot?: unknown
  output_snapshot?: unknown
  trace?: RunTraceSpan[] | null
  finished_at?: string | null
}

export interface RunTraceSpan {
  name?: string
  span?: string
  duration_ms?: number
  started_at?: string
  attributes?: Record<string, unknown>
  [key: string]: unknown
}

export interface ProviderInfo {
  llm: string
  embed: string
  search?: string
  demo_mode: boolean
}

export interface UsageDailyPoint {
  date: string
  tokens?: number
  total_tokens?: number
  prompt_tokens?: number
  completion_tokens?: number
  cost_micros: number
  runs: number
}

export interface OverviewStats {
  documents: number
  knowledge_bases: number
  month_tokens: number
  month_cost_micros: number
}

export interface Overview {
  stats: OverviewStats
  plan: PlanInfo
  recent_documents: DocumentSummary[]
  recent_runs: RunSummary[]
  usage_daily: UsageDailyPoint[]
  provider: ProviderInfo
}

export interface UsageSummary {
  from: string
  to: string
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  cost_micros: number
  runs: number
  plan: PlanInfo
  daily: UsageDailyPoint[]
}

export interface RunListResult {
  items: RunSummary[]
  total: number
  limit: number
  offset: number
}

export interface AuditLog {
  id: Id
  space_id?: Id
  user_id?: Id
  user_email?: string | null
  action: string
  resource_type?: string | null
  resource_id?: string | null
  metadata?: Record<string, unknown> | null
  ip?: string | null
  created_at: string
}

export interface AuditLogListResult {
  items: AuditLog[]
  total: number
  limit: number
  offset: number
}

/** Generic list envelope `data` after unwrapping. */
export interface ListResult<T> {
  items: T[]
  total: number
  limit?: number
  offset?: number
}

export interface ApiErrorBody {
  code: string
  message: string
  details?: Record<string, unknown>
  request_id?: string
}

/* ---------- Documents (used by the editor feature module) ---------- */

export interface Document {
  id: Id
  space_id: Id
  title: string
  /** Legacy Markdown body (empty for LaTeX-native documents). */
  content_md: string
  /** Canonical LaTeX source; derived for legacy Markdown documents on read. */
  content_tex?: string
  content_json?: unknown | null
  word_count: number
  version: number
  created_by?: Id
  updated_by?: Id
  created_at: string
  updated_at: string
}

export interface DocumentVersionSummary {
  document_id: Id
  version: number
  title: string
  label?: string | null
  word_count: number
  created_by?: Id
  created_at: string
}

export interface DocumentVersion extends DocumentVersionSummary {
  content_md: string
  content_tex?: string
  content_json?: unknown | null
}

/* ---------- Knowledge bases & RAG ---------- */

export type SourceType = 'file' | 'url' | 'note'
export type SourceStatus = 'pending' | 'processing' | 'ready' | 'failed'

export interface KnowledgeBase {
  id: Id
  space_id: Id
  name: string
  description?: string | null
  source_count: number
  chunk_count: number
  created_by?: Id
  created_at: string
  updated_at: string
}

export interface Source {
  id: Id
  kb_id: Id
  space_id: Id
  type: SourceType | string
  title: string
  uri?: string | null
  status: SourceStatus | string
  error?: string | null
  mime_type?: string | null
  size_bytes?: number | null
  chunk_count: number
  created_at: string
  updated_at: string
}

export interface RetrievedChunk {
  chunk_id: Id
  source_id: Id
  source_title: string
  ordinal: number
  content: string
  score: number
  url?: string | null
}

export interface Citation {
  index: number
  source_id?: Id | null
  source_title: string
  chunk_id?: Id | null
  url?: string | null
  excerpt?: string | null
}

/* ---------- Research conversations ---------- */

export type MessageRole = 'user' | 'assistant' | 'system'

export interface Message {
  id: Id
  conversation_id: Id
  role: MessageRole | string
  content: string
  citations?: Citation[] | null
  run_id?: Id | null
  created_at: string
}

export interface Conversation {
  id: Id
  space_id?: Id
  title: string
  message_count?: number
  created_at: string
  updated_at: string
}

export interface ConversationDetail extends Conversation {
  messages: Message[]
}

/* ---------- Event payloads for cross-component coordination ---------- */

export interface SpaceChangedDetail {
  spaceId: Id
  space: Space
}

export interface DeepWriteEvents {
  'deepwrite:space-changed': SpaceChangedDetail
  'deepwrite:auth-changed': AuthPayload | null
  'deepwrite:open-create-doc': undefined
  'deepwrite:open-create-kb': undefined
}
