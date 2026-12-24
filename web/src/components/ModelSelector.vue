<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import type { AIModel, Step } from '@/api/client'
import { useModelPreferences } from '@/composables/useModelPreferences'

const props = withDefaults(
  defineProps<{
    id?: string
    compact?: boolean
    disabled?: boolean
    /** Optional workflow steps to display explicit step-level model overrides. */
    workflowSteps?: Step[]
    /** Optional resolved effective models per step (e.g. on an existing run). */
    effectiveModels?: Record<string, string>
    /** Auto-load models and preference on mount. */
    autoLoad?: boolean
  }>(),
  {
    id: undefined,
    compact: false,
    disabled: false,
    workflowSteps: undefined,
    effectiveModels: undefined,
    autoLoad: true,
  },
)

const emit = defineEmits<{
  change: [modelId: string, model: AIModel | null]
}>()

const {
  state,
  defaultModel,
  selectedModel,
  selectedUnavailable,
  isEmpty,
  loadModelPreferences,
  selectModel,
  retryModelAction,
} = useModelPreferences()

const selectEl = ref<HTMLSelectElement>()
const fallbackId = `model-selector-${Math.random().toString(36).slice(2, 8)}`
const selectId = computed(() => props.id || fallbackId)
const statusId = computed(() => `${selectId.value}-status`)
const errorId = computed(() => `${selectId.value}-error`)

onMounted(() => {
  if (props.autoLoad) {
    void loadModelPreferences()
  }
})

const isLoading = computed(
  () => state.loading || (props.autoLoad && !state.loaded && !state.error && !state.unauthorized),
)

/** Current value bound to the native <select> element. */
const currentValue = computed(() => {
  if (isLoading.value && !state.loaded) return ''
  if (state.selectedModelId) return state.selectedModelId
  return defaultModel.value?.id ?? ''
})

/** True when the saved preference ID does not exist in the catalog at all. */
const savedMissingFromCatalog = computed(() => {
  if (!state.selectedModelId) return false
  return !state.models.some((m) => m.id === state.selectedModelId)
})

const unavailableDetail = computed(() => {
  if (!selectedUnavailable.value || !state.selectedModelId) return ''
  const match = selectedModel.value
  if (match?.unavailableReason) {
    return `${match.name} is currently unavailable (${match.unavailableReason}). Choose an available model.`
  }
  const label = match ? `${match.name} (${match.provider})` : state.selectedModelId
  return `Your saved model "${label}" is currently unavailable. Choose an available model to replace it.`
})

const workflowOverrides = computed(() => {
  if (!props.workflowSteps?.length) return []
  return props.workflowSteps
    .filter((step) => Boolean(step.model && step.model.trim()))
    .map((step) => ({
      stepId: step.id,
      model: step.model!.trim(),
      provider: step.provider,
    }))
})

const selectDisabled = computed(
  () =>
    props.disabled ||
    state.saving ||
    (isLoading.value && !state.loaded) ||
    state.unauthorized ||
    isEmpty.value ||
    (Boolean(state.error) && !state.loaded),
)

const describedBy = computed(() => {
  const ids: string[] = []
  if (state.saving || state.savedNotice || isEmpty.value) ids.push(statusId.value)
  if (state.error || state.unauthorized || selectedUnavailable.value) ids.push(errorId.value)
  return ids.length ? ids.join(' ') : undefined
})

function optionLabel(model: AIModel): string {
  const base = `${model.name} (${model.provider})`
  if (!model.available) {
    return model.unavailableReason ? `${base} — Unavailable (${model.unavailableReason})` : `${base} — Unavailable`
  }
  if (model.isDefault && !state.selectedModelId) {
    return `${base} · Default`
  }
  return base
}

async function onChange(event: Event) {
  const target = event.target as HTMLSelectElement
  const nextId = target.value
  if (!nextId || nextId === state.selectedModelId) return

  const hadFocus = document.activeElement === selectEl.value
  const ok = await selectModel(nextId)
  if (!ok && selectEl.value) {
    // Sync native DOM value back to preserved valid preference after rejection.
    selectEl.value.value = currentValue.value
  }
  await nextTick()
  if (hadFocus && selectEl.value && !selectEl.value.disabled) {
    selectEl.value.focus()
  }
  if (ok) {
    const matched = state.models.find((m) => m.id === nextId) ?? null
    emit('change', nextId, matched)
  }
}

async function onRetry() {
  await retryModelAction()
  await nextTick()
  if (selectEl.value && !selectEl.value.disabled) {
    selectEl.value.focus()
  }
}
</script>

<template>
  <div :class="['model-selector', { compact }]" data-testid="model-selector">
    <div class="selector-row">
      <label :for="selectId" class="selector-label">Model</label>
      <div class="select-wrap">
        <select
          :id="selectId"
          ref="selectEl"
          :value="currentValue"
          class="selector-select"
          :disabled="selectDisabled"
          :aria-busy="isLoading || state.saving ? 'true' : undefined"
          :aria-invalid="state.error || selectedUnavailable || state.unauthorized ? 'true' : undefined"
          :aria-describedby="describedBy"
          data-testid="model-selector-select"
          @change="onChange"
        >
          <option v-if="isLoading && !state.loaded" value="">Loading models…</option>
          <option v-else-if="state.unauthorized" value="">Authentication required</option>
          <option v-else-if="isEmpty" value="">No compatible models configured</option>
          <option v-else-if="state.error && !state.loaded" value="">Unable to load models</option>
          <template v-else>
            <option v-if="savedMissingFromCatalog && state.selectedModelId" :value="state.selectedModelId" disabled>
              {{ state.selectedModelId }} — Unavailable
            </option>
            <option v-if="!state.selectedModelId && !defaultModel" value="" disabled>
              Select a model…
            </option>
            <option
              v-for="model in state.models"
              :key="model.id"
              :value="model.id"
              :disabled="!model.available"
            >
              {{ optionLabel(model) }}
            </option>
          </template>
        </select>

        <span
          :id="statusId"
          class="live-status"
          aria-live="polite"
          data-testid="model-selector-status"
        >
          <span v-if="state.saving" class="status-saving">Saving…</span>
          <span v-else-if="state.savedNotice" class="status-saved">{{ state.savedNotice }}</span>
        </span>
      </div>
    </div>

    <p v-if="isEmpty" class="helper-note" data-testid="model-selector-empty">
      No compatible AI models are currently configured. Configure a supported provider to select a model.
    </p>

    <div
      v-if="state.unauthorized"
      :id="errorId"
      role="alert"
      class="selector-alert"
      data-testid="model-selector-unauthorized"
    >
      <span>Authentication is required to view or save model preferences.</span>
    </div>

    <div
      v-else-if="state.error"
      :id="errorId"
      role="alert"
      class="selector-alert"
      data-testid="model-selector-error"
    >
      <span class="alert-text">{{ state.error }}</span>
      <button
        type="button"
        class="retry-btn"
        :disabled="state.loading || state.saving"
        data-testid="model-selector-retry"
        @click="onRetry"
      >
        Retry
      </button>
    </div>

    <div
      v-else-if="selectedUnavailable"
      :id="errorId"
      role="alert"
      class="selector-warning"
      data-testid="model-selector-unavailable"
    >
      <span>{{ unavailableDetail }}</span>
    </div>

    <p
      v-if="workflowOverrides.length"
      class="override-note"
      data-testid="model-selector-overrides"
    >
      <strong>Workflow overrides:</strong>
      <template v-for="(item, idx) in workflowOverrides" :key="item.stepId">
        <template v-if="idx > 0">, </template>
        <code>{{ item.stepId }}</code> ({{ item.model }})
      </template>
      — explicit step models take precedence over your saved preference.
    </p>

    <p
      v-else-if="effectiveModels && Object.keys(effectiveModels).length"
      class="override-note"
      data-testid="model-selector-effective"
    >
      <strong>Effective step models:</strong>
      <template v-for="([stepId, model], idx) in Object.entries(effectiveModels)" :key="stepId">
        <template v-if="idx > 0">, </template>
        <code>{{ stepId }}</code> ({{ model }})
      </template>
    </p>
  </div>
</template>

<style scoped>
.model-selector {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.selector-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem 0.65rem;
}
.selector-label {
  margin: 0;
  font-size: 0.8125rem;
  font-weight: 600;
  color: var(--app-text);
  flex: none;
}
.compact .selector-label {
  font-size: 0.78rem;
  color: var(--app-muted);
}
.select-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
  flex: 1;
  min-width: 0;
}
.selector-select {
  width: auto;
  min-width: 13rem;
  max-width: 100%;
  height: 2.15rem;
  margin: 0;
  padding: 0 2rem 0 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background-color: var(--app-bg);
  color: var(--app-text);
  font-size: 0.84rem;
  line-height: 1.3;
  box-shadow: none;
  cursor: pointer;
}
.compact .selector-select {
  height: 1.95rem;
  min-width: 11rem;
  border-radius: 999px;
  font-size: 0.8rem;
}
.selector-select:disabled {
  opacity: 0.65;
  cursor: not-allowed;
}
.live-status {
  font-size: 0.78rem;
  min-height: 1.1em;
}
.status-saving {
  color: var(--app-muted);
}
.status-saved {
  color: var(--app-success);
  font-weight: 500;
}
.helper-note {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.selector-alert,
.selector-warning {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.45rem 0.7rem;
  border-radius: 0.5rem;
  font-size: 0.8rem;
  line-height: 1.4;
}
.selector-alert {
  border: 1px solid color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.selector-warning {
  border: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.alert-text {
  min-width: 0;
  flex: 1;
}
.retry-btn {
  width: auto;
  margin: 0;
  padding: 0.22rem 0.6rem;
  border: 1px solid currentColor;
  border-radius: 0.4rem;
  background: transparent;
  color: inherit;
  font-size: 0.76rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.retry-btn:hover:not(:disabled) {
  background: color-mix(in srgb, currentColor 12%, transparent);
}
.retry-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.override-note {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.override-note code {
  padding: 0.05rem 0.3rem;
  font-size: 0.74rem;
}

@media (max-width: 520px) {
  .selector-select {
    width: 100%;
    min-width: 0;
  }
}
</style>
