<script setup lang="ts">
import { useId } from 'vue'

withDefaults(
  defineProps<{
    modelValue: string
    disabled?: boolean
    error?: string
  }>(),
  {
    disabled: false,
    error: '',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const inputId = `supervision-instructions-${useId()}`
const hintId = `supervision-instructions-hint-${useId()}`
const errorId = `supervision-instructions-error-${useId()}`

function onInput(event: Event) {
  emit('update:modelValue', (event.target as HTMLTextAreaElement).value)
}
</script>

<template>
  <div class="instructions-field" data-testid="supervision-instructions">
    <label :for="inputId" class="field-label">Supervision instructions</label>
    <textarea
      :id="inputId"
      :value="modelValue"
      rows="2"
      class="instructions-textarea"
      placeholder="Pause if repository approval is needed."
      :disabled="disabled"
      :aria-invalid="error ? 'true' : undefined"
      :aria-describedby="error ? `${hintId} ${errorId}` : hintId"
      data-testid="supervision-instructions-input"
      @input="onInput"
    ></textarea>
    <p :id="hintId" class="field-hint">
      Guidance for the supervisor when evaluating failures. Deterministic rules and safety guards always take precedence.
    </p>
    <p v-if="error" :id="errorId" role="alert" class="field-error" data-testid="supervision-instructions-error">
      {{ error }}
    </p>
  </div>
</template>

<style scoped>
.instructions-field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.field-label {
  margin: 0;
  font-size: 0.8125rem;
  font-weight: 600;
  color: var(--app-text);
}
.instructions-textarea {
  width: 100%;
  margin: 0;
  padding: 0.55rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  line-height: 1.45;
  resize: vertical;
}
.instructions-textarea[aria-invalid='true'] {
  border-color: var(--app-danger);
}
.field-hint {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.field-error {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-danger);
}
</style>
