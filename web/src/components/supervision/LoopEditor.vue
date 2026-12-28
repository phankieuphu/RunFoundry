<script setup lang="ts">
import { computed, useId } from 'vue'
import {
  LOOP_ACTION_OPTIONS,
  formatActionLabel,
  formatConditionPreview,
  type ConditionExpression,
  type LoopBodyActionType,
  type RuleAction,
  type ValidationIssue,
  type WhileLoopRule,
} from '@/api/supervision'
import ConditionBuilder from './ConditionBuilder.vue'

const props = withDefaults(
  defineProps<{
    modelValue: WhileLoopRule
    stepIds?: string[]
    maxAllowedIterations?: number
    disabled?: boolean
    pathPrefix?: string
    errors?: ValidationIssue[]
  }>(),
  {
    stepIds: () => [],
    maxAllowedIterations: 100,
    disabled: false,
    pathPrefix: 'rules[0]',
    errors: () => [],
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: WhileLoopRule]
}>()

const uid = useId()
const maxIterId = `loop-max-iter-${uid}`
const timeoutId = `loop-timeout-${uid}`

function errorFor(suffix: string): string {
  return props.errors.find((e) => e.path === `${props.pathPrefix}.${suffix}`)?.message ?? ''
}

function updateCondition(condition: ConditionExpression) {
  emit('update:modelValue', { ...props.modelValue, condition })
}

function updateLimits(patch: Partial<Pick<WhileLoopRule, 'maxIterations' | 'timeoutSeconds'>>) {
  emit('update:modelValue', { ...props.modelValue, ...patch })
}

function updateBodyAction(index: number, patch: Partial<RuleAction>) {
  const body = props.modelValue.body.map((item, i) => (i === index ? { ...item, ...patch } : item))
  emit('update:modelValue', { ...props.modelValue, body })
}

function onActionTypeChange(index: number, nextAction: LoopBodyActionType) {
  const existing = props.modelValue.body[index]
  const next: RuleAction = { action: nextAction }
  if (nextAction === 'wait') {
    next.seconds = existing?.seconds ?? 30
  }
  const body = props.modelValue.body.map((item, i) => (i === index ? next : item))
  emit('update:modelValue', { ...props.modelValue, body })
}

function addBodyAction() {
  emit('update:modelValue', {
    ...props.modelValue,
    body: [...props.modelValue.body, { action: 'refreshChecks' }],
  })
}

function removeBodyAction(index: number) {
  if (props.modelValue.body.length <= 1) return
  emit('update:modelValue', {
    ...props.modelValue,
    body: props.modelValue.body.filter((_, i) => i !== index),
  })
}

const preview = computed(() => {
  const cond = formatConditionPreview(props.modelValue.condition)
  const actions = props.modelValue.body.map(formatActionLabel).join(', then ')
  return `WHILE ${cond} (max ${props.modelValue.maxIterations} iterations, ${props.modelValue.timeoutSeconds}s timeout): ${actions || 'no action'}`
})
</script>

<template>
  <div class="loop-editor" data-testid="loop-editor">
    <div class="loop-block">
      <span class="clause-tag">WHILE</span>
      <ConditionBuilder
        :model-value="modelValue.condition"
        :step-ids="stepIds"
        :disabled="disabled"
        :path-prefix="`${pathPrefix}.condition`"
        :errors="errors"
        @update:model-value="updateCondition"
      />
    </div>

    <div class="loop-limits">
      <div class="limit-field">
        <label :for="maxIterId">Max iterations</label>
        <input
          :id="maxIterId"
          type="number"
          min="1"
          :max="maxAllowedIterations"
          step="1"
          :value="modelValue.maxIterations"
          :disabled="disabled"
          :aria-invalid="errorFor('maxIterations') ? 'true' : undefined"
          data-testid="loop-max-iterations-input"
          @input="updateLimits({ maxIterations: Number(($event.target as HTMLInputElement).value) })"
        />
        <p v-if="errorFor('maxIterations')" role="alert" class="field-error">{{ errorFor('maxIterations') }}</p>
      </div>

      <div class="limit-field">
        <label :for="timeoutId">Loop timeout (seconds)</label>
        <input
          :id="timeoutId"
          type="number"
          min="10"
          max="86400"
          step="10"
          :value="modelValue.timeoutSeconds"
          :disabled="disabled"
          :aria-invalid="errorFor('timeoutSeconds') ? 'true' : undefined"
          data-testid="loop-timeout-input"
          @input="updateLimits({ timeoutSeconds: Number(($event.target as HTMLInputElement).value) })"
        />
        <p v-if="errorFor('timeoutSeconds')" role="alert" class="field-error">{{ errorFor('timeoutSeconds') }}</p>
      </div>
    </div>

    <div class="loop-body">
      <div class="body-head">
        <span class="clause-tag">DO</span>
        <button
          type="button"
          class="mini-btn"
          :disabled="disabled"
          data-testid="loop-add-action"
          @click="addBodyAction"
        >
          + Add action
        </button>
      </div>

      <div class="action-list">
        <div v-for="(item, idx) in modelValue.body" :key="idx" class="action-row" data-testid="loop-body-action">
          <select
            :value="item.action"
            aria-label="Loop action"
            class="action-select"
            :disabled="disabled"
            data-testid="loop-action-select"
            @change="onActionTypeChange(idx, ($event.target as HTMLSelectElement).value as LoopBodyActionType)"
          >
            <option v-for="opt in LOOP_ACTION_OPTIONS" :key="opt.id" :value="opt.id">{{ opt.label }}</option>
          </select>

          <label v-if="item.action === 'wait'" class="wait-seconds">
            <span>for</span>
            <input
              type="number"
              min="1"
              max="3600"
              :value="item.seconds ?? 30"
              aria-label="Wait seconds"
              class="wait-input"
              :disabled="disabled"
              data-testid="loop-wait-seconds"
              @input="updateBodyAction(idx, { seconds: Number(($event.target as HTMLInputElement).value) })"
            />
            <span>sec</span>
          </label>

          <button
            v-if="modelValue.body.length > 1"
            type="button"
            class="remove-btn"
            :aria-label="`Remove loop action ${idx + 1}`"
            :disabled="disabled"
            @click="removeBodyAction(idx)"
          >
            ×
          </button>
        </div>
      </div>
      <p v-if="errorFor('body')" role="alert" class="field-error">{{ errorFor('body') }}</p>
    </div>

    <p class="loop-preview" data-testid="loop-preview">{{ preview }}</p>
  </div>
</template>

<style scoped>
.loop-editor {
  display: flex;
  flex-direction: column;
  gap: 0.65rem;
}
.loop-block {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.clause-tag {
  display: inline-block;
  align-self: flex-start;
  padding: 0.12rem 0.45rem;
  border-radius: 0.35rem;
  background: var(--app-accent-bg);
  color: var(--app-accent);
  font-size: 0.7rem;
  font-weight: 700;
  letter-spacing: 0.04em;
}
.loop-limits {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.limit-field {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}
.limit-field label {
  margin: 0;
  font-size: 0.74rem;
  font-weight: 500;
  color: var(--app-muted);
}
.limit-field input {
  width: 8.5rem;
  height: 2rem;
  margin: 0;
  padding: 0.25rem 0.5rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
}
.loop-body {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
}
.body-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.action-list {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.action-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}
.action-select {
  width: auto;
  min-width: 11rem;
  height: 2rem;
  margin: 0;
  padding: 0.25rem 0.5rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
}
.wait-seconds {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
.wait-input {
  width: 4.8rem;
  height: 2rem;
  margin: 0;
  padding: 0.2rem 0.45rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
}
.mini-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.mini-btn:hover:not(:disabled) {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.remove-btn {
  width: 1.75rem;
  height: 2rem;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.remove-btn:hover:not(:disabled) {
  color: var(--app-danger);
}
.loop-preview {
  margin: 0;
  padding: 0.4rem 0.6rem;
  border-radius: 0.45rem;
  background: var(--app-code-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.74rem;
}
.field-error {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-danger);
}
</style>
