<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { api, errorMessage, type Chat } from '@/api/client'
import ChatComposer from '@/components/ChatComposer.vue'
import { refreshChats } from '@/stores/chats'

const props = defineProps<{ id: string }>()

// Polls while a reply is being generated, like the run page.
const POLL_MS = 1000

const chat = ref<Chat | null>(null)
const loadError = ref('')
const draft = ref('')
const sending = ref(false)
const actionError = ref('')
const copied = ref<number | null>(null)
const bottom = useTemplateRef<HTMLElement>('bottom')
const composer = useTemplateRef<InstanceType<typeof ChatComposer>>('composer')
let timer: ReturnType<typeof setTimeout> | undefined
let copiedTimer: ReturnType<typeof setTimeout> | undefined

async function load() {
  clearTimeout(timer)
  const before = chat.value?.messages.length ?? 0
  const wasPending = chat.value?.pending ?? false
  try {
    chat.value = await api.chat(props.id)
    loadError.value = ''
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  if (!chat.value || chat.value.pending) {
    timer = setTimeout(load, POLL_MS)
  }
  if (chat.value && (chat.value.messages.length !== before || wasPending !== chat.value.pending)) {
    // A finished reply reorders the sidebar history.
    if (wasPending && !chat.value.pending) refreshChats()
    await nextTick()
    bottom.value?.scrollIntoView({ block: 'end' })
    if (!chat.value.pending) composer.value?.focus()
  }
}

async function send(content: string) {
  sending.value = true
  actionError.value = ''
  try {
    await api.sendMessage(props.id, content)
    draft.value = ''
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    sending.value = false
  }
  await load()
}

async function cancel() {
  actionError.value = ''
  try {
    await api.cancelReply(props.id)
  } catch (e) {
    actionError.value = errorMessage(e)
  }
  await load()
}

async function copy(index: number, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = index
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => (copied.value = null), 1500)
  } catch {
    // Clipboard access can be denied; nothing useful to show.
  }
}

watch(
  () => props.id,
  () => {
    chat.value = null
    load()
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  clearTimeout(timer)
  clearTimeout(copiedTimer)
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <div v-if="chat" class="title-bar">
      <span class="title">{{ chat.title }}</span>
      <span class="provider-chip">{{ chat.provider }}</span>
    </div>
  </Teleport>

  <div class="chat-page">
    <div class="chat">
      <p v-if="!chat && loadError" role="alert" class="notice error">Could not load chat: {{ loadError }}</p>
      <p v-else-if="!chat" aria-busy="true" class="notice muted">Loading…</p>
      <template v-else>
        <ol class="messages">
          <li v-for="(message, index) in chat.messages" :key="index" :class="['message', message.role]">
            <template v-if="message.role === 'user'">
              <div class="bubble">{{ message.content }}</div>
            </template>
            <template v-else>
              <div class="avatar" :title="chat.provider" aria-hidden="true">
                {{ chat.provider.charAt(0).toUpperCase() }}
              </div>
              <div class="reply">
                <span class="visually-hidden">{{ chat.provider }}:</span>
                <div v-if="message.state === 'running'" class="thinking" aria-label="Thinking">
                  <span></span><span></span><span></span>
                </div>
                <div v-else-if="message.content" class="content">{{ message.content }}</div>
                <div v-if="message.state !== 'running' && message.state !== 'succeeded'" class="reply-error">
                  {{ message.state }}<template v-if="message.error && message.error !== message.state">: {{ message.error }}</template>
                </div>
                <div v-if="message.state !== 'running' && message.content" class="reply-actions">
                  <button
                    class="icon-button"
                    :title="copied === index ? 'Copied' : 'Copy'"
                    :aria-label="copied === index ? 'Copied' : 'Copy'"
                    @click="copy(index, message.content)"
                  >
                    <svg v-if="copied === index" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M5 12.5l4.5 4.5L19 7.5" />
                    </svg>
                    <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                      <rect x="8" y="8" width="12" height="12" rx="2.5" />
                      <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
                    </svg>
                  </button>
                </div>
              </div>
            </template>
          </li>
        </ol>
        <div ref="bottom"></div>
      </template>
    </div>

    <div v-if="chat" class="dock">
      <div class="dock-inner">
        <p v-if="actionError" role="alert" class="notice error">{{ actionError }}</p>
        <p v-else-if="loadError" role="alert" class="notice muted">Refresh failed: {{ loadError }}</p>
        <ChatComposer
          ref="composer"
          v-model="draft"
          :busy="sending"
          :pending="chat.pending"
          :placeholder="`Message ${chat.provider}`"
          @send="send"
          @stop="cancel"
        />
        <p class="disclaimer">AI responses can be inaccurate. Check important information.</p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.title-bar {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}
.title {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  font-weight: 500;
}
.provider-chip {
  flex: none;
  padding: 0.125rem 0.5rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.75rem;
}

.chat-page {
  min-height: 100%;
  display: flex;
  flex-direction: column;
}
.chat {
  flex: 1;
  width: 100%;
  max-width: var(--app-content-width);
  margin: 0 auto;
  padding: 1rem 1.25rem 2rem;
}

.messages {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 1.75rem;
}
.message {
  list-style: none;
  margin: 0;
}

/* User: a soft gray bubble on the right. */
.message.user {
  display: flex;
  justify-content: flex-end;
}
.bubble {
  max-width: 75%;
  padding: 0.625rem 1rem;
  border-radius: 1.25rem;
  background: var(--app-surface);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.6;
}

/* Assistant: plain text across the column, with a small avatar. */
.message.assistant {
  display: flex;
  gap: 0.875rem;
  align-items: flex-start;
}
.avatar {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 1.875rem;
  height: 1.875rem;
  margin-top: 0.125rem;
  border: 1px solid var(--app-border);
  border-radius: 50%;
  color: var(--app-accent);
  font-size: 0.8125rem;
  font-weight: 600;
}
.reply {
  flex: 1;
  min-width: 0;
}
.content {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.7;
  padding-top: 0.25rem;
}
.reply-error {
  margin-top: 0.5rem;
  padding: 0.5rem 0.75rem;
  border-radius: 0.625rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.875rem;
}
.reply-actions {
  display: flex;
  gap: 0.125rem;
  margin-top: 0.25rem;
  margin-left: -0.5rem;
  opacity: 0;
  transition: opacity 0.15s ease;
}
.message:hover .reply-actions,
.message:last-child .reply-actions,
.reply-actions:focus-within {
  opacity: 1;
}
.reply-actions .icon-button {
  width: 1.875rem;
  height: 1.875rem;
}
.reply-actions .icon-button svg {
  width: 1rem;
  height: 1rem;
}

/* Animated "typing" dots while the reply is generated. */
.thinking {
  display: flex;
  gap: 0.3rem;
  padding: 0.75rem 0;
}
.thinking span {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: 50%;
  background: var(--app-muted);
  animation: blink 1.2s infinite ease-in-out;
}
.thinking span:nth-child(2) {
  animation-delay: 0.15s;
}
.thinking span:nth-child(3) {
  animation-delay: 0.3s;
}
@keyframes blink {
  0%,
  80%,
  100% {
    opacity: 0.25;
    transform: scale(0.85);
  }
  40% {
    opacity: 1;
    transform: scale(1);
  }
}

/* The composer stays pinned to the bottom of the scrolling content. */
.dock {
  position: sticky;
  bottom: 0;
  padding: 0 1.25rem;
  background: linear-gradient(to bottom, transparent, var(--app-bg) 1.5rem);
}
.dock-inner {
  max-width: var(--app-content-width);
  margin: 0 auto;
  padding-top: 1rem;
}
.notice {
  margin: 0 0 0.5rem;
  font-size: 0.875rem;
  text-align: center;
}
.error {
  color: var(--app-danger);
}
.disclaimer {
  margin: 0;
  padding: 0.5rem 0 0.75rem;
  text-align: center;
  font-size: 0.75rem;
  color: var(--app-muted);
}

.visually-hidden {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
