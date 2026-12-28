<script setup lang="ts">
import { computed, useId } from 'vue'
import {
  FAILURE_CATEGORIES,
  type BackoffStrategy,
  type RetryPolicy,
  type ValidationIssue,
} from '@/api/supervision'

const props = withDefaults(
  defineProps<{
    modelValue: RetryPolicy
    disabled?: boolean
    errors?: ValidationIssue[]
  }>(),
  {
    disabled: false,
    errors: () => [],
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: RetryPolicy]
}>()

// Only transient categories may be retried automatically; the backend
// rejects the rest (a person or a safety check must resolve them).
const retryableCategories = FAILURE_CATEGORIES.filter((c) => c.defaultRetryable)

const uid = useId()
const maxRetriesId = `retry-max-${uid}`
const initialDelayId = `retry-initial-${uid}`
const maxDelayId = `retry-max-delay-${uid}`
const backoffId = `retry-backoff-${uid}`
const fallbackId = `retry-fallback-${uid}`

function errorFor(path: string): string {
  return props.errors.find((e) => e.path === path)?.message ?? ''
}

function update<K extends keyof RetryPolicy>(key: K, value: RetryPolicy[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: value,
  })
}

function onNumberInput(key: 'maxRetries' | 'initialDelaySeconds' | 'maxDelaySeconds', event: Event) {
  const raw = Number((event.target as HTMLInputElement).value)
  update(key, Number.isNaN(raw) ? 0 : raw)
}

function toggleEligibleError(categoryId: string) {
  const current = new Set(props.modelValue.eligibleErrors)
  if (current.has(categoryId)) current.delete(categoryId)
  else current.add(categoryId)
  update('eligibleErrors', Array.from(current))
}

const schedulePreview = computed(() => {
  const count = Math.max(0, Math.min(props.modelValue.maxRetries, 6))
  if (count === 0) return 'No automatic retries.'
  const delays: string[] = []
  for (let i = 1; i <= count; i++) {
    let sec = props.modelValue.initialDelaySeconds
    if (props.modelValue.backoff === 'linear') {
      sec = props.modelValue.initialDelaySeconds * i
    } else if (props.modelValue.backoff === 'exponential') {
      sec = props.modelValue.initialDelaySeconds * Math.pow(2, i - 1)
    }
    sec = Math.min(props.modelValue.maxDelaySeconds, Math.max(1, Math.round(sec)))
    delays.push(`Retry ${i}: ${sec >= 60 ? `${Math.round((sec / 60) * 10) / 10}m` : `${sec}s`}`)
  }
  const tail = props.modelValue.maxRetries > count ? ` … (${props.modelValue.maxRetries} total)` : ''
  return `${delays.join(' → ')}${tail}`
})
</script>

<template>
  <fieldset class="retry-editor" :disabled="disabled" data-testid="retry-policy-editor">
    <legend class="section-legend">Retry policy</legend>

    <div class="retry-grid">
      <div class="form-field">
        <label :for="maxRetriesId">Automatic retries</label>
        <input
          :id="maxRetriesId"
          type="number"
          min="0"
          max="20"
          step="1"
          :value="modelValue.maxRetries"
          :aria-invalid="errorFor('retryPolicy.maxRetries') ? 'true' : undefined"
          data-testid="retry-max-input"
          @input="onNumberInput('maxRetries', $event)"
        />
        <p v-if="errorFor('retryPolicy.maxRetries')" role="alert" class="field-error">
          {{ errorFor('retryPolicy.maxRetries') }}
        </p>
      </div>

      <div class="form-field">
        <label :for="initialDelayId">Initial delay (seconds)</label>
        <input
          :id="initialDelayId"
          type="number"
          min="1"
          max="3600"
          step="1"
          :value="modelValue.initialDelaySeconds"
          :aria-invalid="errorFor('retryPolicy.initialDelaySeconds') ? 'true' : undefined"
          data-testid="retry-initial-delay-input"
          @input="onNumberInput('initialDelaySeconds', $event)"
        />
        <p v-if="errorFor('retryPolicy.initialDelaySeconds')" role="alert" class="field-error">
          {{ errorFor('retryPolicy.initialDelaySeconds') }}
        </p>
      </div>

      <div class="form-field">
        <label :for="maxDelayId">Max delay (seconds)</label>
        <input
          :id="maxDelayId"
          type="number"
          min="1"
          max="86400"
          step="1"
          :value="modelValue.maxDelaySeconds"
          :aria-invalid="errorFor('retryPolicy.maxDelaySeconds') ? 'true' : undefined"
          data-testid="retry-max-delay-input"
          @input="onNumberInput('maxDelaySeconds', $event)"
        />
        <p v-if="errorFor('retryPolicy.maxDelaySeconds')" role="alert" class="field-error">
          {{ errorFor('retryPolicy.maxDelaySeconds') }}
        </p>
      </div>

      <div class="form-field">
        <label :for="backoffId">Backoff strategy</label>
        <select
          :id="backoffId"
          :value="modelValue.backoff"
          data-testid="retry-backoff-select"
          @change="update('backoff', ($event.target as HTMLSelectElement).value as BackoffStrategy)"
        >
          <option value="exponential">Exponential (with jitter)</option>
          <option value="linear">Linear</option>
          <option value="fixed">Fixed</option>
        </select>
      </div>

      <div class="form-field">
        <label :for="fallbackId">On exhaustion</label>
        <select
          :id="fallbackId"
          :value="modelValue.fallback"
          data-testid="retry-fallback-select"
          @change="update('fallback', ($event.target as HTMLSelectElement).value as 'pause' | 'stop')"
        >
          <option value="pause">Ask for help (pause)</option>
          <option value="stop">Stop workflow</option>
        </select>
      </div>
    </div>

    <p class="schedule-preview" data-testid="retry-schedule-preview">
      Nominal schedule: {{ schedulePreview }}
    </p>

    <div class="eligible-errors">
      <span class="sub-label">Eligible failure categories</span>
      <div class="category-chips" role="group" aria-label="Eligible failure categories">
        <label
          v-for="cat in retryableCategories"
          :key="cat.id"
          :class="['category-chip', { selected: modelValue.eligibleErrors.includes(cat.id) }]"
          :title="cat.description"
        >
          <input
            type="checkbox"
            :checked="modelValue.eligibleErrors.includes(cat.id)"
            :data-testid="`retry-category-${cat.id}`"
            @change="toggleEligibleError(cat.id)"
          />
          <span>{{ cat.label }}</span>
        </label>
      </div>
    </div>
  </fieldset>
</template>

<style scoped>
.retry-editor {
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
.retry-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(10.5rem, 1fr));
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
.form-field input,
.form-field select {
  margin: 0;
  padding: 0.35rem 0.55rem;
  height: 2.1rem;
  font-size: 0.825rem;
  border-radius: 0.45rem;
}
.form-field input[aria-invalid='true'] {
  border-color: var(--app-danger);
}
.schedule-preview {
  margin: 0.6rem 0 0;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.eligible-errors {
  margin-top: 0.75rem;
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.sub-label {
  font-size: 0.76rem;
  font-weight: 600;
  color: var(--app-muted);
}
.category-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
}
.category-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.75rem;
  cursor: pointer;
}
.category-chip.selected {
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-weight: 500;
}
.category-chip input {
  width: 0.85rem;
  height: 0.85rem;
  margin: 0;
}
.field-error {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-danger);
}
</style>
