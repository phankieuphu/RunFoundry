<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import {
  ALL_PERMISSIONS,
  formatAuthError,
  type CreatePersonalTokenRequest,
  type CreatePersonalTokenResponse,
} from '@/api/auth'
import { api } from '@/api/client'

const props = withDefaults(
  defineProps<{
    open: boolean
    allowedPermissions: string[]
    maxLifetimeDays?: number
  }>(),
  {
    maxLifetimeDays: 90,
  },
)

const emit = defineEmits<{
  created: [response: CreatePersonalTokenResponse]
  close: []
}>()

const uid = useId()
const dialog = ref<HTMLDialogElement>()
const nameInput = ref<HTMLInputElement>()
const name = ref('')
const expiresInDays = ref(30)
const selectedScopes = ref<string[]>([])
const submitting = ref(false)
const error = ref('')
const fieldError = ref('')
const createdSecret = ref<string | null>(null)
const createdTokenName = ref('')
const createdExpiresAt = ref('')
const copied = ref(false)
let previousFocus: HTMLElement | null = null

const selectablePermissions = computed(() => {
  const allowed = new Set(props.allowedPermissions)
  return ALL_PERMISSIONS.filter(
    (p) => allowed.has(p.id) && p.id !== 'credentials.self.manage',
  )
})

const expiryChoices = computed(() => {
  const max = props.maxLifetimeDays || 90
  const base = [7, 30, 60, 90].filter((d) => d <= max)
  if (!base.includes(max)) base.push(max)
  return base
})

function resetForm() {
  name.value = ''
  expiresInDays.value = Math.min(30, props.maxLifetimeDays || 90)
  selectedScopes.value = selectablePermissions.value
    .filter((p) => p.id === 'runs.read' || p.id === 'supervision.read')
    .map((p) => p.id)
  submitting.value = false
  error.value = ''
  fieldError.value = ''
  createdSecret.value = null
  createdTokenName.value = ''
  createdExpiresAt.value = ''
  copied.value = false
}

function openDialog() {
  const el = dialog.value
  if (!el) return
  resetForm()
  previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  if (!el.open) {
    if (typeof el.showModal === 'function') el.showModal()
    else el.setAttribute('open', '')
  }
  void nextTick(() => nameInput.value?.focus())
}

function closeDialog() {
  // Always wipe one-time secret from component memory when closing.
  createdSecret.value = null
  const el = dialog.value
  if (el?.open) {
    if (typeof el.close === 'function') el.close()
    else el.removeAttribute('open')
  }
  const target = previousFocus
  previousFocus = null
  if (target && target.isConnected && !target.hasAttribute('disabled')) {
    void nextTick(() => target.focus())
  }
}

watch(
  () => props.open,
  (open) => {
    if (open) openDialog()
    else closeDialog()
  },
  { flush: 'post', immediate: true },
)

function toggleScope(scope: string) {
  if (selectedScopes.value.includes(scope)) {
    selectedScopes.value = selectedScopes.value.filter((s) => s !== scope)
  } else {
    selectedScopes.value = [...selectedScopes.value, scope]
  }
}

async function submit() {
  if (submitting.value) return
  error.value = ''
  fieldError.value = ''
  if (!name.value.trim()) {
    fieldError.value = 'Enter a descriptive label for this token.'
    return
  }
  if (selectedScopes.value.length === 0) {
    fieldError.value = 'Select at least one permission scope.'
    return
  }

  submitting.value = true
  try {
    // The server accepts expiresAt or expiresInDays, never both.
    const payload: CreatePersonalTokenRequest = {
      name: name.value.trim(),
      scopes: [...selectedScopes.value],
      expiresInDays: expiresInDays.value,
    }
    const res = await api.createPersonalToken(payload)
    createdSecret.value = res.secret
    createdTokenName.value = res.token.name
    createdExpiresAt.value = res.token.expiresAt
    emit('created', res)
  } catch (e) {
    error.value = formatAuthError(e)
  } finally {
    submitting.value = false
  }
}

async function copySecret() {
  if (!createdSecret.value) return
  try {
    await navigator.clipboard.writeText(createdSecret.value)
    copied.value = true
  } catch {
    // Ignore clipboard denial.
  }
}

function handleClose() {
  if (submitting.value) return
  createdSecret.value = null
  emit('close')
}

function onCancel(event: Event) {
  event.preventDefault()
  handleClose()
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value) handleClose()
}
</script>

<template>
  <dialog
    ref="dialog"
    class="token-dialog"
    aria-modal="true"
    :aria-labelledby="`token-dialog-title-${uid}`"
    data-testid="create-token-dialog"
    @cancel="onCancel"
    @click="onBackdropClick"
  >
    <div class="dialog-card">
      <header class="dialog-head">
        <h3 :id="`token-dialog-title-${uid}`">
          {{ createdSecret ? 'Personal API token created' : 'Create personal API token' }}
        </h3>
        <p v-if="!createdSecret">
          Tokens inherit your current account role and are further restricted to the scopes selected below.
        </p>
      </header>

      <!-- One-time secret reveal -->
      <div v-if="createdSecret" class="secret-reveal" data-testid="token-secret-reveal">
        <p role="status" class="secret-warning">
          Copy this token now. For your security, it will never be displayed again.
        </p>
        <div class="secret-box">
          <code data-testid="token-secret-value">{{ createdSecret }}</code>
          <button type="button" class="btn-copy" data-testid="token-secret-copy" @click="copySecret">
            {{ copied ? 'Copied' : 'Copy' }}
          </button>
        </div>
        <p class="secret-meta">
          Label: <strong>{{ createdTokenName }}</strong> · Expires {{ new Date(createdExpiresAt).toLocaleDateString() }}
        </p>
        <footer class="dialog-footer">
          <button type="button" class="btn-primary" data-testid="token-secret-done" @click="handleClose">
            Done
          </button>
        </footer>
      </div>

      <!-- Creation form -->
      <form v-else class="dialog-form" novalidate @submit.prevent="submit">
        <div class="dialog-body">
          <div class="form-field">
            <label :for="`tok-name-${uid}`">Token label</label>
            <input
              :id="`tok-name-${uid}`"
              ref="nameInput"
              v-model="name"
              type="text"
              placeholder="e.g. CI deployment script"
              required
              :disabled="submitting"
              data-testid="token-name-input"
            />
          </div>

          <div class="form-field">
            <label :for="`tok-expiry-${uid}`">Expiration</label>
            <select
              :id="`tok-expiry-${uid}`"
              v-model.number="expiresInDays"
              :disabled="submitting"
              data-testid="token-expiry-select"
            >
              <option v-for="days in expiryChoices" :key="days" :value="days">
                {{ days }} days
              </option>
            </select>
          </div>

          <fieldset class="scopes-fieldset" :disabled="submitting">
            <legend>Permission scopes</legend>
            <p v-if="selectablePermissions.length === 0" class="muted-note">
              No delegatable scopes are available for your current role.
            </p>
            <div v-else class="scope-grid">
              <label v-for="perm in selectablePermissions" :key="perm.id" class="scope-option">
                <input
                  type="checkbox"
                  :checked="selectedScopes.includes(perm.id)"
                  :data-testid="`token-scope-${perm.id}`"
                  @change="toggleScope(perm.id)"
                />
                <span>
                  <strong>{{ perm.label }}</strong>
                  <small>{{ perm.id }}</small>
                </span>
              </label>
            </div>
          </fieldset>

          <p v-if="fieldError" role="alert" class="form-error" data-testid="token-field-error">
            {{ fieldError }}
          </p>
          <p v-if="error" role="alert" class="form-error" data-testid="token-submit-error">
            {{ error }}
          </p>
        </div>

        <footer class="dialog-footer">
          <button type="button" class="btn-secondary" :disabled="submitting" data-testid="token-cancel" @click="handleClose">
            Cancel
          </button>
          <button
            type="submit"
            class="btn-primary"
            :disabled="submitting || selectablePermissions.length === 0"
            :aria-busy="submitting"
            data-testid="token-submit"
          >
            {{ submitting ? 'Creating…' : 'Create token' }}
          </button>
        </footer>
      </form>
    </div>
  </dialog>
</template>

<style scoped>
.token-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.dialog-card {
  width: min(34rem, calc(100vw - 2rem));
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.dialog-head {
  padding: 1.15rem 1.25rem 0.5rem;
}
.dialog-head h3 {
  margin: 0 0 0.3rem;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.dialog-head p {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
}
.dialog-form {
  margin: 0;
}
.dialog-body {
  display: flex;
  flex-direction: column;
  gap: 0.9rem;
  padding: 0.75rem 1.25rem 1.15rem;
  max-height: 68vh;
  overflow-y: auto;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.form-field label {
  margin: 0;
  font-size: 0.83rem;
  font-weight: 600;
}
.form-field input,
.form-field select {
  margin: 0;
  font-size: 0.86rem;
}
.scopes-fieldset {
  margin: 0;
  padding: 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-bg);
}
.scopes-fieldset legend {
  font-size: 0.82rem;
  font-weight: 600;
  padding: 0 0.25rem;
}
.scope-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(13rem, 1fr));
  gap: 0.5rem;
}
.scope-option {
  display: flex;
  align-items: flex-start;
  gap: 0.45rem;
  margin: 0;
  font-size: 0.8rem;
  cursor: pointer;
}
.scope-option input {
  margin: 0.2rem 0 0;
  width: 0.95rem;
  height: 0.95rem;
  flex: none;
}
.scope-option span {
  display: flex;
  flex-direction: column;
  gap: 0.08rem;
}
.scope-option small {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.69rem;
  color: var(--app-muted);
}
.muted-note {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.secret-reveal {
  display: flex;
  flex-direction: column;
  gap: 0.85rem;
  padding: 0.75rem 1.25rem 0;
}
.secret-warning {
  margin: 0;
  padding: 0.6rem 0.75rem;
  border-radius: 0.5rem;
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.82rem;
  font-weight: 500;
}
.secret-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.6rem;
  padding: 0.65rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-code-bg);
}
.secret-box code {
  overflow-wrap: anywhere;
  font-size: 0.8rem;
  background: transparent;
  padding: 0;
}
.secret-meta {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.form-error {
  margin: 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.45rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8rem;
}
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  margin: 0 -1.25rem;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.dialog-form .dialog-footer {
  margin: 0;
}
.btn-secondary,
.btn-primary,
.btn-copy {
  width: auto;
  margin: 0;
  padding: 0.44rem 0.88rem;
  border-radius: 0.5rem;
  font-size: 0.83rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-secondary,
.btn-copy {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
  flex: none;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
