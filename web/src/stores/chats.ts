import { reactive, ref } from 'vue'
import {
  api,
  ApiError,
  errorMessage,
  type ChatSummary,
  type ChatSupervisionPolicy,
  type ChatSupervisionSummary,
  type SupervisionConfig,
} from '@/api/client'

// The sidebar's chat history, shared so views can refresh it after a chat
// is created or a reply finishes (which reorders the list).
export const recentChats = ref<ChatSummary[]>([])
export const recentChatsError = ref('')
export const recentChatsLoaded = ref(false)

export interface ChatSupervisionRecord {
  summary: ChatSupervisionSummary | null
  policy: ChatSupervisionPolicy | null
  loading: boolean
  saving: boolean
  loaded: boolean
  error: string | null
  errorCode: string | null
  unauthorized: boolean
}

export const chatSupervisionById = reactive<Record<string, ChatSupervisionRecord>>({})

export function ensureChatSupervisionRecord(chatId: string): ChatSupervisionRecord {
  let entry = chatSupervisionById[chatId]
  if (!entry) {
    entry = reactive<ChatSupervisionRecord>({
      summary: null,
      policy: null,
      loading: false,
      saving: false,
      loaded: false,
      error: null,
      errorCode: null,
      unauthorized: false,
    })
    chatSupervisionById[chatId] = entry
  }
  return entry
}

export function setChatSupervisionSummary(chatId: string, summary: ChatSupervisionSummary | null | undefined): void {
  if (!chatId) return
  const entry = ensureChatSupervisionRecord(chatId)
  entry.summary = summary ?? null
}

export async function loadChatSupervision(
  chatId: string,
  signal?: AbortSignal,
): Promise<ChatSupervisionPolicy | null> {
  if (!chatId) return null
  const entry = ensureChatSupervisionRecord(chatId)
  entry.loading = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false
  try {
    const policy = await api.chatSupervision(chatId, signal)
    entry.policy = policy
    entry.summary = {
      enabled: policy.config.enabled,
      configId: policy.configId,
      revision: policy.revision,
    }
    entry.loaded = true
    return policy
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return null
    if (e instanceof ApiError && e.status === 404) {
      entry.policy = null
      entry.loaded = true
      return null
    }
    if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
      entry.unauthorized = true
    }
    entry.error = errorMessage(e)
    entry.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    return null
  } finally {
    entry.loading = false
  }
}

export async function saveChatSupervision(
  chatId: string,
  config: SupervisionConfig,
  signal?: AbortSignal,
): Promise<ChatSupervisionPolicy | null> {
  if (!chatId) return null
  const entry = ensureChatSupervisionRecord(chatId)
  entry.saving = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false
  try {
    // The edit is based on the revision last loaded (0 before any policy).
    const expectedRevision = entry.policy?.revision ?? entry.summary?.revision ?? 0
    const policy = await api.updateChatSupervision(chatId, config, expectedRevision, signal)
    entry.policy = policy
    entry.summary = {
      enabled: policy.config.enabled,
      configId: policy.configId,
      revision: policy.revision,
    }
    entry.loaded = true
    return policy
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return null
    if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
      entry.unauthorized = true
    }
    entry.error = errorMessage(e)
    entry.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    return null
  } finally {
    entry.saving = false
  }
}

export function resetChatSupervisionStore(): void {
  for (const key of Object.keys(chatSupervisionById)) {
    delete chatSupervisionById[key]
  }
}

let chatsLoadSeq = 0

export function resetChatsStore(): void {
  chatsLoadSeq += 1
  recentChats.value = []
  recentChatsError.value = ''
  recentChatsLoaded.value = false
  resetChatSupervisionStore()
}

export async function refreshChats(): Promise<void> {
  const seq = ++chatsLoadSeq
  try {
    const chats = await api.chats()
    if (seq !== chatsLoadSeq) return
    recentChats.value = chats
    for (const chat of chats) {
      if (chat.supervision) setChatSupervisionSummary(chat.id, chat.supervision)
    }
    recentChatsError.value = ''
  } catch (e) {
    if (seq !== chatsLoadSeq) return
    recentChatsError.value = errorMessage(e)
  } finally {
    if (seq === chatsLoadSeq) {
      recentChatsLoaded.value = true
    }
  }
}
