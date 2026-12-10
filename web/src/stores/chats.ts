import { ref } from 'vue'
import { api, errorMessage, type ChatSummary } from '@/api/client'

// The sidebar's chat history, shared so views can refresh it after a chat
// is created or a reply finishes (which reorders the list).
export const recentChats = ref<ChatSummary[]>([])
export const recentChatsError = ref('')
export const recentChatsLoaded = ref(false)

export async function refreshChats(): Promise<void> {
  try {
    recentChats.value = await api.chats()
    recentChatsError.value = ''
  } catch (e) {
    recentChatsError.value = errorMessage(e)
  } finally {
    recentChatsLoaded.value = true
  }
}
