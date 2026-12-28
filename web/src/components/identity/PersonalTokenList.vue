<script setup lang="ts">
import { ref } from 'vue'
import type { PersonalAccessToken } from '@/api/auth'
import ConfirmDialog from '@/components/ConfirmDialog.vue'

withDefaults(
  defineProps<{
    tokens: PersonalAccessToken[]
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
  revoke: [token: PersonalAccessToken]
  create: []
  retry: []
}>()

const confirmTarget = ref<PersonalAccessToken | null>(null)

function formatDate(iso: string | null): string {
  if (!iso) return 'Never'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}

function isExpiringSoon(iso: string): boolean {
  const ms = new Date(iso).getTime() - Date.now()
  return ms > 0 && ms < 7 * 24 * 60 * 60 * 1000
}

function onConfirmRevoke() {
  if (!confirmTarget.value) return
  const target = confirmTarget.value
  confirmTarget.value = null
  emit('revoke', target)
}
</script>

<template>
  <div class="token-list-wrap" data-testid="personal-token-list">
    <p v-if="loading && tokens.length === 0" aria-busy="true" class="state-box" data-testid="tokens-loading">
      Loading personal API tokens…
    </p>

    <div v-else-if="error" role="alert" class="error-box" data-testid="tokens-error">
      <span>Could not load personal API tokens: {{ error }}</span>
      <button type="button" class="btn-small" @click="emit('retry')">Retry</button>
    </div>

    <div v-else-if="tokens.length === 0" class="empty-box" data-testid="tokens-empty">
      <p>You have not created any personal API tokens yet.</p>
      <button type="button" class="btn-create" data-testid="tokens-empty-create" @click="emit('create')">
        Create personal token
      </button>
    </div>

    <ul v-else class="tokens-ul">
      <li
        v-for="token in tokens"
        :key="token.id"
        class="token-row"
        :data-testid="`token-row-${token.id}`"
      >
        <div class="token-main">
          <div class="token-head">
            <strong>{{ token.name }}</strong>
            <code class="token-prefix">{{ token.prefix }}…</code>
            <span v-if="isExpiringSoon(token.expiresAt)" class="expiring-pill">Expiring soon</span>
          </div>
          <div class="token-meta">
            <span>Created {{ formatDate(token.createdAt) }}</span>
            <span aria-hidden="true">·</span>
            <span>Expires {{ formatDate(token.expiresAt) }}</span>
            <span aria-hidden="true">·</span>
            <span>Last used {{ formatDate(token.lastUsedAt) }}</span>
          </div>
          <div v-if="token.scopes.length > 0" class="scope-chips" aria-label="Token scopes">
            <span v-for="scope in token.scopes" :key="scope" class="scope-chip">{{ scope }}</span>
          </div>
        </div>
        <button
          type="button"
          class="btn-revoke"
          :disabled="revokingId === token.id"
          :aria-busy="revokingId === token.id"
          :data-testid="`revoke-token-${token.id}`"
          @click="confirmTarget = token"
        >
          {{ revokingId === token.id ? 'Revoking…' : 'Revoke' }}
        </button>
      </li>
    </ul>

    <ConfirmDialog
      :open="confirmTarget !== null"
      title="Revoke personal API token?"
      :message="`Revoking &quot;${confirmTarget?.name ?? ''}&quot; immediately blocks any scripts or automations using this token.`"
      confirm-label="Revoke token"
      cancel-label="Cancel"
      danger
      @confirm="onConfirmRevoke"
      @cancel="confirmTarget = null"
    />
  </div>
</template>

<style scoped>
.token-list-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.state-box,
.empty-box {
  margin: 0;
  padding: 0.9rem;
  border-radius: 0.55rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.84rem;
}
.empty-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.65rem;
}
.empty-box p {
  margin: 0;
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
.tokens-ul {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
}
.token-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin: 0;
  padding: 0.8rem 0.95rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-bg);
}
.token-main {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  min-width: 0;
  flex: 1;
}
.token-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
  font-size: 0.86rem;
}
.token-prefix {
  padding: 0.08rem 0.4rem;
  border-radius: 0.35rem;
  background: var(--app-surface);
  font-size: 0.74rem;
}
.expiring-pill {
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.7rem;
  font-weight: 600;
}
.token-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.scope-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.3rem;
  margin-top: 0.15rem;
}
.scope-chip {
  padding: 0.1rem 0.42rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  color: var(--app-text);
}
.btn-revoke,
.btn-small,
.btn-create {
  width: auto;
  margin: 0;
  padding: 0.38rem 0.75rem;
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
.btn-create {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-revoke:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
