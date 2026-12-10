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
  <dialog ref="dialog" aria-labelledby="confirm-title" @cancel="onCancel" @click="onBackdropClick">
    <article>
      <h3 id="confirm-title">{{ title }}</h3>
      <p>{{ message }}</p>
      <p v-if="error" role="alert" class="confirm-error">{{ error }}</p>
      <footer>
        <button type="button" class="secondary outline" :disabled="busy" @click="emit('cancel')">
          {{ cancelLabel }}
        </button>
        <button type="button" :class="{ 'confirm-danger': danger }" :disabled="busy" :aria-busy="busy"
          @click="emit('confirm')">
          {{ confirmLabel }}
        </button>
      </footer>
    </article>
  </dialog>
</template>

<style scoped>
article {
  max-width: 28rem;
}
h3 {
  margin-bottom: 0.5rem;
  font-size: 1.05rem;
}
.confirm-error {
  color: var(--app-danger);
  font-size: 0.875rem;
}
.confirm-danger {
  border-color: var(--app-danger);
  background: var(--app-danger);
  color: #fff;
}
</style>
