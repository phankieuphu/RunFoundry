<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { api, errorMessage, type Chat } from '@/api/client'
import ChatComposer from '@/components/ChatComposer.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import RichMessage from '@/components/RichMessage.vue'
import { refreshChats } from '@/stores/chats'

const props = defineProps<{ id: string }>()

// Replies stream in through the chat's event stream. Polling is only the
// fallback when the stream cannot be opened.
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
let stopWatching: (() => void) | undefined
let copiedTimer: ReturnType<typeof setTimeout> | undefined

// show replaces the chat and keeps the view at the latest message.
async function show(value: Chat) {
  const before = chat.value?.messages.length ?? 0
  const wasPending = chat.value?.pending ?? false
  // The AI-written title arrives shortly after the first reply.
  if (chat.value && chat.value.title !== value.title) refreshChats()
  chat.value = value
  loadError.value = ''
  if (value.messages.length !== before || wasPending !== value.pending) {
    // A finished reply reorders the sidebar history.
    if (wasPending && !value.pending) refreshChats()
    await nextTick()
    bottom.value?.scrollIntoView({ block: 'end' })
    if (!value.pending) composer.value?.focus()
  }
}

// Follow the reply only while the reader is at the bottom of the page.
function nearBottom(): boolean {
  const scroller = document.scrollingElement
  const el = bottom.value
  if (!el) return false
  const viewport = scroller ? scroller.clientHeight : window.innerHeight
  return el.getBoundingClientRect().top - viewport < 160
}

function startWatching() {
  stopWatching?.()
  stopWatching = api.watchChat(props.id, {
    snapshot: show,
    async text(text) {
      const reply = chat.value?.messages[chat.value.messages.length - 1]
      if (reply?.role !== 'assistant' || reply.state !== 'running') return
      const follow = nearBottom()
      reply.content += text
      if (follow) {
        await nextTick()
        bottom.value?.scrollIntoView({ block: 'end' })
      }
    },
    failed() {
      stopWatching = undefined
      load()
    },
  })
}

// Fallback: poll while a reply is being generated.
async function load() {
  clearTimeout(timer)
  try {
    await show(await api.chat(props.id))
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  if (!chat.value || chat.value.pending) {
    timer = setTimeout(load, POLL_MS)
  }
}

async function send(content: string) {
  sending.value = true
  actionError.value = ''
  try {
    await api.sendMessage(props.id, content)
    draft.value = ''
    composer.value?.clearFiles()
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    sending.value = false
  }
  // The stream sends the new message; refresh directly only without it.
  if (!stopWatching) await load()
}

async function cancel() {
  actionError.value = ''
  try {
    await api.cancelReply(props.id)
  } catch (e) {
    actionError.value = errorMessage(e)
  }
  if (!stopWatching) await load()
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

function formatTime(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
}

watch(
  () => props.id,
  () => {
    chat.value = null
    clearTimeout(timer)
    startWatching()
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  stopWatching?.()
  clearTimeout(timer)
  clearTimeout(copiedTimer)
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <div v-if="chat" class="title-bar" data-testid="chat-title-bar">
      <span class="title" data-testid="chat-title">{{ chat.title }}</span>
      <span class="provider-chip" data-testid="chat-provider">
        <ProviderIcon :provider="chat.provider" size="sm" />
        {{ chat.provider }}
      </span>
    </div>
  </Teleport>

  <div class="chat-page" data-testid="chat-page">
    <div class="chat">
      <p v-if="!chat && loadError" role="alert" class="notice error" data-testid="chat-load-error">Could not load chat: {{ loadError }}</p>
      <p v-else-if="!chat" aria-busy="true" class="notice muted" data-testid="chat-loading">Loading…</p>
      <template v-else>
        <ol class="messages" data-testid="chat-messages">
          <li v-for="(message, index) in chat.messages" :key="index" :class="['message', message.role]"
            :data-testid="`chat-message-${index}`"
            :data-role="message.role"
            :data-state="message.state">
            <template v-if="message.role === 'user'">
              <div class="bubble" data-testid="chat-message-content">
                <RichMessage :content="message.content" />
              </div>
            </template>
            <template v-else>
              <div class="avatar" :title="chat.provider" aria-hidden="true">
                <ProviderIcon :provider="chat.provider" size="md" />
              </div>
              <div class="reply">
                <span class="visually-hidden">{{ chat.provider }}:</span>
                <div v-if="message.state === 'running' && !message.content" class="thinking" aria-label="Thinking" data-testid="chat-message-thinking">
                  <span></span><span></span><span></span>
                </div>
                <div
                  v-else-if="message.content"
                  :class="['content', { streaming: message.state === 'running' }]"
                  :aria-busy="message.state === 'running'"
                  data-testid="chat-message-content"
                >
                  <RichMessage :content="message.content" />
                </div>
                <div v-if="message.state !== 'running' && message.state !== 'succeeded'" class="reply-error" data-testid="chat-message-error">
                  {{ message.state }}<template v-if="message.error && message.error !== message.state">: {{ message.error }}</template>
                </div>
                <div v-if="message.state !== 'running' && message.content" class="reply-actions">
                  <button
                    class="icon-button copy-btn"
                    :title="copied === index ? 'Copied' : 'Copy'"
                    :aria-label="copied === index ? 'Copied' : 'Copy'"
                    data-testid="chat-message-copy"
                    @click="copy(index, message.content)"
                  >
                    <svg v-if="copied === index" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M5 12.5l4.5 4.5L19 7.5" />
                    </svg>
                    <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                      <rect x="8" y="8" width="12" height="12" rx="2.5" />
                      <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
                    </svg>
                    <span v-if="copied === index" class="copied-label">Copied</span>
                  </button>
                  <time v-if="message.created" class="msg-time" :datetime="message.created">{{ formatTime(message.created) }}</time>
                </div>
              </div>
            </template>
          </li>
        </ol>
        <div ref="bottom" class="scroll-anchor"></div>
      </template>
    </div>

    <div v-if="chat" class="dock" data-testid="chat-dock">
      <div class="dock-inner">
        <p v-if="actionError" role="alert" class="notice error" data-testid="chat-action-error">{{ actionError }}</p>
        <p v-else-if="loadError" role="alert" class="notice muted" data-testid="chat-refresh-error">Refresh failed: {{ loadError }}</p>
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
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.15rem 0.55rem 0.15rem 0.25rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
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
  padding: 1.25rem 1.25rem 3rem;
}
.scroll-anchor {
  height: 1px;
  scroll-margin-bottom: 10rem;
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
  max-width: 82%;
  padding: 0.625rem 1rem;
  border-radius: 1.25rem;
  background: var(--app-surface);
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
  width: 2rem;
  height: 2rem;
  margin-top: 0.125rem;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
}
.reply {
  flex: 1;
  min-width: 0;
}
.content {
  overflow-wrap: anywhere;
  line-height: 1.7;
  padding-top: 0.15rem;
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
  align-items: center;
  gap: 0.45rem;
  margin-top: 0.25rem;
  margin-left: -0.4rem;
  opacity: 0;
  transition: opacity 0.15s ease;
}
.message:hover .reply-actions,
.message:last-child .reply-actions,
.reply-actions:focus-within {
  opacity: 1;
}
.reply-actions .copy-btn {
  width: auto;
  min-width: 1.875rem;
  height: 1.875rem;
  padding: 0 0.4rem;
  gap: 0.3rem;
}
.reply-actions .icon-button svg {
  width: 1rem;
  height: 1rem;
}
.copied-label {
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-success);
}
.msg-time {
  font-size: 0.72rem;
  color: var(--app-muted);
}

/* Animated "typing" dots while the reply is generated. */
/* A blinking caret after a reply that is still being written. */
.content.streaming::after {
  content: '▍';
  animation: caret-blink 1s steps(1) infinite;
  color: var(--app-muted);
}
@keyframes caret-blink {
  50% {
    opacity: 0;
  }
}
@media (prefers-reduced-motion: reduce) {
  .content.streaming::after {
    animation: none;
  }
}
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
  background: linear-gradient(to bottom, transparent, var(--app-bg) 2.25rem);
}
.dock-inner {
  max-width: var(--app-content-width);
  margin: 0 auto;
  padding-top: 1.5rem;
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
