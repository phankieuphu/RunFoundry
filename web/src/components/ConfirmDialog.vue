<script setup lang="ts">
import { ref, watch } from 'vue'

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

watch(
  () => props.open,
  (open) => {
    if (!dialog.value) return
    if (open && !dialog.value.open) dialog.value.showModal()
    if (!open && dialog.value.open) dialog.value.close()
  },
  { flush: 'post' },
)

// Escape fires "cancel" on the native dialog; keep it open while busy.
function onCancel(event: Event) {
  event.preventDefault()
  if (!props.busy) emit('cancel')
}

// A click on the backdrop targets the dialog element itself.
function onBackdropClick(event: MouseEvent) {
  if (event.target === dialog.value && !props.busy) emit('cancel')
}
</script>

<template>
  <dialog ref="dialog" class="confirm-dialog" data-testid="confirm-dialog" aria-labelledby="confirm-title" @cancel="onCancel" @click="onBackdropClick">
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
          <h3 id="confirm-title">{{ title }}</h3>
          <p class="confirm-message">{{ message }}</p>
          <p v-if="error" role="alert" class="confirm-error" data-testid="confirm-dialog-error">{{ error }}</p>
        </div>
      </div>
      <footer class="confirm-footer">
        <button type="button" class="btn-cancel" :disabled="busy" data-testid="confirm-dialog-cancel" @click="emit('cancel')">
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
