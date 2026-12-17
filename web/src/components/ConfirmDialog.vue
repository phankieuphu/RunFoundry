<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    message: string
    confirmLabel?: string
    cancelLabel?: string
    danger?: boolean
    busy?: boolean
    error?: string
  }>(),
  { confirmLabel: 'Yes', cancelLabel: 'No', danger: false, busy: false, error: '' },
)

const emit = defineEmits<{ confirm: []; cancel: [] }>()

const dialog = ref<HTMLDialogElement>()
const cancelButton = ref<HTMLButtonElement>()
const titleId = `confirm-title-${useId()}`
const messageId = `confirm-message-${useId()}`

let previousFocus: HTMLElement | null = null

function openDialog() {
  const el = dialog.value
  if (!el) return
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

// Escape fires "cancel" on the native dialog; keep it open while busy.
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
    dialog.value.querySelectorAll<HTMLElement>('button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'),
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

// A click on the backdrop targets the dialog element itself.
function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value && !props.busy) emit('cancel')
}
</script>

<template>
  <dialog
    ref="dialog"
    class="confirm-dialog"
    data-testid="confirm-dialog"
    aria-modal="true"
    :aria-labelledby="titleId"
    :aria-describedby="messageId"
    @cancel="onCancel"
    @keydown="onKeydown"
    @click="onBackdropClick"
  >
    <article class="confirm-card">
      <div class="confirm-body">
        <div v-if="danger" class="danger-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
            <line x1="12" y1="9" x2="12" y2="13" />
            <line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
        </div>
        <div class="confirm-text">
          <h3 :id="titleId">{{ title }}</h3>
          <p :id="messageId" class="confirm-message">{{ message }}</p>
          <p v-if="error" role="alert" class="confirm-error" data-testid="confirm-dialog-error">{{ error }}</p>
        </div>
      </div>
      <footer class="confirm-footer">
        <button
          ref="cancelButton"
          type="button"
          class="btn-cancel"
          :disabled="busy"
          data-testid="confirm-dialog-cancel"
          @click="emit('cancel')"
        >
          {{ cancelLabel }}
        </button>
        <button
          type="button"
          :class="['btn-confirm', { 'confirm-danger': danger }]"
          :disabled="busy"
          :aria-busy="busy"
          data-testid="confirm-dialog-confirm"
          @click="emit('confirm')"
        >
          {{ confirmLabel }}
        </button>
      </footer>
    </article>
  </dialog>
</template>

<style scoped>
.confirm-dialog::backdrop {
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
}
.confirm-card {
  width: min(27rem, calc(100vw - 2rem));
  padding: 0;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
  overflow: hidden;
}
.confirm-body {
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
.confirm-text {
  min-width: 0;
}
h3 {
  margin: 0 0 0.35rem;
  font-size: 1rem;
  font-weight: 600;
  color: var(--app-text);
}
.confirm-message {
  margin: 0;
  font-size: 0.875rem;
  line-height: 1.5;
  color: var(--app-muted);
}
.confirm-error {
  margin: 0.65rem 0 0;
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.confirm-footer {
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
.btn-confirm {
  width: auto;
  margin: 0;
  padding: 0.45rem 0.9rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-cancel:focus-visible,
.btn-confirm:focus-visible {
  outline: 2px solid var(--app-accent);
  outline-offset: 2px;
}
.btn-cancel:disabled,
.btn-confirm:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.btn-cancel {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-cancel:hover:not(:disabled) {
  background: var(--app-surface);
}
.btn-confirm {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-confirm:hover:not(:disabled) {
  opacity: 0.9;
}
.confirm-danger {
  border-color: var(--app-danger);
  background: var(--app-danger);
  color: #fff;
}
</style>
