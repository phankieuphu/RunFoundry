<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import {
  api,
  errorMessage,
  type Chat,
  type Run,
  type RunSummary,
  type SuperviseRunPolicyOptions,
  type SupervisionConfig,
} from '@/api/client'
import { cloneSupervisionConfig, createDefaultSupervisionConfig } from '@/api/supervision'
import ChatComposer from '@/components/ChatComposer.vue'
import ModelSelector from '@/components/ModelSelector.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import RichMessage from '@/components/RichMessage.vue'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import StateBadge from '@/components/StateBadge.vue'
import SuperviseRunButton from '@/components/SuperviseRunButton.vue'
import SupervisionStatus from '@/components/SupervisionStatus.vue'
import ExecutionControls from '@/components/supervision/ExecutionControls.vue'
import InterventionPanel from '@/components/supervision/InterventionPanel.vue'
import SupervisionConfigPanel from '@/components/supervision/SupervisionConfigPanel.vue'
import SupervisorTimeline from '@/components/supervision/SupervisorTimeline.vue'
import { useAuth } from '@/composables/useAuth'
import { useModelPreferences } from '@/composables/useModelPreferences'
import { usePermissions } from '@/composables/usePermissions'
import { useSupervision } from '@/composables/useSupervision'
import {
  ensureChatSupervisionRecord,
  loadChatSupervision,
  refreshChats,
  saveChatSupervision,
  setChatSupervisionSummary,
} from '@/stores/chats'

const props = defineProps<{ id: string }>()

// Replies stream in through the chat's event stream. Polling is only the
// fallback when the stream cannot be opened.
const POLL_MS = 1000

const { findModelLabel } = useModelPreferences()
const { permissionRevision } = useAuth()
const { isMultiUser, canEditSupervisionPolicy } = usePermissions()
const canEditPolicy = computed(() => !isMultiUser.value || canEditSupervisionPolicy.value)
const {
  applySupervision,
  getExecutionState,
  getDecisionsState,
  handleSupervisionEvent,
  loadDecisions,
  loadExecution,
  loadSupervision,
  setConnectionState,
} = useSupervision()

const chat = ref<Chat | null>(null)
const associatedRun = ref<Run | null>(null)
const associatedRunError = ref('')
const loadError = ref('')
const draft = ref('')
const sending = ref(false)
const actionError = ref('')
const copied = ref<number | null>(null)
const bottom = useTemplateRef<HTMLElement>('bottom')
const composer = useTemplateRef<InstanceType<typeof ChatComposer>>('composer')
let timer: ReturnType<typeof setTimeout> | undefined
let stopWatching: (() => void) | undefined
let stopWatchingRun: (() => void) | undefined
let runAbortController: AbortController | null = null
let chatSeq = 0
let copiedTimer: ReturnType<typeof setTimeout> | undefined

// Linking a run to the chat: explicit, chosen from the recent runs.
const linkableRuns = ref<RunSummary[]>([])
const linkRunId = ref('')
const linking = ref(false)
const linkError = ref('')
const linkStatus = ref('')
const linkSelect = useTemplateRef<HTMLSelectElement>('linkSelect')

async function loadLinkableRuns() {
  try {
    linkableRuns.value = (await api.runs()).slice(0, 50)
  } catch (e) {
    linkError.value = `Could not load runs: ${errorMessage(e)}`
  }
}

async function linkRun() {
  if (!linkRunId.value || linking.value) return
  linking.value = true
  linkError.value = ''
  linkStatus.value = ''
  try {
    await show(await api.linkChatRun(props.id, linkRunId.value))
    linkStatus.value = `Linked run ${shortId(linkRunId.value)}.`
    linkRunId.value = ''
  } catch (e) {
    linkError.value = errorMessage(e)
  } finally {
    linking.value = false
  }
}

async function unlinkRun() {
  if (linking.value) return
  linking.value = true
  linkError.value = ''
  linkStatus.value = ''
  try {
    await show(await api.unlinkChatRun(props.id))
    linkStatus.value = 'Run unlinked.'
    await loadLinkableRuns()
    await nextTick()
    linkSelect.value?.focus()
  } catch (e) {
    linkError.value = errorMessage(e)
  } finally {
    linking.value = false
  }
}

/** Only expose run actions when the chat entity has an explicit associated runId. */
const associatedRunId = computed(() => {
  const id = chat.value?.runId?.trim()
  return id ? id : null
})

// Chat supervision policy state & editing for future runs.
const chatPolicyRecord = computed(() => ensureChatSupervisionRecord(props.id))
const chatSupervisionEnabled = computed(() =>
  Boolean(chat.value?.supervision?.enabled || chatPolicyRecord.value.policy?.config.enabled || chatPolicyRecord.value.summary?.enabled),
)
const editingPolicy = ref(false)
const policyDraft = ref<SupervisionConfig>(createDefaultSupervisionConfig(true))
const policySaveMessage = ref('')
const timelineExpanded = ref(false)

const associatedExecutionState = computed(() =>
  associatedRunId.value ? getExecutionState(associatedRunId.value) : null,
)
const associatedDecisionsState = computed(() =>
  associatedRunId.value ? getDecisionsState(associatedRunId.value) : null,
)
const showExecutionSection = computed(() => Boolean(associatedExecutionState.value?.execution))

const activatePolicyOptions = computed<SuperviseRunPolicyOptions | null>(() => {
  if (!chatSupervisionEnabled.value) return null
  const rev = chatPolicyRecord.value.policy?.revision ?? chat.value?.supervision?.revision
  return {
    chatId: props.id,
    ...(rev !== undefined ? { supervisionConfigRevision: rev } : {}),
  }
})

function openPolicyEditor() {
  policySaveMessage.value = ''
  if (chatPolicyRecord.value.policy) {
    policyDraft.value = cloneSupervisionConfig(chatPolicyRecord.value.policy.config)
  } else {
    policyDraft.value = createDefaultSupervisionConfig(true)
  }
  editingPolicy.value = true
}

async function savePolicy() {
  policySaveMessage.value = ''
  const saved = await saveChatSupervision(props.id, policyDraft.value)
  if (saved) {
    editingPolicy.value = false
    policySaveMessage.value = `Saved supervision policy (revision ${saved.revision}) for future runs.`
  }
}

function loadAssociatedExecutionIfSupervised(run: Run) {
  if (run.supervision && run.supervision.status !== 'inactive') {
    void loadExecution(run.id, runAbortController?.signal)
    void loadDecisions(run.id, { reset: true }, runAbortController?.signal)
  }
}

function shortId(id: string): string {
  return id.length > 12 ? id.slice(0, 12) : id
}

function stopRunWatch() {
  stopWatchingRun?.()
  stopWatchingRun = undefined
  if (runAbortController) {
    runAbortController.abort()
    runAbortController = null
  }
}

async function refreshAssociatedRun(runId: string, seq: number) {
  try {
    const fresh = await api.run(runId)
    if (seq !== chatSeq || associatedRunId.value !== runId) return
    associatedRun.value = fresh
    associatedRunError.value = ''
    if (fresh.supervision) applySupervision(fresh.supervision, { force: true })
    loadAssociatedExecutionIfSupervised(fresh)
  } catch (e) {
    if (seq !== chatSeq || associatedRunId.value !== runId) return
    associatedRunError.value = errorMessage(e)
  }
}

function watchAssociatedRun(runId: string) {
  stopRunWatch()
  associatedRun.value = null
  associatedRunError.value = ''
  const seq = chatSeq
  runAbortController = new AbortController()
  setConnectionState(runId, 'connected')
  stopWatchingRun = api.watchRun(runId, {
    snapshot(value) {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      associatedRun.value = value
      associatedRunError.value = ''
      if (value.supervision) applySupervision(value.supervision)
      loadAssociatedExecutionIfSupervised(value)
    },
    text() {
      // Output streaming is viewed on the full Run screen.
    },
    supervision(value) {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      applySupervision(value)
    },
    supervisionEvent(type, envelope) {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      handleSupervisionEvent(type, envelope)
    },
    disconnected() {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      setConnectionState(runId, 'reconnecting')
    },
    reconnect() {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      setConnectionState(runId, 'connected')
      void refreshAssociatedRun(runId, seq)
      void loadSupervision(runId, runAbortController?.signal)
      if (associatedExecutionState.value?.execution) {
        void loadExecution(runId, runAbortController?.signal)
        void loadDecisions(runId, { reset: true }, runAbortController?.signal)
      }
    },
    failed() {
      if (seq !== chatSeq || associatedRunId.value !== runId) return
      setConnectionState(runId, 'disconnected')
      stopWatchingRun = undefined
      void refreshAssociatedRun(runId, seq)
    },
  })
}

// show replaces the chat and keeps the view at the latest message.
async function show(value: Chat) {
  const before = chat.value?.messages.length ?? 0
  const wasPending = chat.value?.pending ?? false
  // The AI-written title arrives shortly after the first reply.
  if (chat.value && chat.value.title !== value.title) refreshChats()
  chat.value = value
  if (value.supervision) {
    setChatSupervisionSummary(value.id, value.supervision)
    if (value.supervision.enabled && !chatPolicyRecord.value.loaded && !chatPolicyRecord.value.loading) {
      void loadChatSupervision(value.id)
    }
  }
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
    chatSeq++
    chat.value = null
    associatedRun.value = null
    associatedRunError.value = ''
    stopRunWatch()
    clearTimeout(timer)
    startWatching()
  },
  { immediate: true },
)

watch(
  associatedRunId,
  (runId) => {
    if (!runId) {
      stopRunWatch()
      associatedRun.value = null
      associatedRunError.value = ''
      void loadLinkableRuns()
      return
    }
    watchAssociatedRun(runId)
  },
  { immediate: true },
)

watch(permissionRevision, (next, prev) => {
  if (next === prev) return
  if (!canEditPolicy.value) editingPolicy.value = false
  const runId = associatedRunId.value
  if (runId) {
    void loadSupervision(runId, runAbortController?.signal)
    if (associatedExecutionState.value?.execution) {
      void loadExecution(runId, runAbortController?.signal)
    }
  }
})

onBeforeUnmount(() => {
  chatSeq++
  stopWatching?.()
  stopRunWatch()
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
      <RuntimeAccessBanner class="chat-banner" />

      <div class="chat-controls" data-testid="chat-model-bar">
        <ModelSelector
          id="chat-model-select"
          compact
          :disabled="sending || Boolean(chat?.pending)"
        />
      </div>

      <section
        v-if="chat && (chatSupervisionEnabled || editingPolicy)"
        class="chat-policy-card"
        aria-label="Chat supervision policy"
        data-testid="chat-supervision-policy"
      >
        <div class="policy-head">
          <div class="policy-title-wrap">
            <strong>Supervision policy</strong>
            <span v-if="chatPolicyRecord.policy || chat.supervision?.revision" class="rev-pill">
              rev {{ chatPolicyRecord.policy?.revision ?? chat.supervision?.revision }}
            </span>
          </div>
          <button
            v-if="!editingPolicy && canEditPolicy"
            type="button"
            class="link-run-btn"
            data-testid="chat-edit-policy-btn"
            @click="openPolicyEditor"
          >
            Edit policy
          </button>
          <span v-else-if="!editingPolicy" class="rev-pill" data-testid="chat-policy-readonly-tag">
            Read-only
          </span>
        </div>

        <p v-if="chatPolicyRecord.loading" aria-busy="true" class="policy-note" data-testid="chat-policy-loading">
          Loading supervision configuration…
        </p>

        <template v-else-if="editingPolicy">
          <SupervisionConfigPanel
            v-model="policyDraft"
            :disabled="chatPolicyRecord.saving"
            :show-workflow-note="false"
          />
          <div class="policy-edit-actions">
            <button
              type="button"
              class="link-run-btn"
              :disabled="chatPolicyRecord.saving"
              @click="editingPolicy = false"
            >
              Cancel
            </button>
            <button
              type="button"
              class="link-run-btn primary-policy-btn"
              :disabled="chatPolicyRecord.saving"
              :aria-busy="chatPolicyRecord.saving ? 'true' : undefined"
              data-testid="chat-save-policy-btn"
              @click="savePolicy"
            >
              {{ chatPolicyRecord.saving ? 'Saving…' : 'Save for future runs' }}
            </button>
          </div>
        </template>

        <template v-else>
          <p v-if="!associatedRunId" class="policy-note" data-testid="chat-supervision-awaiting">
            Supervision is enabled for this chat and awaiting a workflow run. Existing runs are unaffected until explicitly activated.
          </p>
          <p v-if="chatPolicyRecord.policy?.config.instructions" class="policy-summary-text">
            Instructions: {{ chatPolicyRecord.policy.config.instructions }}
          </p>
          <p v-if="chatPolicyRecord.policy" class="policy-meta-line">
            Retries: {{ chatPolicyRecord.policy.config.retryPolicy.maxRetries }} ·
            Backoff: {{ chatPolicyRecord.policy.config.retryPolicy.backoff }} ·
            Rules: {{ chatPolicyRecord.policy.config.rules.length }}
          </p>
        </template>

        <p v-if="policySaveMessage" role="status" class="policy-saved" data-testid="chat-policy-saved">
          {{ policySaveMessage }}
        </p>
        <p v-if="chatPolicyRecord.error" role="alert" class="associated-run-error" data-testid="chat-policy-error">
          {{ chatPolicyRecord.error }}
        </p>
      </section>

      <section
        v-if="associatedRunId"
        class="associated-run-card"
        aria-label="Associated run"
        data-testid="chat-associated-run"
      >
        <div class="associated-run-head">
          <div class="associated-run-meta">
            <RouterLink
              :to="{ name: 'run', params: { id: associatedRunId } }"
              class="associated-run-id"
              data-testid="chat-associated-run-link"
            >
              Run #{{ shortId(associatedRunId) }}
            </RouterLink>
            <StateBadge v-if="associatedRun" :state="associatedRun.state" />
          </div>
          <p v-if="associatedRun?.selectedModelId" class="associated-run-model" data-testid="chat-associated-run-model">
            Model: <span>{{ findModelLabel(associatedRun.selectedModelId) || associatedRun.selectedModelId }}</span>
          </p>
        </div>

        <p v-if="associatedRunError" role="alert" class="associated-run-error" data-testid="chat-associated-run-error">
          Could not load run details: {{ associatedRunError }}
        </p>

        <div class="associated-run-actions">
          <button
            type="button"
            class="link-run-btn"
            :disabled="linking"
            data-testid="chat-unlink-run"
            @click="unlinkRun"
          >
            Unlink run
          </button>
          <SuperviseRunButton
            :run-id="associatedRunId"
            :supervision="associatedRun?.supervision"
            :policy="activatePolicyOptions"
            :auto-load="!associatedRun?.supervision"
            @updated="loadExecution(associatedRunId); loadDecisions(associatedRunId, { reset: true })"
          />
        </div>

        <SupervisionStatus
          :run-id="associatedRunId"
          :supervision="associatedRun?.supervision"
          :show-view-run="true"
        />

        <InterventionPanel
          v-if="associatedExecutionState?.execution?.intervention"
          :run-id="associatedRunId"
        />

        <ExecutionControls
          v-if="showExecutionSection"
          :run-id="associatedRunId"
          compact
        />

        <div v-if="showExecutionSection || (associatedDecisionsState?.items.length ?? 0) > 0" class="chat-timeline-wrap">
          <button
            type="button"
            class="link-run-btn"
            :aria-expanded="timelineExpanded"
            data-testid="chat-toggle-timeline"
            @click="timelineExpanded = !timelineExpanded"
          >
            {{ timelineExpanded ? 'Hide decision history' : `View decision history (${associatedDecisionsState?.items.length ?? 0})` }}
          </button>
          <SupervisorTimeline v-if="timelineExpanded" :run-id="associatedRunId" compact />
        </div>
      </section>

      <form
        v-else-if="chat"
        class="link-run-form"
        aria-label="Link a run"
        data-testid="chat-link-run"
        @submit.prevent="linkRun"
      >
        <label for="chat-link-run-select" class="link-run-label">Link a run to supervise it here</label>
        <select
          id="chat-link-run-select"
          ref="linkSelect"
          v-model="linkRunId"
          class="link-run-select"
          :disabled="linking || !linkableRuns.length"
          data-testid="chat-link-run-select"
        >
          <option value="">{{ linkableRuns.length ? 'Choose a run…' : 'No runs yet' }}</option>
          <option v-for="run in linkableRuns" :key="run.id" :value="run.id">
            {{ run.title || run.workflow }} · {{ run.state }} · #{{ shortId(run.id) }}
          </option>
        </select>
        <button type="submit" class="link-run-btn" :disabled="linking || !linkRunId" data-testid="chat-link-run-submit">
          {{ linking ? 'Linking…' : 'Link run' }}
        </button>
      </form>
      <p class="visually-hidden" aria-live="polite" data-testid="chat-link-status">{{ linkStatus }}</p>
      <p v-if="linkError" role="alert" class="associated-run-error" data-testid="chat-link-error">{{ linkError }}</p>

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
.chat-banner {
  margin-bottom: 0.85rem;
}
.chat-controls {
  margin-bottom: 1rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
}
.chat-policy-card {
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
  margin-bottom: 1rem;
  padding: 0.8rem 0.95rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.policy-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.policy-title-wrap {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.875rem;
}
.rev-pill {
  padding: 0.08rem 0.42rem;
  border-radius: 0.35rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.72rem;
}
.policy-note,
.policy-summary-text,
.policy-meta-line {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.policy-summary-text {
  color: var(--app-text);
}
.policy-edit-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
}
.primary-policy-btn {
  border-color: transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.policy-saved {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-success);
}
.chat-timeline-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.associated-run-card {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
  margin-bottom: 1.25rem;
  padding: 0.85rem 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.associated-run-head {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.associated-run-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.associated-run-id {
  font-weight: 600;
  font-size: 0.9rem;
  color: var(--app-text);
  text-decoration: none;
}
.associated-run-id:hover {
  text-decoration: underline;
}
.associated-run-model {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.associated-run-model span {
  color: var(--app-text);
  font-weight: 500;
}
.associated-run-error {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-danger);
}
.link-run-form {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.link-run-label {
  font-size: 0.85rem;
}

.link-run-select {
  min-width: 14rem;
  max-width: 100%;
}

.link-run-btn:focus-visible,
.link-run-select:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}

.associated-run-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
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
