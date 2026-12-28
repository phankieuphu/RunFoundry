<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import type { User } from '@/api/users'

const props = withDefaults(
  defineProps<{
    open: boolean
    user: User | null
    action: 'disable' | 'reactivate'
    busy?: boolean
    error?: string
  }>(),
  {
    busy: false,
    error: '',
  },
)

const emit = defineEmits<{
  confirm: [reason: string]
  cancel: []
}>()

const uid = useId()
const dialog = ref<HTMLDialogElement>()
const cancelButton = ref<HTMLButtonElement>()
const reason = ref('')
let previousFocus: HTMLElement | null = null

const isDisable = computed(() => props.action === 'disable')
const title = computed(() => {
  if (!props.user) return ''
  return isDisable.value
    ? `Disable ${props.user.displayName}?`
    : `Reactivate ${props.user.displayName}?`
})
const description = computed(() => {
  if (!props.user) return ''
  if (isDisable.value) {
    return `Disabling @${props.user.username} immediately revokes all active browser sessions and personal API tokens, and pauses future privileged operations initiated by this account. Historical audit records are preserved.`
  }
  return `Reactivating @${props.user.username} allows this user to sign in again with their assigned role.`
})

function openDialog() {
  const el = dialog.value
  if (!el) return
  reason.value = ''
  previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  if (!el.open) {
    if (typeof el.showModal === 'function') el.showModal()
    else el.setAttribute('open', '')
  }
  void nextTick(() => cancelButton.value?.focus())
}

function closeDialog() {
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

function onCancel(event: Event) {
  event.preventDefault()
  if (!props.busy) emit('cancel')
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value && !props.busy) emit('cancel')
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    if (!props.busy) emit('cancel')
    return
  }
  if (event.key !== 'Tab' || !dialog.value) return
  const focusable = Array.from(
    dialog.value.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
  if (!focusable.length) return
  const first = focusable[0]!
  const last = focusable[focusable.length - 1]!
  const active = document.activeElement as HTMLElement | null
  if (event.shiftKey) {
    if (!active || active === first || !dialog.value.contains(active)) {
      event.preventDefault()
      last.focus()
    }
  } else if (!active || active === last || !dialog.value.contains(active)) {
    event.preventDefault()
    first.focus()
  }
}

function submit() {
  if (props.busy) return
  emit('confirm', reason.value.trim())
}
</script>

<template>
  <dialog
    ref="dialog"
    class="disable-dialog"
    aria-modal="true"
    :aria-labelledby="`disable-title-${uid}`"
    :aria-describedby="`disable-desc-${uid}`"
    data-testid="disable-user-dialog"
    @cancel="onCancel"
    @keydown="onKeydown"
    @click="onBackdropClick"
  >
    <form class="dialog-card" @submit.prevent="submit">
      <div class="dialog-body">
        <div :class="['dialog-icon', { danger: isDisable }]" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path v-if="isDisable" d="m15 9-6 6M9 9l6 6" />
            <path v-else d="m9 12 2 2 4-4" />
          </svg>
        </div>
        <div class="dialog-text">
          <h3 :id="`disable-title-${uid}`">{{ title }}</h3>
          <p :id="`disable-desc-${uid}`" class="dialog-desc">{{ description }}</p>

          <div class="reason-field">
            <label :for="`disable-reason-${uid}`">Audit reason (optional)</label>
            <input
              :id="`disable-reason-${uid}`"
              v-model="reason"
              type="text"
              :placeholder="isDisable ? 'e.g. Offboarding or access review' : 'e.g. Access restored'"
              :disabled="busy"
              data-testid="disable-user-reason"
            />
          </div>

          <p v-if="error" role="alert" class="dialog-error" data-testid="disable-user-error">
            {{ error }}
          </p>
        </div>
      </div>

      <footer class="dialog-footer">
        <button
          ref="cancelButton"
          type="button"
          class="btn-cancel"
          :disabled="busy"
          data-testid="disable-user-cancel"
          @click="emit('cancel')"
        >
          Cancel
        </button>
        <button
          type="submit"
          :class="['btn-confirm', { danger: isDisable }]"
          :disabled="busy"
          :aria-busy="busy"
          data-testid="disable-user-confirm"
        >
          {{
            busy
              ? isDisable
                ? 'Disabling…'
                : 'Reactivating…'
              : isDisable
                ? 'Disable account'
                : 'Reactivate account'
          }}
        </button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
.disable-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.dialog-card {
  width: min(29rem, calc(100vw - 2rem));
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.dialog-body {
  display: flex;
  align-items: flex-start;
  gap: 0.85rem;
  padding: 1.25rem;
}
.dialog-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.2rem;
  height: 2.2rem;
  border-radius: 0.5rem;
  background: var(--app-success-bg);
  color: var(--app-success);
  flex: none;
}
.dialog-icon.danger {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.dialog-icon svg {
  width: 1.15rem;
  height: 1.15rem;
}
.dialog-text {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  min-width: 0;
  flex: 1;
}
h3 {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.dialog-desc {
  margin: 0;
  font-size: 0.84rem;
  line-height: 1.5;
  color: var(--app-muted);
}
.reason-field {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  margin-top: 0.25rem;
}
.reason-field label {
  margin: 0;
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--app-text);
}
.reason-field input {
  margin: 0;
  font-size: 0.84rem;
}
.dialog-error {
  margin: 0.2rem 0 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8rem;
}
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.btn-cancel,
.btn-confirm {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.btn-cancel {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-confirm {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-confirm.danger {
  background: var(--app-danger);
  color: #fff;
}
.btn-cancel:disabled,
.btn-confirm:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
