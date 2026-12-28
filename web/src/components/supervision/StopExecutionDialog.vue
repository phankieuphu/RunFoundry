<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    busy?: boolean
    error?: string
    currentStepId?: string | null
  }>(),
  {
    busy: false,
    error: '',
    currentStepId: null,
  },
)

const emit = defineEmits<{
  confirm: [reason: string]
  cancel: []
}>()

const dialog = ref<HTMLDialogElement>()
const cancelButton = ref<HTMLButtonElement>()
const reason = ref('')
const titleId = `stop-exec-title-${useId()}`
const descId = `stop-exec-desc-${useId()}`
const reasonId = `stop-exec-reason-${useId()}`

let previousFocus: HTMLElement | null = null

function openDialog() {
  const el = dialog.value
  if (!el) return
  reason.value = ''
  previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  if (!el.open) {
    if (typeof el.showModal === 'function') el.showModal()
    else el.setAttribute('open', '')
  }
  void nextTick(() => {
    cancelButton.value?.focus()
  })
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
    void nextTick(() => {
      target.focus()
    })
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

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    if (!props.busy) emit('cancel')
    return
  }
  if (event.key !== 'Tab' || !dialog.value) return
  const focusable = Array.from(
    dialog.value.querySelectorAll<HTMLElement>(
      'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
  if (focusable.length === 0) return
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

function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value && !props.busy) emit('cancel')
}

function submitStop() {
  if (props.busy) return
  emit('confirm', reason.value.trim())
}
</script>

<template>
  <dialog
    ref="dialog"
    class="stop-dialog"
    aria-modal="true"
    :aria-labelledby="titleId"
    :aria-describedby="descId"
    data-testid="stop-execution-dialog"
    @cancel="onCancel"
    @keydown="onKeydown"
    @click="onBackdropClick"
  >
    <article class="dialog-card">
      <div class="dialog-body">
        <div class="danger-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
            <line x1="12" y1="9" x2="12" y2="13" />
            <line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
        </div>
        <div class="dialog-copy">
          <h3 :id="titleId">Stop supervised workflow?</h3>
          <p :id="descId" class="dialog-desc">
            Stopping terminates this supervised execution, cancels pending retries, and prevents new steps from starting
            <template v-if="currentStepId"> (currently on <code>{{ currentStepId }}</code>)</template>.
            Any external operation already accepted by GitHub will be reconciled in the decision timeline.
          </p>

          <label :for="reasonId" class="reason-label">Reason (optional, recorded in audit history)</label>
          <input
            :id="reasonId"
            v-model="reason"
            type="text"
            class="reason-input"
            placeholder="e.g. Pausing release while reviewing changes"
            :disabled="busy"
            data-testid="stop-execution-reason"
          />

          <p v-if="error" role="alert" class="dialog-error" data-testid="stop-execution-error">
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
          data-testid="stop-execution-cancel"
          @click="emit('cancel')"
        >
          Keep running
        </button>
        <button
          type="button"
          class="btn-danger"
          :disabled="busy"
          :aria-busy="busy ? 'true' : undefined"
          data-testid="stop-execution-confirm"
          @click="submitStop"
        >
          {{ busy ? 'Stopping…' : 'Stop workflow' }}
        </button>
      </footer>
    </article>
  </dialog>
</template>

<style scoped>
.stop-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.dialog-card {
  width: min(29rem, calc(100vw - 2rem));
  padding: 0;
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
  padding: 1.25rem 1.25rem 1rem;
}
.danger-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  flex: none;
}
.danger-icon svg {
  width: 1.15rem;
  height: 1.15rem;
}
.dialog-copy {
  min-width: 0;
  flex: 1;
}
h3 {
  margin: 0 0 0.35rem;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.dialog-desc {
  margin: 0 0 0.75rem;
  font-size: 0.84rem;
  line-height: 1.5;
  color: var(--app-muted);
}
.reason-label {
  display: block;
  margin: 0 0 0.25rem;
  font-size: 0.76rem;
  font-weight: 500;
  color: var(--app-text);
}
.reason-input {
  width: 100%;
  margin: 0;
  padding: 0.4rem 0.6rem;
  font-size: 0.84rem;
  border-radius: 0.45rem;
}
.dialog-error {
  margin: 0.65rem 0 0;
  padding: 0.45rem 0.65rem;
  border-radius: 0.45rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8rem;
}
.dialog-footer {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.5rem;
  margin: 0;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.btn-cancel,
.btn-danger {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-cancel {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-cancel:hover:not(:disabled) {
  background: var(--app-surface);
}
.btn-danger {
  border: 1px solid var(--app-danger);
  background: var(--app-danger);
  color: #fff;
}
.btn-danger:disabled,
.btn-cancel:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
