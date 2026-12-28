<script setup lang="ts">
import { useId } from 'vue'
import type { ExecutionLimits, ValidationIssue } from '@/api/supervision'

const props = withDefaults(
  defineProps<{
    modelValue: ExecutionLimits
    disabled?: boolean
    errors?: ValidationIssue[]
  }>(),
  {
    disabled: false,
    errors: () => [],
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: ExecutionLimits]
}>()

const uid = useId()
const maxLoopsId = `limits-max-loops-${uid}`
const execTimeoutId = `limits-exec-timeout-${uid}`
const intTimeoutId = `limits-int-timeout-${uid}`

function errorFor(path: string): string {
  return props.errors.find((e) => e.path === path)?.message ?? ''
}

function update(key: keyof ExecutionLimits, value: number) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: Number.isNaN(value) ? 0 : value,
  })
}

function formatDurationHint(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return ''
  if (seconds >= 3600) {
    const hrs = Math.round((seconds / 3600) * 10) / 10
    return `≈ ${hrs} hour${hrs === 1 ? '' : 's'}`
  }
  if (seconds >= 60) {
    const mins = Math.round((seconds / 60) * 10) / 10
    return `≈ ${mins} minute${mins === 1 ? '' : 's'}`
  }
  return `${seconds}s`
}
</script>

<template>
  <fieldset class="limits-editor" :disabled="disabled" data-testid="execution-limits-editor">
    <legend class="section-legend">Execution limits</legend>

    <div class="limits-grid">
      <div class="form-field">
        <label :for="maxLoopsId">Max loop iterations</label>
        <input
          :id="maxLoopsId"
          type="number"
          min="1"
          max="1000"
          step="1"
          :value="modelValue.maxLoopIterations"
          :aria-invalid="errorFor('limits.maxLoopIterations') ? 'true' : undefined"
          data-testid="limits-max-loops-input"
          @input="update('maxLoopIterations', Number(($event.target as HTMLInputElement).value))"
        />
        <p v-if="errorFor('limits.maxLoopIterations')" role="alert" class="field-error">
          {{ errorFor('limits.maxLoopIterations') }}
        </p>
      </div>

      <div class="form-field">
        <label :for="execTimeoutId">Max active execution (seconds)</label>
        <input
          :id="execTimeoutId"
          type="number"
          min="60"
          max="86400"
          step="60"
          :value="modelValue.executionTimeoutSeconds"
          :aria-invalid="errorFor('limits.executionTimeoutSeconds') ? 'true' : undefined"
          data-testid="limits-exec-timeout-input"
          @input="update('executionTimeoutSeconds', Number(($event.target as HTMLInputElement).value))"
        />
        <span class="unit-hint">{{ formatDurationHint(modelValue.executionTimeoutSeconds) }}</span>
        <p v-if="errorFor('limits.executionTimeoutSeconds')" role="alert" class="field-error">
          {{ errorFor('limits.executionTimeoutSeconds') }}
        </p>
      </div>

      <div class="form-field">
        <label :for="intTimeoutId">Intervention timeout (seconds)</label>
        <input
          :id="intTimeoutId"
          type="number"
          min="60"
          max="604800"
          step="300"
          :value="modelValue.interventionTimeoutSeconds"
          :aria-invalid="errorFor('limits.interventionTimeoutSeconds') ? 'true' : undefined"
          data-testid="limits-int-timeout-input"
          @input="update('interventionTimeoutSeconds', Number(($event.target as HTMLInputElement).value))"
        />
        <span class="unit-hint">{{ formatDurationHint(modelValue.interventionTimeoutSeconds) }}</span>
        <p v-if="errorFor('limits.interventionTimeoutSeconds')" role="alert" class="field-error">
          {{ errorFor('limits.interventionTimeoutSeconds') }}
        </p>
      </div>
    </div>

    <p class="limits-note">
      Deployment-level maximums enforced by the server override higher user-configured limits.
    </p>
  </fieldset>
</template>

<style scoped>
.limits-editor {
  margin: 0;
  padding: 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-bg);
}
.section-legend {
  padding: 0 0.35rem;
  font-size: 0.8rem;
  font-weight: 600;
  color: var(--app-text);
}
.limits-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: 0.65rem;
}
.form-field {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.form-field label {
  margin: 0;
  font-size: 0.76rem;
  font-weight: 500;
  color: var(--app-muted);
}
.form-field input {
  margin: 0;
  padding: 0.35rem 0.55rem;
  height: 2.1rem;
  font-size: 0.825rem;
  border-radius: 0.45rem;
}
.form-field input[aria-invalid='true'] {
  border-color: var(--app-danger);
}
.unit-hint {
  font-size: 0.72rem;
  color: var(--app-muted);
}
.limits-note {
  margin: 0.55rem 0 0;
  font-size: 0.74rem;
  color: var(--app-muted);
}
.field-error {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-danger);
}
</style>
