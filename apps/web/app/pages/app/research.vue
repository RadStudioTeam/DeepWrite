<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  AlertTriangle,
  BookOpen,
  Globe,
  Info,
  ListTree,
  Pencil,
  Plus,
  Trash2,
  X,
} from 'lucide-vue-next'
import type { ConversationDetail, KnowledgeBase, Message } from '~/types/api'
import type {
  ChatDone,
  ChatErrorFrame,
  ChatMessageView,
  ChatMeta,
  ChatSendError,
  ConversationList,
  ConversationSummary,
  KnowledgeBaseList,
} from '~/types/research'
import {
  CONVERSATION_PAGE_SIZE,
  chatErrorText,
  conversationTitleFromMessage,
  describeActionError,
  describeChatSendError,
  makeLocalKey,
  safeHttpUrl,
  sortConversations,
} from '~/utils/research'
import { streamSSE } from '~/utils/sse'
import type { SSEEvent } from '~/utils/sse'
import { isApiError } from '~/utils/http'
import ResearchComposer from '~/components/research/ResearchComposer.vue'
import ResearchConversationSidebar from '~/components/research/ResearchConversationSidebar.vue'
import ResearchKbPicker from '~/components/research/ResearchKbPicker.vue'
import ResearchRenameModal from '~/components/research/ResearchRenameModal.vue'
import ResearchThread from '~/components/research/ResearchThread.vue'
import ConfirmDialog from '~/components/ui/ConfirmDialog.vue'

useHead({ title: '研究助手' })

const api = useApi()
const toast = useToast()
const route = useRoute()
const router = useRouter()
const auth = useAuth()
const runtime = useRuntimeMeta()

/* ------------------------------ State ------------------------------ */

const conversations = ref<ConversationSummary[]>([])
const conversationsLoading = ref(true)
const conversationsError = ref('')
const activeConversationId = ref<string | null>(null)
const activeDetailTitle = ref('')
const loadedConversationId = ref<string | null>(null)

const knowledgeBases = ref<KnowledgeBase[]>([])
const kbLoading = ref(false)
const kbError = ref('')
const selectedKbIds = ref<string[]>([])

const messages = ref<ChatMessageView[]>([])
const threadLoading = ref(false)
const threadError = ref('')
const streaming = ref(false)
const streamingKey = ref<string | null>(null)
const pendingHint = ref('正在组织回答…')
const input = ref('')
const sendError = ref<ChatSendError | null>(null)
const useSearch = ref(false)
const convDrawerOpen = ref(false)

const renameOpen = ref(false)
const renameTarget = ref<ConversationSummary | null>(null)
const deleteTarget = ref<ConversationSummary | null>(null)
const deleting = ref(false)
const deleteError = ref('')

const threadRef = ref<InstanceType<typeof ResearchThread> | null>(null)
const composerRef = ref<InstanceType<typeof ResearchComposer> | null>(null)

/* ------------------------------ Bookkeeping ------------------------------ */

interface StreamInfo {
  seq: number
  text: string
  userKey: string
  assistantKey: string
  conversationId: string | null
  gotMeta: boolean
}

let streamInfo: StreamInfo | null = null
let activeController: AbortController | null = null
let requestSeq = 0
let openSeq = 0
let listSeq = 0
let kbSeq = 0
let mounted = false
let disposed = false

/* ------------------------------ Derived state ------------------------------ */

const activeConversation = computed<ConversationSummary | null>(() => {
  if (activeConversationId.value == null) return null
  return conversations.value.find((item) => String(item.id) === String(activeConversationId.value)) ?? null
})

const activeTitle = computed(() => {
  if (activeConversationId.value == null) return '新对话'
  if (activeConversation.value?.title) return activeConversation.value.title
  return activeDetailTitle.value || '未命名对话'
})

const activeRenameTarget = computed<ConversationSummary | null>(() => {
  if (activeConversationId.value == null) return null
  if (activeConversation.value) return activeConversation.value
  if (!activeDetailTitle.value) return null
  const now = new Date().toISOString()
  return {
    id: activeConversationId.value,
    title: activeDetailTitle.value,
    message_count: messages.value.length,
    created_at: now,
    updated_at: now,
  }
})

const selectedKbs = computed(() => {
  const chosen = new Set(selectedKbIds.value)
  return knowledgeBases.value.filter((kb) => chosen.has(String(kb.id)))
})

const searchAvailable = computed(() => runtime.meta?.features?.web_search !== false)
const searchTitle = computed(() => {
  if (!searchAvailable.value) return '当前环境未启用联网检索'
  return useSearch.value ? '联网检索已开启，点击关闭' : '开启联网检索：检索公开网页并标注来源'
})
const composerDisabled = computed(() => Boolean(threadError.value) || threadLoading.value)
const deleteDescription = computed(() => {
  const target = deleteTarget.value
  if (!target) return ''
  return `删除「${target.title || '未命名对话'}」后，这个对话中的全部消息与引用都会被移除，且无法恢复。`
})

/* ------------------------------ Helpers ------------------------------ */

function parseJson<T>(raw: string): T | null {
  try {
    return JSON.parse(raw) as T
  } catch {
    return null
  }
}

function findMessage(key: string): ChatMessageView | undefined {
  return messages.value.find((message) => message.key === key)
}

function readQueryConversationId(): string {
  const raw = route.query.c
  const value = Array.isArray(raw) ? raw[0] : raw
  return value ? String(value) : ''
}

function setConversationQuery(id: string | null): void {
  if (disposed) return
  const current = readQueryConversationId()
  if ((id == null && !current) || (id != null && current === String(id))) return
  const query = { ...route.query }
  if (id == null) delete query.c
  else query.c = String(id)
  void router.replace({ path: route.path, query })
}

function focusComposer(): void {
  void nextTick(() => composerRef.value?.focus())
}

function upsertConversation(summary: ConversationSummary): void {
  const index = conversations.value.findIndex((item) => String(item.id) === String(summary.id))
  if (index >= 0) {
    const current = conversations.value[index]!
    conversations.value.splice(index, 1, { ...current, ...summary })
  } else {
    conversations.value.unshift(summary)
  }
  conversations.value = sortConversations(conversations.value)
}

function toMessageView(message: Message): ChatMessageView {
  const citations = Array.isArray(message.citations) ? message.citations : []
  const isAssistant = message.role === 'assistant'
  return {
    key: `m-${message.id}`,
    id: message.id,
    role: isAssistant ? 'assistant' : 'user',
    content: message.content || '',
    citations,
    createdAt: message.created_at,
    searchUsed: isAssistant && citations.some((citation) => Boolean(safeHttpUrl(citation.url))),
    pending: false,
    streaming: false,
  }
}

function applyDetail(detail: ConversationDetail): void {
  const incoming = Array.isArray(detail.messages) ? detail.messages : []
  // Carry stream-only metadata (usage, latency, provider, demo flag) from the local rows into
  // the canonical history so the answer footer does not lose it when a reconcile lands.
  const previous = new Map<string, ChatMessageView>()
  for (const row of messages.value) {
    if (row.id != null) previous.set(String(row.id), row)
  }
  messages.value = incoming.map((message) => {
    const view = toMessageView(message)
    const prior = previous.get(String(message.id))
    if (view.role === 'assistant' && prior && prior.role === 'assistant') {
      if (prior.usage) view.usage = prior.usage
      if (prior.latencyMs != null) view.latencyMs = prior.latencyMs
      if (prior.provider) view.provider = prior.provider
      if (prior.model) view.model = prior.model
      if (prior.demoMode != null) view.demoMode = prior.demoMode
      if (prior.searchUsed) view.searchUsed = true
      if (prior.warnings && prior.warnings.length > 0) view.warnings = prior.warnings
    }
    return view
  })
  threadError.value = ''
  const now = new Date().toISOString()
  const title = detail.title || '未命名对话'
  activeDetailTitle.value = title
  upsertConversation({
    id: detail.id,
    title,
    message_count: detail.message_count ?? incoming.length,
    created_at: detail.created_at || now,
    updated_at: detail.updated_at || now,
  })
}

/* ------------------------------ Loaders ------------------------------ */

async function loadConversations(silent = false): Promise<void> {
  const seq = ++listSeq
  if (!silent) {
    conversationsLoading.value = true
    conversationsError.value = ''
  }
  try {
    const data = await api.get<ConversationList>('/conversations', {
      query: { limit: CONVERSATION_PAGE_SIZE },
      silent: true,
    })
    if (seq !== listSeq || disposed) return
    const items = Array.isArray(data?.items) ? data.items : []
    conversations.value = sortConversations(
      items.map((item) => ({
        ...item,
        title: item.title || '未命名对话',
        message_count: item.message_count ?? 0,
      })),
    )
    conversationsError.value = ''
  } catch (error) {
    if (seq !== listSeq || disposed) return
    if (!silent) conversationsError.value = describeActionError(error, '对话列表加载失败，请稍后重试。')
  } finally {
    if (seq === listSeq) conversationsLoading.value = false
  }
}

async function loadKnowledgeBases(silent = false): Promise<void> {
  const seq = ++kbSeq
  if (silent) kbLoading.value = true
  else kbLoading.value = knowledgeBases.value.length === 0
  kbError.value = ''
  try {
    const data = await api.get<KnowledgeBaseList>('/knowledge-bases', { silent: true })
    if (seq !== kbSeq || disposed) return
    knowledgeBases.value = Array.isArray(data?.items) ? data.items : []
    const available = new Set(knowledgeBases.value.map((kb) => String(kb.id)))
    selectedKbIds.value = selectedKbIds.value.filter((id) => available.has(id))
    kbError.value = ''
  } catch (error) {
    if (seq !== kbSeq || disposed) return
    kbError.value = describeActionError(error, '知识库列表加载失败，请稍后重试。')
  } finally {
    if (seq === kbSeq) kbLoading.value = false
  }
}

function retryConversations(): void {
  void loadConversations()
}

function retryKnowledgeBases(): void {
  void loadKnowledgeBases()
}

function refreshKnowledgeBases(): void {
  void loadKnowledgeBases(true)
}

/* ------------------------------ Conversation actions ------------------------------ */

function resetToNewChat(options: { syncQuery?: boolean } = {}): void {
  const { syncQuery = true } = options
  if (streaming.value) stopStreaming({ silent: true })
  openSeq += 1
  activeConversationId.value = null
  activeDetailTitle.value = ''
  loadedConversationId.value = null
  messages.value = []
  threadLoading.value = false
  threadError.value = ''
  sendError.value = null
  streamInfo = null
  convDrawerOpen.value = false
  if (syncQuery) setConversationQuery(null)
}

function startNewChat(): void {
  if (activeConversationId.value == null && messages.value.length === 0 && !streaming.value) {
    convDrawerOpen.value = false
    if (!threadError.value) focusComposer()
    return
  }
  resetToNewChat()
  convDrawerOpen.value = false
  focusComposer()
}

async function openConversation(id: string, options: { force?: boolean } = {}): Promise<void> {
  if (!id || disposed) return
  if (!options.force && loadedConversationId.value === id && String(activeConversationId.value ?? '') === id) {
    convDrawerOpen.value = false
    return
  }
  if (streaming.value) stopStreaming({ silent: true })
  const token = ++openSeq
  activeConversationId.value = id
  activeDetailTitle.value = ''
  loadedConversationId.value = null
  setConversationQuery(id)
  convDrawerOpen.value = false
  messages.value = []
  threadError.value = ''
  threadLoading.value = true
  sendError.value = null
  try {
    const detail = await api.get<ConversationDetail>(`/conversations/${encodeURIComponent(id)}`, { silent: true })
    if (token !== openSeq || disposed) return
    applyDetail(detail)
    loadedConversationId.value = String(detail.id ?? id)
  } catch (error) {
    if (token !== openSeq || disposed) return
    const missing = isApiError(error) && error.status === 404
    if (missing) {
      conversations.value = conversations.value.filter((item) => String(item.id) !== id)
      if (String(activeConversationId.value ?? '') === id) {
        activeConversationId.value = null
        activeDetailTitle.value = ''
        setConversationQuery(null)
      }
      messages.value = []
      threadError.value = ''
      toast.error('对话不存在或已被删除', '已回到新对话，可以重新开始提问。')
    } else {
      threadError.value = describeActionError(error, '对话加载失败，请稍后重试。')
    }
  } finally {
    if (token === openSeq) threadLoading.value = false
  }
}

function selectConversation(conversation: ConversationSummary): void {
  convDrawerOpen.value = false
  const id = String(conversation.id)
  if (String(activeConversationId.value ?? '') === id && loadedConversationId.value === id) {
    threadRef.value?.scrollToBottom()
    return
  }
  void openConversation(id)
}

function retryOpenConversation(): void {
  if (activeConversationId.value == null) return
  void openConversation(String(activeConversationId.value), { force: true })
}

function openRename(conversation: ConversationSummary): void {
  renameTarget.value = conversation
  renameOpen.value = true
}

function openRenameActive(): void {
  const target = activeRenameTarget.value
  if (!target) return
  openRename(target)
}

function handleRenamed(updated: ConversationSummary): void {
  const index = conversations.value.findIndex((item) => String(item.id) === String(updated.id))
  if (index >= 0) {
    const current = conversations.value[index]!
    conversations.value.splice(index, 1, {
      ...current,
      ...updated,
      id: current.id,
      title: updated.title || current.title,
    })
  } else {
    conversations.value = sortConversations([updated, ...conversations.value])
  }
  if (String(activeConversationId.value ?? '') === String(updated.id)) activeDetailTitle.value = updated.title
  renameTarget.value = null
}

function askDelete(conversation: ConversationSummary): void {
  deleteError.value = ''
  deleteTarget.value = conversation
}

function askDeleteActive(): void {
  if (activeConversationId.value == null) return
  const target = activeConversation.value ?? {
    id: activeConversationId.value,
    title: activeTitle.value,
    message_count: messages.value.length,
    created_at: '',
    updated_at: '',
  }
  askDelete(target)
}

function onDeleteOpen(open: boolean): void {
  if (!open && deleting.value) return
  if (!open) {
    deleteTarget.value = null
    deleteError.value = ''
  }
}

async function confirmDeleteConversation(): Promise<void> {
  const target = deleteTarget.value
  if (!target || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  const isActive = String(activeConversationId.value ?? '') === String(target.id)
  try {
    if (isActive && streaming.value) stopStreaming({ silent: true })
    await api.delete(`/conversations/${encodeURIComponent(String(target.id))}`, { silent: true })
    conversations.value = conversations.value.filter((item) => String(item.id) !== String(target.id))
    deleteTarget.value = null
    if (isActive) {
      resetToNewChat()
      focusComposer()
    }
    toast.success('对话已删除', `「${target.title || '未命名对话'}」已从研究札记中移除。`)
  } catch (error) {
    deleteError.value = describeActionError(error, '删除失败，请稍后重试。')
  } finally {
    deleting.value = false
  }
}

/* ------------------------------ Streaming ------------------------------ */

function markAssistantFailure(key: string, text: string, code: string, message: string): void {
  const messageRow = findMessage(key)
  if (!messageRow || messageRow.error) return
  messageRow.pending = false
  messageRow.streaming = false
  messageRow.errorCode = code
  messageRow.error = message
  messageRow.retryText = text
}

function failBeforeStream(seq: number, userKey: string, assistantKey: string, text: string, error: ChatSendError): void {
  if (seq !== requestSeq || disposed) return
  messages.value = messages.value.filter((item) => item.key !== userKey && item.key !== assistantKey)
  streaming.value = false
  streamingKey.value = null
  pendingHint.value = '正在组织回答…'
  sendError.value = error
  if (!input.value.trim()) input.value = text
  void loadConversations(true)
  void nextTick(() => {
    composerRef.value?.focus()
    threadRef.value?.scrollToBottom()
  })
}

async function reconcileConversation(conversationId: string | null, seq: number): Promise<void> {
  if (!conversationId || disposed) return
  try {
    const detail = await api.get<ConversationDetail>(`/conversations/${encodeURIComponent(conversationId)}`, {
      silent: true,
    })
    if (disposed || seq !== requestSeq || streaming.value) return
    if (String(activeConversationId.value ?? '') !== String(conversationId)) return
    applyDetail(detail)
    loadedConversationId.value = String(detail.id ?? conversationId)
  } catch {
    // Keep the streamed text on screen; the next reload will reconcile with the server.
  }
}

async function sendMessage(explicitText?: string): Promise<void> {
  if (streaming.value || disposed || threadError.value || threadLoading.value) return
  const text = (explicitText ?? input.value).trim()
  if (!text) {
    focusComposer()
    return
  }

  sendError.value = null
  if (explicitText === undefined) input.value = ''

  const kbIds = [...selectedKbIds.value]
  const search = useSearch.value
  pendingHint.value =
    kbIds.length > 0 && search
      ? '正在检索知识库与网络资料，并组织回答…'
      : kbIds.length > 0
        ? '正在检索知识库并组织回答…'
        : search
          ? '正在联网检索并组织回答…'
          : '正在组织回答…'

  const seq = ++requestSeq
  const userKey = makeLocalKey('u')
  const assistantKey = makeLocalKey('a')
  const now = new Date().toISOString()
  const userMessage: ChatMessageView = {
    key: userKey,
    id: null,
    role: 'user',
    content: text,
    citations: [],
    createdAt: now,
  }
  const assistantMessage: ChatMessageView = {
    key: assistantKey,
    id: null,
    role: 'assistant',
    content: '',
    citations: [],
    createdAt: now,
    pending: true,
    streaming: true,
  }
  messages.value.push(userMessage, assistantMessage)

  const controller = new AbortController()
  activeController = controller
  streaming.value = true
  streamingKey.value = assistantKey

  let gotMeta = false
  let finished = false
  let failedEvent = false
  let conversationId: string | null = activeConversationId.value != null ? String(activeConversationId.value) : null
  streamInfo = { seq, text, userKey, assistantKey, conversationId, gotMeta: false }

  await nextTick()
  threadRef.value?.scrollToBottom()

  function onEvent(frame: SSEEvent): void {
    if (seq !== requestSeq || disposed) return
    const assistant = findMessage(assistantKey)
    if (!assistant) return

    switch (frame.event) {
      case 'meta': {
        const meta = parseJson<ChatMeta>(frame.data)
        if (!meta) return
        gotMeta = true
        if (streamInfo && streamInfo.seq === seq) streamInfo.gotMeta = true
        if (meta.user_message_id != null) {
          const user = findMessage(userKey)
          if (user) user.id = meta.user_message_id
        }
        if (meta.assistant_message_id != null) assistant.id = meta.assistant_message_id
        if (Array.isArray(meta.citations)) assistant.citations = meta.citations
        if (meta.provider) assistant.provider = meta.provider
        if (meta.model) assistant.model = meta.model
        if (typeof meta.demo_mode === 'boolean') assistant.demoMode = meta.demo_mode
        if (typeof meta.search_used === 'boolean') assistant.searchUsed = meta.search_used
        if (Array.isArray(meta.warnings) && meta.warnings.length > 0) assistant.warnings = meta.warnings
        if (meta.conversation_id != null) {
          const nextId = String(meta.conversation_id)
          conversationId = nextId
          if (streamInfo && streamInfo.seq === seq) streamInfo.conversationId = nextId
          if (String(activeConversationId.value ?? '') !== nextId) {
            activeConversationId.value = nextId
            loadedConversationId.value = nextId
            const createdAt = new Date().toISOString()
            if (!conversations.value.some((item) => String(item.id) === nextId)) {
              conversations.value = sortConversations([
                {
                  id: meta.conversation_id,
                  title: conversationTitleFromMessage(text),
                  message_count: 2,
                  created_at: createdAt,
                  updated_at: createdAt,
                },
                ...conversations.value,
              ])
            }
            setConversationQuery(nextId)
          }
        }
        break
      }
      case 'delta': {
        const payload = parseJson<{ text?: string }>(frame.data)
        if (payload && typeof payload.text === 'string' && payload.text.length > 0) {
          assistant.pending = false
          assistant.content += payload.text
        }
        break
      }
      case 'done': {
        finished = true
        const payload = parseJson<ChatDone>(frame.data)
        if (payload) {
          if (payload.assistant_message_id != null) assistant.id = payload.assistant_message_id
          if (Array.isArray(payload.citations)) assistant.citations = payload.citations
          if (payload.usage) assistant.usage = payload.usage
          if (typeof payload.latency_ms === 'number') assistant.latencyMs = payload.latency_ms
          if (
            payload.conversation_id != null &&
            String(activeConversationId.value ?? '') !== String(payload.conversation_id)
          ) {
            conversationId = String(payload.conversation_id)
            activeConversationId.value = String(payload.conversation_id)
            setConversationQuery(String(payload.conversation_id))
          }
        }
        assistant.pending = false
        assistant.streaming = false
        break
      }
      case 'error': {
        failedEvent = true
        const payload = parseJson<ChatErrorFrame>(frame.data)
        const code = payload?.error?.code || 'error'
        assistant.pending = false
        assistant.streaming = false
        assistant.errorCode = code
        assistant.error = chatErrorText(code, payload?.error?.message)
        assistant.retryText = text
        break
      }
      default:
        break
    }
  }

  try {
    await streamSSE('/ai/chat', {
      body: { conversation_id: conversationId, message: text, kb_ids: kbIds, use_search: search },
      signal: controller.signal,
      onEvent,
    })
    if (seq !== requestSeq || disposed) return
    if (!finished && !failedEvent) {
      if (gotMeta) {
        markAssistantFailure(assistantKey, text, 'network', '生成意外中断，请重试。')
        void loadConversations(true)
      } else {
        failBeforeStream(seq, userKey, assistantKey, text, {
          code: 'network',
          message: '连接意外中断，请检查网络后重新发送。',
        })
      }
    }
  } catch (error) {
    if (seq !== requestSeq || disposed) return
    if (gotMeta) {
      const sendErr = describeChatSendError(error)
      markAssistantFailure(assistantKey, text, sendErr.code || 'error', sendErr.message)
      void loadConversations(true)
    } else {
      failBeforeStream(seq, userKey, assistantKey, text, describeChatSendError(error))
    }
  } finally {
    if (seq === requestSeq && !disposed) {
      if (activeController === controller) activeController = null
      streaming.value = false
      streamingKey.value = null
      pendingHint.value = '正在组织回答…'
      if (streamInfo && streamInfo.seq === seq) streamInfo = null
    }
  }

  if (seq !== requestSeq || disposed) return
  if (finished) {
    await reconcileConversation(conversationId, seq)
    void loadConversations(true)
    focusComposer()
  } else if (failedEvent) {
    void loadConversations(true)
    focusComposer()
  }
}

function stopStreaming(options: { silent?: boolean } = {}): void {
  if (!streaming.value) return
  const info = streamInfo
  const controller = activeController
  requestSeq += 1
  activeController = null
  streaming.value = false
  streamingKey.value = null
  pendingHint.value = '正在组织回答…'
  streamInfo = null

  if (info) {
    const row = findMessage(info.assistantKey)
    const neverAcknowledged = info.conversationId == null && !info.gotMeta
    if (row) {
      row.pending = false
      row.streaming = false
    }
    if (neverAcknowledged) {
      // No conversation existed and the server never acknowledged the request: roll back the
      // optimistic exchange and put the question back into the composer.
      messages.value = messages.value.filter((item) => item.key !== info.userKey && item.key !== info.assistantKey)
      if (!input.value.trim()) input.value = info.text
      if (!options.silent) focusComposer()
    } else if (row) {
      row.stopped = true
      row.retryText = info.text
    }
    void loadConversations(true)
  }

  controller?.abort()
  if (!options.silent) focusComposer()
}

function retryFailedMessage(key: string): void {
  if (streaming.value || disposed) return
  const target = findMessage(key)
  if (!target || target.role !== 'assistant') return
  const retryText = target.retryText || ''
  if (!retryText.trim()) return
  const index = messages.value.findIndex((item) => item.key === key)
  if (index >= 0) {
    const next = [...messages.value]
    next.splice(index, 1)
    const previous = next[index - 1]
    if (previous && previous.role === 'user' && previous.content.trim() === retryText.trim()) next.splice(index - 1, 1)
    messages.value = next
  }
  void sendMessage(retryText)
}

function handleSuggest(text: string): void {
  if (streaming.value || threadError.value || threadLoading.value) return
  if (input.value.trim()) {
    input.value = `${input.value.trim()}\n${text}`
    focusComposer()
    return
  }
  void sendMessage(text)
}

function removeKb(id: string): void {
  selectedKbIds.value = selectedKbIds.value.filter((item) => item !== id)
  focusComposer()
}

function toggleSearch(): void {
  if (!searchAvailable.value) return
  useSearch.value = !useSearch.value
}

/* ------------------------------ Space switching & lifecycle ------------------------------ */

function handleSpaceChange(): void {
  requestSeq += 1
  openSeq += 1
  listSeq += 1
  kbSeq += 1
  if (streaming.value) {
    streaming.value = false
    streamingKey.value = null
    activeController?.abort()
    activeController = null
    streamInfo = null
  }
  activeConversationId.value = null
  activeDetailTitle.value = ''
  loadedConversationId.value = null
  messages.value = []
  threadLoading.value = false
  threadError.value = ''
  sendError.value = null
  input.value = ''
  useSearch.value = false
  selectedKbIds.value = []
  conversations.value = []
  conversationsError.value = ''
  knowledgeBases.value = []
  kbError.value = ''
  convDrawerOpen.value = false
  deleteTarget.value = null
  renameOpen.value = false
  setConversationQuery(null)
  void loadConversations()
  void loadKnowledgeBases()
}

function onGlobalKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  if (renameOpen.value || deleteTarget.value) return
  if (convDrawerOpen.value) convDrawerOpen.value = false
}

onMounted(() => {
  mounted = true
  window.addEventListener('keydown', onGlobalKeydown)
  void runtime.loadMeta()
  void Promise.all([loadConversations(), loadKnowledgeBases()])
  const deepLink = readQueryConversationId()
  if (deepLink) void openConversation(deepLink)
})

onBeforeUnmount(() => {
  disposed = true
  mounted = false
  requestSeq += 1
  openSeq += 1
  listSeq += 1
  kbSeq += 1
  activeController?.abort()
  activeController = null
  streamInfo = null
  window.removeEventListener('keydown', onGlobalKeydown)
})

watch(
  () => route.query.c,
  () => {
    if (!mounted || disposed) return
    const next = readQueryConversationId()
    if (!next) {
      if (activeConversationId.value != null) resetToNewChat({ syncQuery: false })
      return
    }
    if (next !== String(activeConversationId.value ?? '')) void openConversation(next)
  },
)

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null || String(spaceId) === String(previous ?? '')) return
    handleSpaceChange()
  },
)
</script>

<template>
  <div class="page research-page">
    <header class="research-head">
      <div class="research-head__text">
        <p class="eyebrow">Research Desk</p>
        <h1 class="research-head__title serif">研究助手</h1>
        <p class="research-head__desc">
          把知识库与联网检索接进对话。每一次回答都尽量给出可追溯的出处，让论证有据可依。
        </p>
      </div>
      <div class="research-head__aside">
        <span v-if="runtime.demoMode" class="chip chip-gold research-demo">
          <Info :size="12" :stroke-width="1.9" aria-hidden="true" />
          演示模式 · 回答仅用于功能演示
        </span>
      </div>
    </header>

    <div class="workspace card">
      <div class="workspace__conv" :class="{ 'is-open': convDrawerOpen }">
        <ResearchConversationSidebar
          :conversations="conversations"
          :active-id="activeConversationId"
          :loading="conversationsLoading"
          :error="conversationsError"
          :streaming="streaming"
          @create="startNewChat"
          @select="selectConversation"
          @rename="openRename"
          @delete="askDelete"
          @retry="retryConversations"
        />
      </div>
      <div v-if="convDrawerOpen" class="workspace__scrim" aria-hidden="true" @click="convDrawerOpen = false" />

      <section class="workspace__chat" aria-label="研究对话">
        <header class="chat-head">
          <div class="chat-head__row">
            <button
              type="button"
              class="chat-icon-btn chat-drawer-btn"
              aria-label="打开对话列表"
              title="对话列表"
              @click="convDrawerOpen = true"
            >
              <ListTree :size="17" :stroke-width="1.8" />
            </button>
            <div class="chat-head__titlewrap">
              <p class="eyebrow no-rule chat-eyebrow">{{ activeConversationId == null ? 'New Dialogue' : 'Dialogue' }}</p>
              <h2 class="chat-title serif" :title="activeTitle">{{ activeTitle }}</h2>
            </div>
            <div class="chat-head__actions">
              <button
                type="button"
                class="chat-icon-btn"
                aria-label="重命名对话"
                title="重命名对话"
                :disabled="!activeRenameTarget || streaming"
                @click="openRenameActive"
              >
                <Pencil :size="15" :stroke-width="1.8" />
              </button>
              <button
                type="button"
                class="chat-icon-btn chat-icon-btn--danger"
                aria-label="删除对话"
                title="删除对话"
                :disabled="activeConversationId == null"
                @click="askDeleteActive"
              >
                <Trash2 :size="15" :stroke-width="1.8" />
              </button>
              <button
                type="button"
                class="btn btn-outline btn-sm chat-new-mobile"
                aria-label="新对话"
                @click="startNewChat"
              >
                <Plus :size="14" :stroke-width="2" aria-hidden="true" />
                新对话
              </button>
            </div>
          </div>

          <div class="chat-controls">
            <ResearchKbPicker
              v-model="selectedKbIds"
              :knowledge-bases="knowledgeBases"
              :loading="kbLoading"
              :error="kbError"
              @retry="retryKnowledgeBases"
              @open="refreshKnowledgeBases"
            />
            <button
              type="button"
              role="switch"
              class="search-toggle"
              :class="{ 'is-on': useSearch, 'is-off': !searchAvailable }"
              :aria-checked="useSearch"
              :aria-label="`联网检索：${useSearch ? '已开启' : '已关闭'}`"
              :disabled="!searchAvailable"
              :title="searchTitle"
              @click="toggleSearch"
            >
              <span class="search-toggle__track" aria-hidden="true"><span class="search-toggle__thumb" /></span>
              <Globe :size="14" :stroke-width="1.8" aria-hidden="true" />
              联网检索
            </button>
            <span v-if="useSearch && runtime.demoMode" class="chat-demo-hint">
              <Info :size="12" :stroke-width="1.8" aria-hidden="true" />
              演示模式下使用内置模拟搜索
            </span>
            <span v-else-if="selectedKbs.length > 0" class="chip chip-sage chat-mode-chip">
              <BookOpen :size="12" :stroke-width="1.8" aria-hidden="true" />
              基于知识库
            </span>
          </div>

          <div v-if="selectedKbs.length > 0" class="kb-chips" aria-label="已选知识库">
            <span v-for="kb in selectedKbs" :key="kb.id" class="chip chip-cinnabar kb-chip">
              <BookOpen :size="11" :stroke-width="1.8" aria-hidden="true" />
              <span class="kb-chip__name truncate" :title="kb.name">{{ kb.name }}</span>
              <button
                type="button"
                class="kb-chip__remove"
                :aria-label="`移除知识库：${kb.name}`"
                title="移除"
                @click="removeKb(String(kb.id))"
              >
                <X :size="11" :stroke-width="2.1" />
              </button>
            </span>
          </div>

          <div v-if="!searchAvailable" class="chat-warn" role="note">
            <AlertTriangle :size="13" :stroke-width="1.8" aria-hidden="true" />
            当前环境未启用联网检索，回答将只依据模型与已选知识库。
          </div>
        </header>

        <ResearchThread
          ref="threadRef"
          :messages="messages"
          :loading="threadLoading"
          :error="threadError"
          :streaming="streaming"
          :kb-count="knowledgeBases.length"
          :selected-kb-count="selectedKbIds.length"
          :pending-hint="pendingHint"
          :demo-mode="runtime.demoMode"
          @suggest="handleSuggest"
          @retry="retryFailedMessage"
          @retry-load="retryOpenConversation"
        />

        <ResearchComposer
          ref="composerRef"
          v-model="input"
          :streaming="streaming"
          :error="sendError"
          :disabled="composerDisabled"
          @send="sendMessage()"
          @stop="stopStreaming()"
          @dismiss-error="sendError = null"
        />
      </section>
    </div>

    <ResearchRenameModal
      v-model:open="renameOpen"
      :conversation="renameTarget"
      @renamed="handleRenamed"
    />

    <ConfirmDialog
      :open="Boolean(deleteTarget)"
      title="删除这个对话？"
      :description="deleteDescription"
      confirm-label="删除对话"
      cancel-label="保留对话"
      tone="danger"
      :loading="deleting"
      @update:open="onDeleteOpen"
      @confirm="confirmDeleteConversation"
    >
      <div v-if="deleteError" class="alert alert-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ deleteError }}</span>
      </div>
    </ConfirmDialog>
  </div>
</template>

<style scoped>
.research-page {
  height: calc(100vh - var(--topbar-h));
  height: calc(100dvh - var(--topbar-h));
  padding-top: 22px;
  padding-bottom: 22px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.research-head {
  flex: none;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 14px;
}

.research-head__text {
  min-width: 0;
}

.research-head__title {
  margin-top: 4px;
  font-size: clamp(24px, 2.6vw, 30px);
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.25;
}

.research-head__desc {
  margin-top: 6px;
  max-width: 640px;
  font-size: 13px;
  line-height: 1.7;
  color: var(--ink-3);
}

.research-head__aside {
  flex: none;
  padding-bottom: 3px;
}

.research-demo {
  height: 26px;
  font-size: 11px;
}

.workspace {
  position: relative;
  flex: 1 1 auto;
  min-height: 0;
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  overflow: hidden;
  border-radius: var(--r-lg);
  background: var(--surface);
}

.workspace__conv {
  min-height: 0;
  min-width: 0;
  display: flex;
  overflow: hidden;
  position: relative;
  z-index: 2;
}

.workspace__chat {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: var(--surface);
}

.workspace__scrim {
  display: none;
}

/* Chat header */
.chat-head {
  flex: none;
  position: relative;
  z-index: 5;
  padding: 11px 18px 10px;
  border-bottom: 1px solid var(--line);
  background: linear-gradient(180deg, var(--surface-raised) 0%, var(--surface) 100%);
}

.chat-head__row {
  display: flex;
  align-items: flex-start;
  gap: 6px;
}

.chat-drawer-btn {
  display: none;
  margin-left: -6px;
  margin-top: 2px;
}

.chat-head__titlewrap {
  flex: 1;
  min-width: 0;
}

.chat-eyebrow {
  margin-bottom: 1px;
  font-size: 9.5px;
}

.chat-title {
  font-size: 17px;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: 0.02em;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.chat-head__actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 2px;
  margin-top: 1px;
}

.chat-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  color: var(--ink-3);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.chat-icon-btn:hover:not(:disabled) {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.chat-icon-btn:disabled {
  opacity: 0.32;
  cursor: not-allowed;
}

.chat-icon-btn--danger:hover:not(:disabled) {
  background: var(--danger-soft);
  color: var(--danger);
}

.chat-icon-btn:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -1px;
}

.chat-new-mobile {
  display: none;
}

.chat-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px 8px;
  margin-top: 7px;
}

.search-toggle {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 34px;
  padding: 0 11px 0 8px;
  border-radius: 9px;
  border: 1px solid var(--line-strong);
  background: var(--surface-raised);
  color: var(--ink-2);
  font-size: 12.5px;
  font-weight: 550;
  letter-spacing: 0.01em;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease;
}

.search-toggle:hover:not(:disabled) {
  border-color: rgba(185, 74, 47, 0.42);
  color: var(--ink);
}

.search-toggle.is-on {
  border-color: rgba(185, 74, 47, 0.28);
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
}

.search-toggle.is-off {
  opacity: 0.55;
  cursor: not-allowed;
}

.search-toggle:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 2px;
}

.search-toggle__track {
  position: relative;
  flex: none;
  width: 28px;
  height: 16px;
  border-radius: 999px;
  background: var(--paper-2);
  border: 1px solid var(--line-strong);
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.search-toggle__thumb {
  position: absolute;
  top: 1px;
  left: 1px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: var(--surface-raised);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.28);
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1);
}

.search-toggle.is-on .search-toggle__track {
  background: var(--cinnabar);
  border-color: var(--cinnabar);
}

.search-toggle.is-on .search-toggle__thumb {
  transform: translateX(12px);
  background: #fffaf4;
}

.chat-demo-hint {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  line-height: 1.4;
  color: var(--ink-3);
}

.chat-mode-chip {
  height: 24px;
  font-size: 11px;
}

.kb-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 7px;
}

.kb-chip {
  height: 23px;
  max-width: 230px;
  padding: 0 4px 0 8px;
  gap: 4px;
  font-size: 11px;
  background: var(--surface-raised);
  border-color: rgba(185, 74, 47, 0.24);
  color: var(--cinnabar-ink);
}

.kb-chip__name {
  min-width: 0;
  max-width: 150px;
}

.kb-chip__remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  color: inherit;
  opacity: 0.62;
  transition: opacity 0.14s ease, background-color 0.14s ease;
}

.kb-chip__remove:hover {
  opacity: 1;
  background: rgba(185, 74, 47, 0.14);
}

.chat-warn {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 7px;
  font-size: 11px;
  line-height: 1.5;
  color: var(--warn);
}

/* Mobile drawer + compact layout */
@media (max-width: 900px) {
  .workspace {
    grid-template-columns: minmax(0, 1fr);
  }

  .workspace__conv {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
    width: min(302px, 86%);
    z-index: 50;
    transform: translateX(-104%);
    transition: transform 0.26s cubic-bezier(0.22, 1, 0.36, 1);
    box-shadow: 24px 0 60px -30px rgba(15, 22, 18, 0.55);
  }

  .workspace__conv.is-open {
    transform: none;
  }

  .workspace__scrim {
    display: block;
    position: absolute;
    inset: 0;
    z-index: 45;
    background: rgba(15, 22, 18, 0.42);
    animation: dw-fade-in 0.18s ease;
  }

  .chat-drawer-btn {
    display: inline-flex;
  }

  .chat-new-mobile {
    display: inline-flex;
    height: 30px;
    padding: 0 9px;
    margin-left: 3px;
    font-size: 12px;
    border-radius: 8px;
  }
}

@media (min-width: 901px) {
  .workspace__scrim {
    display: none;
  }
}

@media (max-width: 768px) {
  .research-page {
    height: calc(100vh - 58px);
    height: calc(100dvh - 58px);
    padding-top: 12px;
    padding-bottom: 10px;
  }

  .research-head {
    margin-bottom: 9px;
    align-items: center;
  }

  .research-head__title {
    font-size: 22px;
  }

  .research-head__desc {
    display: none;
  }

  .research-head__aside {
    display: none;
  }

  .chat-head {
    padding: 9px 12px 8px;
  }

  .chat-title {
    font-size: 15.5px;
  }

  .chat-drawer-btn {
    margin-left: -4px;
  }
}

@media (max-width: 480px) {
  .chat-new-mobile {
    width: 32px;
    padding: 0;
    gap: 0;
    font-size: 0;
  }

  .chat-new-mobile :deep(svg) {
    width: 15px;
    height: 15px;
  }
}

@keyframes dw-fade-in {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}
</style>
