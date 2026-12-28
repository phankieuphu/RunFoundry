<script setup lang="ts">
import { ref } from 'vue'
import type { UserSession } from '@/api/auth'
import ConfirmDialog from '@/components/ConfirmDialog.vue'

const props = withDefaults(
  defineProps<{
    sessions: UserSession[]
    loading?: boolean
    error?: string
    revokingId?: string | null
  }>(),
  {
    loading: false,
    error: '',
    revokingId: null,
  },
)

const emit = defineEmits<{
  revoke: [session: UserSession]
  retry: []
}>()

const confirmTarget = ref<UserSession | null>(null)

function formatTimestamp(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

function askRevoke(session: UserSession) {
  confirmTarget.value = session
}

function onConfirmRevoke() {
  if (!confirmTarget.value) return
  const target = confirmTarget.value
  confirmTarget.value = null
  emit('revoke', target)
}
</script>

<template>
  <div class="session-list-wrap" data-testid="session-list">
    <p v-if="loading && sessions.length === 0" aria-busy="true" class="state-box" data-testid="sessions-loading">
      Loading active sessions…
    </p>

    <div v-else-if="error" role="alert" class="error-box" data-testid="sessions-error">
      <span>Could not load sessions: {{ error }}</span>
      <button type="button" class="btn-small" @click="emit('retry')">Retry</button>
    </div>

    <p v-else-if="sessions.length === 0" class="state-box" data-testid="sessions-empty">
      No active browser sessions found.
    </p>

    <ul v-else class="sessions-ul">
      <li
        v-for="session in sessions"
        :key="session.id"
        class="session-row"
        :data-testid="`session-row-${session.id}`"
      >
        <div class="session-main">
          <div class="session-head">
            <strong>{{ session.clientSummary || 'Browser session' }}</strong>
            <span v-if="session.current" class="current-pill" data-testid="session-current-badge">
              Current session
            </span>
          </div>
          <div class="session-meta">
            <span>Created {{ formatTimestamp(session.createdAt) }}</span>
            <span aria-hidden="true">·</span>
            <span>Last active {{ formatTimestamp(session.lastSeenAt) }}</span>
            <span aria-hidden="true">·</span>
            <span>Expires {{ formatTimestamp(session.expiresAt) }}</span>
          </div>
        </div>
        <button
          type="button"
          class="btn-revoke"
          :disabled="revokingId === session.id"
          :aria-busy="revokingId === session.id"
          :data-testid="`revoke-session-${session.id}`"
          @click="askRevoke(session)"
        >
          {{ revokingId === session.id ? 'Revoking…' : 'Revoke' }}
        </button>
      </li>
    </ul>

    <ConfirmDialog
      :open="confirmTarget !== null"
      title="Revoke session?"
      :message="
        confirmTarget?.current
          ? 'Revoking your current session will immediately sign you out on this device.'
          : `Revoke session &quot;${confirmTarget?.clientSummary || 'Browser session'}&quot;? That device will need to sign in again.`
      "
      confirm-label="Revoke session"
      cancel-label="Cancel"
      danger
      @confirm="onConfirmRevoke"
      @cancel="confirmTarget = null"
    />
  </div>
</template>

<style scoped>
.session-list-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.state-box {
  margin: 0;
  padding: 0.85rem;
  border-radius: 0.55rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.84rem;
}
.error-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.7rem 0.85rem;
  border-radius: 0.55rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.82rem;
}
.sessions-ul {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
}
.session-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin: 0;
  padding: 0.75rem 0.9rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-bg);
}
.session-main {
  display: flex;
  flex-direction: column;
  gap: 0.22rem;
  min-width: 0;
}
.session-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
  font-size: 0.86rem;
}
.current-pill {
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  background: var(--app-success-bg);
  color: var(--app-success);
  font-size: 0.7rem;
  font-weight: 600;
}
.session-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.btn-revoke,
.btn-small {
  width: auto;
  margin: 0;
  padding: 0.36rem 0.72rem;
  border-radius: 0.45rem;
  font-size: 0.78rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-revoke {
  border: 1px solid color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.btn-small {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-revoke:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
